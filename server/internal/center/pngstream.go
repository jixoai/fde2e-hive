package center

import (
	"bufio"
	"compress/zlib"
	"encoding/binary"
	"errors"
	"fmt"
	"hash"
	"hash/crc32"
	"image"
	"io"
	"math"
)

// ErrIconInterlaced is returned for Adam7-interlaced PNG masters: the
// streaming decoder only handles non-interlaced scans, and stdlib's Adam7
// path would allocate a full-size image (up to 9.4 MiB for 1536² RGBA) outside
// the 48 MiB container budget. Re-exporting a non-interlaced 8-bit PNG is a
// one-click operation in every image tool.
var ErrIconInterlaced = errors.New("center: interlaced PNG is not supported")

// decodePNGToBase decodes an 8-bit, non-interlaced PNG master row by row.
//
// Memory behaviour (48 MiB api container, GOMEMLIMIT=24MiB, GOGC=50):
//   - masters ≤ 1024 px are decoded directly into one NRGBA buffer (≤4 MiB);
//   - masters 1025..1536 px are box-filtered on the fly into a 1024×1024
//     NRGBA buffer (4 MiB), matching resizeSquare's weighted average exactly,
//     so no 1536² RGBA buffer (9.4 MiB) is ever allocated;
//   - only row-sized scratch buffers (≤3 × 6 KiB) and the 1024-wide accumulators
//     (~40 KiB per pending destination row) live alongside.
//
// The caller has already validated the PNG signature, dimensions (square
// 512..1536) and rejected 16-bit color models via png.DecodeConfig; this
// decoder re-validates depth/color type and streams IDAT through zlib while
// checking every chunk CRC.
func decodePNGToBase(raw []byte) (*image.NRGBA, int, int, error) {
	if len(raw) < 8 || string(raw[:8]) != "\x89PNG\r\n\x1a\n" {
		return nil, 0, 0, ErrIconNotPNG
	}
	pos := 8
	var hdr pngHeaderInfo
	seenIHDR, seenPLTE, seenIDAT, seenIEND := false, false, false, false
	var palette [][4]uint8
	var paletteAlpha []byte
	var trnsGray byte
	var trnsRGB [3]byte
	var hasTRNS bool
	var base *image.NRGBA

	for pos < len(raw) && !seenIEND {
		typ, data, next, cErr := pngChunkAt(raw, pos)
		if cErr != nil {
			return nil, 0, 0, cErr
		}
		switch typ {
		case "IHDR":
			if seenIHDR || pos != 8 {
				return nil, 0, 0, fmt.Errorf("%w: misplaced IHDR", ErrIconNotPNG)
			}
			info, parseErr := parsePNGHeader(data)
			if parseErr != nil {
				return nil, 0, 0, parseErr
			}
			hdr = info
			seenIHDR = true
			pos = next
		case "PLTE":
			if !seenIHDR || seenIDAT {
				return nil, 0, 0, fmt.Errorf("%w: misplaced PLTE", ErrIconNotPNG)
			}
			if hdr.colorType == 3 {
				if len(data)%3 != 0 || len(data) < 3 || len(data) > 256*3 {
					return nil, 0, 0, fmt.Errorf("%w: bad PLTE length", ErrIconNotPNG)
				}
				palette = make([][4]uint8, len(data)/3)
				for i := range palette {
					palette[i] = [4]uint8{data[3*i], data[3*i+1], data[3*i+2], 0xff}
				}
			}
			seenPLTE = true
			pos = next
		case "tRNS":
			if !seenIHDR || seenIDAT {
				return nil, 0, 0, fmt.Errorf("%w: misplaced tRNS", ErrIconNotPNG)
			}
			switch hdr.colorType {
			case 0:
				if len(data) != 2 {
					return nil, 0, 0, fmt.Errorf("%w: bad tRNS length", ErrIconNotPNG)
				}
				trnsGray = pngGrayTransparentByte(hdr.depth, data[1])
				hasTRNS = true
			case 2:
				if len(data) != 6 {
					return nil, 0, 0, fmt.Errorf("%w: bad tRNS length", ErrIconNotPNG)
				}
				trnsRGB = [3]byte{data[1], data[3], data[5]}
				hasTRNS = true
			case 3:
				if !seenPLTE || len(data) > 256 {
					return nil, 0, 0, fmt.Errorf("%w: bad tRNS palette", ErrIconNotPNG)
				}
				paletteAlpha = data
				hasTRNS = true
			default:
				return nil, 0, 0, fmt.Errorf("%w: tRNS on color type %d", ErrIconNotPNG, hdr.colorType)
			}
			pos = next
		case "IDAT":
			if !seenIHDR {
				return nil, 0, 0, fmt.Errorf("%w: IDAT before IHDR", ErrIconNotPNG)
			}
			if hdr.colorType == 3 && !seenPLTE {
				return nil, 0, 0, fmt.Errorf("%w: palette image without PLTE", ErrIconNotPNG)
			}
			if seenIDAT {
				// stdlib ignores trailing IDAT chunks after the image data.
				pos = next
				continue
			}
			seenIDAT = true
			reader := &idatReader{raw: raw, pos: pos}
			decoded, decErr := decodePNGStream(reader, hdr, palette, paletteAlpha, hasTRNS, trnsGray, trnsRGB)
			if decErr != nil {
				return nil, 0, 0, decErr
			}
			base = decoded
			// idatReader leaves pos at the first non-IDAT chunk. Keep parsing
			// so trailing chunks are CRC-checked and IEND is required (a
			// truncated PNG without IEND must be rejected like stdlib does).
			pos = reader.pos
		case "IEND":
			if len(data) != 0 {
				return nil, 0, 0, fmt.Errorf("%w: bad IEND", ErrIconNotPNG)
			}
			seenIEND = true
			pos = next
		default:
			if !seenIHDR {
				return nil, 0, 0, fmt.Errorf("%w: chunk before IHDR", ErrIconNotPNG)
			}
			pos = next
		}
	}
	if !seenIHDR || !seenIDAT || !seenIEND || base == nil {
		return nil, 0, 0, fmt.Errorf("%w: missing IHDR, IDAT or IEND", ErrIconNotPNG)
	}
	return base, hdr.width, hdr.height, nil
}

type pngHeaderInfo struct {
	width, height int
	depth         int
	colorType     int
	bpp           int
}

func parsePNGHeader(data []byte) (pngHeaderInfo, error) {
	if len(data) != 13 {
		return pngHeaderInfo{}, fmt.Errorf("%w: bad IHDR length", ErrIconNotPNG)
	}
	w := int(binary.BigEndian.Uint32(data[0:4]))
	h := int(binary.BigEndian.Uint32(data[4:8]))
	if w < MinMasterPx || h < MinMasterPx || w > MaxMasterPx || h > MaxMasterPx || w != h {
		return pngHeaderInfo{}, ErrIconDimensions
	}
	depth := int(data[8])
	colorType := int(data[9])
	if data[10] != 0 || data[11] != 0 {
		return pngHeaderInfo{}, fmt.Errorf("%w: unsupported compression/filter method", ErrIconNotPNG)
	}
	switch data[12] {
	case 0:
	case 1:
		return pngHeaderInfo{}, ErrIconInterlaced
	default:
		return pngHeaderInfo{}, fmt.Errorf("%w: bad interlace method", ErrIconNotPNG)
	}
	if depth == 16 {
		return pngHeaderInfo{}, ErrIconBitDepth
	}
	var bpp int
	switch colorType {
	case 0:
		switch depth {
		case 1, 2, 4, 8:
			bpp = depth
		default:
			return pngHeaderInfo{}, fmt.Errorf("%w: unsupported grayscale depth %d", ErrIconNotPNG, depth)
		}
	case 2:
		if depth != 8 {
			return pngHeaderInfo{}, fmt.Errorf("%w: unsupported truecolor depth %d", ErrIconNotPNG, depth)
		}
		bpp = 24
	case 3:
		switch depth {
		case 1, 2, 4, 8:
			bpp = depth
		default:
			return pngHeaderInfo{}, fmt.Errorf("%w: unsupported palette depth %d", ErrIconNotPNG, depth)
		}
	case 4:
		if depth != 8 {
			return pngHeaderInfo{}, fmt.Errorf("%w: unsupported gray-alpha depth %d", ErrIconNotPNG, depth)
		}
		bpp = 16
	case 6:
		if depth != 8 {
			return pngHeaderInfo{}, fmt.Errorf("%w: unsupported RGBA depth %d", ErrIconNotPNG, depth)
		}
		bpp = 32
	default:
		return pngHeaderInfo{}, fmt.Errorf("%w: unsupported color type %d", ErrIconNotPNG, colorType)
	}
	return pngHeaderInfo{width: w, height: h, depth: depth, colorType: colorType, bpp: bpp}, nil
}

// nrgbaThroughStdlibPremul reproduces the stdlib conversion of a paletted
// entry into *image.NRGBA (draw.Draw): color.NRGBA.RGBA() premultiplies into a
// 16-bit value (r*0x101*a/0xff), then color.NRGBA64Model.Convert() un-premultiplies
// and shifts back to 8 bits. For alpha 0xff or 0 the result is unchanged.
func nrgbaThroughStdlibPremul(p [4]uint8) [4]uint8 {
	r, g, b, a := p[0], p[1], p[2], p[3]
	if a == 0 || a == 0xff {
		return p
	}
	premul := func(c uint8) uint32 {
		v := uint32(c) * 0x101
		v *= uint32(a)
		v /= 0xff
		return v
	}
	unpremul := func(c uint32) uint8 {
		v := (c * 0xffff) / (uint32(a) * 0x101)
		return uint8(v >> 8)
	}
	return [4]uint8{unpremul(premul(r)), unpremul(premul(g)), unpremul(premul(b)), a}
}

func pngGrayTransparentByte(depth int, raw byte) byte {
	switch depth {
	case 1:
		return raw * 0xff
	case 2:
		return raw * 0x55
	case 4:
		return raw * 0x11
	default:
		return raw
	}
}

// pngChunkAt reads one chunk header/data/CRC at pos without copying the data.
func pngChunkAt(raw []byte, pos int) (typ string, data []byte, next int, err error) {
	if pos < 8 || pos+12 > len(raw) {
		return "", nil, 0, fmt.Errorf("%w: truncated chunk", ErrIconNotPNG)
	}
	length := uint64(binary.BigEndian.Uint32(raw[pos : pos+4]))
	if length > 0x7fffffff || uint64(pos)+12+length > uint64(len(raw)) {
		return "", nil, 0, fmt.Errorf("%w: bad chunk length", ErrIconNotPNG)
	}
	end := pos + 8 + int(length)
	typ = string(raw[pos+4 : pos+8])
	data = raw[pos+8 : end]
	want := binary.BigEndian.Uint32(raw[end : end+4])
	if got := crc32.ChecksumIEEE(raw[pos+4 : end]); got != want {
		return "", nil, 0, fmt.Errorf("%w: bad chunk checksum", ErrIconNotPNG)
	}
	return typ, data, end + 4, nil
}

// decodePNGReaderToBase decodes a non-interlaced 8-bit PNG from a sequential
// io.Reader (used by publish to stream the master straight out of the DB in
// chunks, without ever holding the ≤8 MiB master buffer in memory). It applies
// the same validation as decodePNGToBase: PNG signature, IHDR dimensions/bit
// depth/interlace, chunk CRCs, and a required IEND (truncated files rejected).
// The streaming IDAT path is shared with decodePNGToBase.
func decodePNGReaderToBase(r io.Reader) (*image.NRGBA, int, int, error) {
	br := bufio.NewReaderSize(r, 64<<10)
	sig := make([]byte, 8)
	if _, err := io.ReadFull(br, sig); err != nil || string(sig) != "\x89PNG\r\n\x1a\n" {
		return nil, 0, 0, ErrIconNotPNG
	}
	var hdr pngHeaderInfo
	seenIHDR, seenPLTE, seenIDAT, seenIEND := false, false, false, false
	var palette [][4]uint8
	var paletteAlpha []byte
	var trnsGray byte
	var trnsRGB [3]byte
	var hasTRNS bool
	var base *image.NRGBA

	for !seenIEND {
		var head [8]byte
		if _, err := io.ReadFull(br, head[:]); err != nil {
			return nil, 0, 0, fmt.Errorf("%w: truncated chunk", ErrIconNotPNG)
		}
		length := binary.BigEndian.Uint32(head[0:4])
		typ := string(head[4:8])
		if length > 0x7fffffff {
			return nil, 0, 0, fmt.Errorf("%w: bad chunk length", ErrIconNotPNG)
		}
		crc := crc32.NewIEEE()
		crc.Write(head[4:8])
		// readChunkData reads a known chunk whose length the PNG spec caps at
		// max bytes. The declared length is checked against that spec cap BEFORE
		// the buffer is allocated (so the allocation is at most max bytes), and
		// a header claiming a huge length is rejected with no allocation — a
		// 44-byte file cannot force a multi-GiB make().
		readChunkData := func(n, max int) ([]byte, error) {
			if n < 0 || n > max {
				return nil, fmt.Errorf("%w: chunk length %d exceeds spec cap %d", ErrIconNotPNG, n, max)
			}
			buf := make([]byte, n)
			if _, err := io.ReadFull(br, buf); err != nil {
				return nil, fmt.Errorf("%w: truncated chunk data", ErrIconNotPNG)
			}
			crc.Write(buf)
			return buf, nil
		}
		// discardChunk streams an ancillary/unknown chunk through the CRC with
		// a fixed 32 KiB buffer: its declared length never drives an allocation,
		// and a truncated stream fails when the reader hits EOF before the
		// declared length is consumed.
		discardChunk := func(n int) error {
			if n == 0 {
				return nil
			}
			dst := io.MultiWriter(io.Discard, crc)
			got, err := io.CopyBuffer(dst, io.LimitReader(br, int64(n)), make([]byte, 32<<10))
			if err != nil {
				return fmt.Errorf("%w: chunk data read failed", ErrIconNotPNG)
			}
			if got != int64(n) {
				return fmt.Errorf("%w: truncated chunk data", ErrIconNotPNG)
			}
			return nil
		}
		verifyChunkCRC := func() error {
			var want [4]byte
			if _, err := io.ReadFull(br, want[:]); err != nil {
				return fmt.Errorf("%w: truncated chunk crc", ErrIconNotPNG)
			}
			if binary.BigEndian.Uint32(want[:]) != crc.Sum32() {
				return fmt.Errorf("%w: bad chunk checksum", ErrIconNotPNG)
			}
			return nil
		}
		switch typ {
		case "IHDR":
			if seenIHDR || seenIDAT {
				return nil, 0, 0, fmt.Errorf("%w: misplaced IHDR", ErrIconNotPNG)
			}
			if length != 13 {
				return nil, 0, 0, fmt.Errorf("%w: bad IHDR length", ErrIconNotPNG)
			}
			data, dErr := readChunkData(13, 13)
			if dErr != nil {
				return nil, 0, 0, dErr
			}
			if cErr := verifyChunkCRC(); cErr != nil {
				return nil, 0, 0, cErr
			}
			info, parseErr := parsePNGHeader(data)
			if parseErr != nil {
				return nil, 0, 0, parseErr
			}
			hdr = info
			seenIHDR = true
		case "PLTE":
			if !seenIHDR || seenIDAT {
				return nil, 0, 0, fmt.Errorf("%w: misplaced PLTE", ErrIconNotPNG)
			}
			if length > 256*3 || length%3 != 0 {
				return nil, 0, 0, fmt.Errorf("%w: bad PLTE length", ErrIconNotPNG)
			}
			data, dErr := readChunkData(int(length), 768)
			if dErr != nil {
				return nil, 0, 0, dErr
			}
			if cErr := verifyChunkCRC(); cErr != nil {
				return nil, 0, 0, cErr
			}
			if hdr.colorType == 3 {
				palette = make([][4]uint8, len(data)/3)
				for i := range palette {
					palette[i] = [4]uint8{data[3*i], data[3*i+1], data[3*i+2], 0xff}
				}
			}
			seenPLTE = true
		case "tRNS":
			if !seenIHDR || seenIDAT {
				return nil, 0, 0, fmt.Errorf("%w: misplaced tRNS", ErrIconNotPNG)
			}
			if length > 256 {
				return nil, 0, 0, fmt.Errorf("%w: bad tRNS length", ErrIconNotPNG)
			}
			data, dErr := readChunkData(int(length), 256)
			if dErr != nil {
				return nil, 0, 0, dErr
			}
			if cErr := verifyChunkCRC(); cErr != nil {
				return nil, 0, 0, cErr
			}
			switch hdr.colorType {
			case 0:
				if len(data) != 2 {
					return nil, 0, 0, fmt.Errorf("%w: bad tRNS length", ErrIconNotPNG)
				}
				trnsGray = pngGrayTransparentByte(hdr.depth, data[1])
				hasTRNS = true
			case 2:
				if len(data) != 6 {
					return nil, 0, 0, fmt.Errorf("%w: bad tRNS length", ErrIconNotPNG)
				}
				trnsRGB = [3]byte{data[1], data[3], data[5]}
				hasTRNS = true
			case 3:
				if !seenPLTE {
					return nil, 0, 0, fmt.Errorf("%w: tRNS before PLTE", ErrIconNotPNG)
				}
				paletteAlpha = data
				hasTRNS = true
			default:
				return nil, 0, 0, fmt.Errorf("%w: tRNS on color type %d", ErrIconNotPNG, hdr.colorType)
			}
		case "IDAT":
			if !seenIHDR {
				return nil, 0, 0, fmt.Errorf("%w: IDAT before IHDR", ErrIconNotPNG)
			}
			if hdr.colorType == 6 || hdr.colorType == 3 || hdr.colorType == 0 {
				// palette needs PLTE; checked at decode below for clarity
			}
			if hdr.colorType == 3 && !seenPLTE {
				return nil, 0, 0, fmt.Errorf("%w: palette image without PLTE", ErrIconNotPNG)
			}
			seenIDAT = true
			reader := &streamIDATReader{
				br: br, crc: crc, first: head, firstLen: length,
			}
			decoded, decErr := decodePNGStream(reader, hdr, palette, paletteAlpha, hasTRNS, trnsGray, trnsRGB)
			if decErr != nil {
				return nil, 0, 0, decErr
			}
			// Drain any remaining IDAT data (zlib may stop before the chunk
			// end) so every IDAT chunk CRC is validated and br is left at the
			// next chunk header.
			if _, drainErr := io.Copy(io.Discard, reader); drainErr != nil {
				return nil, 0, 0, drainErr
			}
			base = decoded
		case "IEND":
			if length != 0 {
				return nil, 0, 0, fmt.Errorf("%w: bad IEND", ErrIconNotPNG)
			}
			if cErr := verifyChunkCRC(); cErr != nil {
				return nil, 0, 0, cErr
			}
			seenIEND = true
		default:
			if !seenIHDR {
				return nil, 0, 0, fmt.Errorf("%w: chunk before IHDR", ErrIconNotPNG)
			}
			if typ == "IDAT" {
				return nil, 0, 0, fmt.Errorf("%w: unexpected IDAT", ErrIconNotPNG)
			}
			if dErr := discardChunk(int(length)); dErr != nil {
				return nil, 0, 0, dErr
			}
			if cErr := verifyChunkCRC(); cErr != nil {
				return nil, 0, 0, cErr
			}
		}
	}
	if !seenIHDR || !seenIDAT || !seenIEND || base == nil {
		return nil, 0, 0, fmt.Errorf("%w: missing IHDR, IDAT or IEND", ErrIconNotPNG)
	}
	return base, hdr.width, hdr.height, nil
}

// streamIDATReader exposes the data of consecutive IDAT chunks as one stream
// (for zlib), validating each chunk CRC as chunks complete and stopping before
// the next non-IDAT chunk header. It starts from the already-read first IDAT
// header.
type streamIDATReader struct {
	br       *bufio.Reader
	crc      hash.Hash32
	first    [8]byte
	firstLen uint32
	remain   uint32
	curCRC   hash.Hash32
	started  bool
	done     bool
}

func (r *streamIDATReader) Read(p []byte) (int, error) {
	for {
		if r.remain > 0 {
			n := len(p)
			if uint32(n) > r.remain {
				n = int(r.remain)
			}
			got, err := r.br.Read(p[:n])
			if got > 0 {
				r.crc.Write(p[:got])
				r.remain -= uint32(got)
			}
			if err != nil {
				return got, err
			}
			if got > 0 {
				return got, nil
			}
			continue
		}
		if r.done {
			return 0, io.EOF
		}
		if r.started {
			// Finish the current IDAT chunk: read its 4-byte CRC and verify.
			var want [4]byte
			if _, err := io.ReadFull(r.br, want[:]); err != nil {
				return 0, fmt.Errorf("%w: truncated IDAT crc", ErrIconNotPNG)
			}
			if binary.BigEndian.Uint32(want[:]) != r.crc.Sum32() {
				return 0, fmt.Errorf("%w: bad IDAT checksum", ErrIconNotPNG)
			}
			// Peek the next chunk header; continue only if it is another IDAT.
			peek, err := r.br.Peek(8)
			if err != nil {
				return 0, fmt.Errorf("%w: truncated chunk", ErrIconNotPNG)
			}
			if string(peek[4:8]) != "IDAT" {
				r.done = true
				return 0, io.EOF
			}
			var head [8]byte
			if _, err := io.ReadFull(r.br, head[:]); err != nil {
				return 0, fmt.Errorf("%w: truncated chunk", ErrIconNotPNG)
			}
			r.started = true
			r.remain = binary.BigEndian.Uint32(head[0:4])
			r.crc.Reset()
			r.crc.Write(head[4:8])
			if r.remain == 0 {
				continue
			}
			continue
		}
		// First IDAT chunk from the already-read header.
		length := r.firstLen
		if length > 0x7fffffff {
			return 0, fmt.Errorf("%w: bad chunk length", ErrIconNotPNG)
		}
		r.started = true
		r.remain = length
		r.crc.Reset()
		r.crc.Write(r.first[4:8])
		if length == 0 {
			continue
		}
	}
}

// idatReader streams the payload of consecutive IDAT chunks, validating each
// chunk CRC at its boundary and stopping (without consuming) at the first
// non-IDAT chunk so the outer parser can validate IEND.
type idatReader struct {
	raw     []byte
	pos     int
	cur     []byte
	started bool
	done    bool
}

func (r *idatReader) Read(p []byte) (int, error) {
	for {
		if len(r.cur) > 0 {
			n := copy(p, r.cur)
			r.cur = r.cur[n:]
			return n, nil
		}
		if r.done {
			return 0, io.EOF
		}
		if r.pos >= len(r.raw) {
			r.done = true
			return 0, io.EOF
		}
		typ, data, next, err := pngChunkAt(r.raw, r.pos)
		if err != nil {
			return 0, err
		}
		if typ != "IDAT" {
			if !r.started {
				return 0, fmt.Errorf("%w: missing IDAT", ErrIconNotPNG)
			}
			r.done = true
			return 0, io.EOF
		}
		r.started = true
		r.cur = data
		r.pos = next
	}
}

// decodePNGStream inflates the IDAT stream row by row, reconstructs scanline
// filters, converts each row to non-premultiplied RGBA, and either stores it
// (≤1024 master) or box-filters it into 1024×1024 on the fly.
func decodePNGStream(idat io.Reader, hdr pngHeaderInfo, palette [][4]uint8, paletteAlpha []byte, hasTRNS bool, trnsGray byte, trnsRGB [3]byte) (*image.NRGBA, error) {
	if paletteAlpha != nil {
		for i := 0; i < len(paletteAlpha) && i < len(palette); i++ {
			palette[i][3] = paletteAlpha[i]
		}
	}
	// Normalise palette entries through the exact stdlib path the reference
	// implementation uses (png.Decode returns *image.Paletted; draw.Draw into
	// *image.NRGBA converts each entry color.NRGBA -> premultiplied RGBA64 via
	// RGBA() then back via NRGBA64Model, which rounds low-alpha channels down).
	// Doing the same rounding once per palette entry keeps the streaming
	// decoder byte-identical to the stdlib reference for palette+tRNS images,
	// including low alpha values (e.g. R=1, A=37 -> 0).
	for i := range palette {
		palette[i] = nrgbaThroughStdlibPremul(palette[i])
	}
	zr, err := zlib.NewReader(idat)
	if err != nil {
		return nil, fmt.Errorf("%w: %v", ErrIconNotPNG, err)
	}
	defer zr.Close()

	width, height := hdr.width, hdr.height
	rowBytes := (width*hdr.bpp + 7) / 8
	bytesPerPixel := (hdr.bpp + 7) / 8
	pr := make([]byte, rowBytes)
	crFull := make([]byte, rowBytes+1)
	rowPix := make([]byte, width*4)

	var sink rowSink
	if width > Sizes[len(Sizes)-1] {
		dstSize := Sizes[len(Sizes)-1]
		sink = newBoxSink(width, height, dstSize)
	} else {
		dst := image.NewNRGBA(image.Rect(0, 0, width, height))
		sink = &fullSink{dst: dst}
	}

	dec := pngRowConverter{
		width: width, height: height, depth: hdr.depth, colorType: hdr.colorType,
		palette: palette, hasTRNS: hasTRNS, trnsGray: trnsGray, trnsRGB: trnsRGB,
	}
	for y := 0; y < height; y++ {
		if _, err := io.ReadFull(zr, crFull); err != nil {
			if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
				return nil, fmt.Errorf("%w: not enough pixel data", ErrIconNotPNG)
			}
			return nil, fmt.Errorf("%w: %v", ErrIconNotPNG, err)
		}
		cdat := crFull[1:]
		pdat := pr
		switch crFull[0] {
		case 0: // ftNone
		case 1: // ftSub
			for i := bytesPerPixel; i < len(cdat); i++ {
				cdat[i] += cdat[i-bytesPerPixel]
			}
		case 2: // ftUp
			for i, p := range pdat {
				cdat[i] += p
			}
		case 3: // ftAverage
			for i := 0; i < bytesPerPixel; i++ {
				cdat[i] += pdat[i] / 2
			}
			for i := bytesPerPixel; i < len(cdat); i++ {
				cdat[i] += uint8((int(cdat[i-bytesPerPixel]) + int(pdat[i])) / 2)
			}
		case 4: // ftPaeth
			filterPNGPaeth(cdat, pdat, bytesPerPixel)
		default:
			return nil, fmt.Errorf("%w: bad filter type", ErrIconNotPNG)
		}
		dec.convertRow(cdat, rowPix)
		sink.addRow(y, rowPix)
		copy(pr, cdat)
	}
	// Verify the zlib checksum: the stream must end exactly here.
	var extra [1]byte
	if n, rerr := zr.Read(extra[:]); n != 0 || (rerr != nil && !errors.Is(rerr, io.EOF)) {
		return nil, fmt.Errorf("%w: trailing or truncated pixel data", ErrIconNotPNG)
	}
	return sink.image(), nil
}

// pngRowConverter turns one unfiltered PNG scanline into NRGBA pixels.
type pngRowConverter struct {
	width, height    int
	depth, colorType int
	palette          [][4]uint8
	hasTRNS          bool
	trnsGray         byte
	trnsRGB          [3]byte
}

func (c *pngRowConverter) convertRow(cdat, out []byte) {
	w := c.width
	switch c.colorType {
	case 6:
		copy(out, cdat[:w*4])
	case 2:
		for x := 0; x < w; x++ {
			r, g, b := cdat[3*x], cdat[3*x+1], cdat[3*x+2]
			a := byte(0xff)
			if c.hasTRNS && r == c.trnsRGB[0] && g == c.trnsRGB[1] && b == c.trnsRGB[2] {
				a = 0
			}
			o := 4 * x
			out[o], out[o+1], out[o+2], out[o+3] = r, g, b, a
		}
	case 4:
		for x := 0; x < w; x++ {
			y, a := cdat[2*x], cdat[2*x+1]
			o := 4 * x
			out[o], out[o+1], out[o+2], out[o+3] = y, y, y, a
		}
	case 0:
		for x := 0; x < w; x++ {
			var y byte
			switch c.depth {
			case 8:
				y = cdat[x]
			case 4:
				b := cdat[x/2]
				if x%2 == 0 {
					y = (b >> 4) * 0x11
				} else {
					y = (b & 0x0f) * 0x11
				}
			case 2:
				b := cdat[x/4]
				shift := uint(6 - 2*(x%4))
				y = ((b >> shift) & 0x03) * 0x55
			case 1:
				b := cdat[x/8]
				shift := uint(7 - x%8)
				y = ((b >> shift) & 0x01) * 0xff
			}
			a := byte(0xff)
			if c.hasTRNS && y == c.trnsGray {
				a = 0
			}
			o := 4 * x
			out[o], out[o+1], out[o+2], out[o+3] = y, y, y, a
		}
	case 3:
		for x := 0; x < w; x++ {
			var idx byte
			switch c.depth {
			case 8:
				idx = cdat[x]
			case 4:
				b := cdat[x/2]
				if x%2 == 0 {
					idx = b >> 4
				} else {
					idx = b & 0x0f
				}
			case 2:
				b := cdat[x/4]
				idx = (b >> uint(6-2*(x%4))) & 0x03
			case 1:
				b := cdat[x/8]
				idx = (b >> uint(7-x%8)) & 0x01
			}
			o := 4 * x
			if int(idx) < len(c.palette) {
				p := c.palette[idx]
				// Fully transparent palette entries carry RGB that the legacy
				// stdlib path (png.Decode -> draw.Draw into NRGBA) normalised to
				// 0,0,0,0. Keep that normalisation so a master's derived ladder
				// and IconSet hash stay byte-identical across the decoder
				// rewrite (palette+tRNS icons are rare; the visible pixels are
				// unaffected either way).
				if p[3] == 0 {
					p[0], p[1], p[2] = 0, 0, 0
				}
				out[o], out[o+1], out[o+2], out[o+3] = p[0], p[1], p[2], p[3]
			} else {
				out[o], out[o+1], out[o+2], out[o+3] = 0, 0, 0, 0xff
			}
		}
	}
}

func filterPNGPaeth(cdat, pdat []byte, bpp int) {
	for i := 0; i < bpp; i++ {
		cdat[i] += pdat[i]
	}
	for i := bpp; i < len(cdat); i++ {
		cdat[i] += paethPNG(cdat[i-bpp], pdat[i], pdat[i-bpp])
	}
}

func paethPNG(a, b, c byte) byte {
	p := int(a) + int(b) - int(c)
	pa, pb, pc := absInt(p-int(a)), absInt(p-int(b)), absInt(p-int(c))
	if pa <= pb && pa <= pc {
		return a
	}
	if pb <= pc {
		return b
	}
	return c
}

func absInt(v int) int {
	if v < 0 {
		return -v
	}
	return v
}

// rowSink receives decoded NRGBA rows and returns the final image.
type rowSink interface {
	addRow(y int, row []byte)
	image() *image.NRGBA
}

type fullSink struct {
	dst *image.NRGBA
}

func (s *fullSink) addRow(y int, row []byte) {
	copy(s.dst.Pix[y*s.dst.Stride:], row)
}

func (s *fullSink) image() *image.NRGBA { return s.dst }

// boxSink streams a box-filtered downscale into a dstSize×dstSize NRGBA image
// using resizeSquare's exact weighted-average formula, while keeping only
// row-height accumulators for the destination rows currently in flight.
type boxSink struct {
	dstSize   int
	dst       *image.NRGBA
	hStart    []int
	hSX       []int
	hW        []float64
	hSum      []float64
	hWeight   []float64
	vStart    []int
	vDY       []int
	vWY       []float64
	lastSy    []int
	accs      []*boxAcc
	pool      []*boxAcc
	finalized int
}

type boxAcc struct {
	dy     int
	sum    []float64
	weight []float64
}

type vEntry struct {
	dy int
	wy float64
}

func newBoxSink(srcW, srcH, dstSize int) *boxSink {
	s := &boxSink{
		dstSize: dstSize,
		dst:     image.NewNRGBA(image.Rect(0, 0, dstSize, dstSize)),
		hStart:  make([]int, dstSize+1),
		hSum:    make([]float64, dstSize*4),
		hWeight: make([]float64, dstSize),
		vStart:  make([]int, srcH+1),
		lastSy:  make([]int, dstSize),
	}
	scaleX := float64(srcW) / float64(dstSize)
	for dx := 0; dx < dstSize; dx++ {
		s.hStart[dx] = len(s.hSX)
		x0 := float64(dx) * scaleX
		x1 := float64(dx+1) * scaleX
		for sx := int(math.Floor(x0)); sx < int(math.Ceil(x1)) && sx < srcW; sx++ {
			wx := math.Min(x1, float64(sx+1)) - math.Max(x0, float64(sx))
			if wx <= 0 {
				continue
			}
			s.hSX = append(s.hSX, sx)
			s.hW = append(s.hW, wx)
		}
	}
	s.hStart[dstSize] = len(s.hSX)

	perSy := make([][]vEntry, srcH)
	scaleY := float64(srcH) / float64(dstSize)
	for dy := 0; dy < dstSize; dy++ {
		y0 := float64(dy) * scaleY
		y1 := float64(dy+1) * scaleY
		for sy := int(math.Floor(y0)); sy < int(math.Ceil(y1)) && sy < srcH; sy++ {
			wy := math.Min(y1, float64(sy+1)) - math.Max(y0, float64(sy))
			if wy <= 0 {
				continue
			}
			perSy[sy] = append(perSy[sy], vEntry{dy: dy, wy: wy})
			s.lastSy[dy] = sy
		}
	}
	for sy := 0; sy < srcH; sy++ {
		s.vStart[sy] = len(s.vDY)
		for _, e := range perSy[sy] {
			s.vDY = append(s.vDY, e.dy)
			s.vWY = append(s.vWY, e.wy)
		}
	}
	s.vStart[srcH] = len(s.vDY)
	return s
}

func (s *boxSink) acc(dy int) *boxAcc {
	for _, a := range s.accs {
		if a.dy == dy {
			return a
		}
	}
	var a *boxAcc
	if n := len(s.pool); n > 0 {
		a = s.pool[n-1]
		s.pool = s.pool[:n-1]
	} else {
		a = &boxAcc{
			sum:    make([]float64, s.dstSize*4),
			weight: make([]float64, s.dstSize),
		}
	}
	a.dy = dy
	s.accs = append(s.accs, a)
	return a
}

func (s *boxSink) addRow(y int, row []byte) {
	size := s.dstSize
	for dx := 0; dx < size; dx++ {
		var r, g, b, a, w float64
		for k := s.hStart[dx]; k < s.hStart[dx+1]; k++ {
			sx := s.hSX[k]
			wx := s.hW[k]
			off := sx * 4
			pa := float64(row[off+3]) / 255.0
			r += float64(row[off]) * pa * wx
			g += float64(row[off+1]) * pa * wx
			b += float64(row[off+2]) * pa * wx
			a += float64(row[off+3]) * wx
			w += wx
		}
		off := dx * 4
		s.hSum[off], s.hSum[off+1], s.hSum[off+2], s.hSum[off+3] = r, g, b, a
		s.hWeight[dx] = w
	}
	for k := s.vStart[y]; k < s.vStart[y+1]; k++ {
		dy := s.vDY[k]
		wy := s.vWY[k]
		a := s.acc(dy)
		for i := 0; i < size*4; i++ {
			a.sum[i] += s.hSum[i] * wy
		}
		for dx := 0; dx < size; dx++ {
			a.weight[dx] += s.hWeight[dx] * wy
		}
		if y == s.lastSy[dy] {
			s.finalize(a)
		}
	}
}

func (s *boxSink) finalize(a *boxAcc) {
	size := s.dstSize
	rowOff := a.dy * s.dst.Stride
	for dx := 0; dx < size; dx++ {
		w := a.weight[dx]
		if w == 0 {
			continue
		}
		aSum := a.sum[dx*4+3]
		if aSum <= 0 {
			continue
		}
		off := rowOff + dx*4
		aWeighted := aSum / 255.0
		s.dst.Pix[off] = clamp8(a.sum[dx*4] / aWeighted)
		s.dst.Pix[off+1] = clamp8(a.sum[dx*4+1] / aWeighted)
		s.dst.Pix[off+2] = clamp8(a.sum[dx*4+2] / aWeighted)
		s.dst.Pix[off+3] = clamp8(aSum / w)
	}
	for i := range a.sum {
		a.sum[i] = 0
	}
	for i := range a.weight {
		a.weight[i] = 0
	}
	for i, cur := range s.accs {
		if cur == a {
			s.accs = append(s.accs[:i], s.accs[i+1:]...)
			break
		}
	}
	s.pool = append(s.pool, a)
	s.finalized++
}

func (s *boxSink) image() *image.NRGBA { return s.dst }
