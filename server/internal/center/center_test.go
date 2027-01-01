package center

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"hash/crc32"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"runtime/debug"
	"strings"
	"testing"
	"time"
)

func fixturePNG(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetNRGBA(x, y, color.NRGBA{R: uint8(x % 256), G: uint8(y % 256), B: 64, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("encode fixture: %v", err)
	}
	return buf.Bytes()
}

func TestProcessIconProducesCanonicalLadder(t *testing.T) {
	raw := fixturePNG(t, 1024, 1024)
	gen, err := ProcessIcon(raw)
	if err != nil {
		t.Fatalf("ProcessIcon: %v", err)
	}
	if gen.Width != 1024 || gen.Height != 1024 {
		t.Fatalf("dimensions = %dx%d", gen.Width, gen.Height)
	}
	sum := sha256.Sum256(raw)
	if gen.MasterSha256 != hex.EncodeToString(sum[:]) {
		t.Fatalf("masterSha256 mismatch")
	}
	if len(gen.Sizes) != len(Sizes) {
		t.Fatalf("sizes = %d, want %d", len(gen.Sizes), len(Sizes))
	}
	if len(gen.IconSha256) != 64 {
		t.Fatalf("icon sha256 = %q", gen.IconSha256)
	}
	for _, size := range Sizes {
		data := gen.Sizes[size]
		cfg, err := png.DecodeConfig(bytes.NewReader(data))
		if err != nil {
			t.Fatalf("size %d: decode config: %v", size, err)
		}
		if cfg.Width != size || cfg.Height != size {
			t.Fatalf("size %d: got %dx%d", size, cfg.Width, cfg.Height)
		}
	}
	// Determinism: processing the same master twice yields identical bytes and hash.
	again, err := ProcessIcon(raw)
	if err != nil {
		t.Fatalf("ProcessIcon again: %v", err)
	}
	if again.IconSha256 != gen.IconSha256 {
		t.Fatalf("icon hash not deterministic")
	}
	for _, size := range Sizes {
		if !bytes.Equal(again.Sizes[size], gen.Sizes[size]) {
			t.Fatalf("size %d not deterministic", size)
		}
	}
	// IconSet hash equals the helper's recomputation.
	if got := IconSetHash(gen.Sizes); got != gen.IconSha256 {
		t.Fatalf("IconSetHash = %s, gen = %s", got, gen.IconSha256)
	}
}

func TestProcessIconRejectsBadInputs(t *testing.T) {
	cases := []struct {
		name string
		raw  []byte
		want error
	}{
		{"empty", nil, ErrIconEmpty},
		{"not-png", []byte("hello world"), ErrIconNotPNG},
		{"too-small", fixturePNG(t, 256, 256), ErrIconDimensions},
		{"non-square", fixturePNG(t, 512, 1024), ErrIconDimensions},
		// 16-bit masters are rejected from DecodeConfig before any decode
		// (an 18.9 MiB RGBA64 buffer for 1536² would blow the 48 MiB budget).
		{"16bit-rgba64", fixturePNG16(t, 1024, 1024), ErrIconBitDepth},
		{"16bit-gray16", fixtureGray16PNG(t, 1024, 1024), ErrIconBitDepth},
		// Adam7 interlaced 8-bit masters are rejected (stdlib Adam7 allocates a
		// full-size image; streaming decoder only handles non-interlaced).
		{"interlaced-8bit", fixtureInterlacedPNG(t, 1024, 1024), ErrIconInterlaced},
		// Oversize dimensions (not a 1-8 MiB noise file, just > MaxMasterPx).
		{"too-large-dims", fixturePNG(t, 2048, 2048), ErrIconDimensions},
		// Truncated PNG: strip the IEND chunk (and trailing bytes). stdlib
		// png.Decode rejects it as unexpected EOF; the streaming decoder must
		// also reject it (it reads and validates every chunk through IEND).
		{"truncated-no-iend", truncatePNG(t, fixturePNG(t, 512, 512), 12), ErrIconNotPNG},
		{"truncated-mid-idat", truncatePNG(t, fixturePNG(t, 512, 512), 200), ErrIconNotPNG},
	}
	for _, tc := range cases {
		if _, err := ProcessIcon(tc.raw); !errors.Is(err, tc.want) {
			t.Errorf("%s: err = %v, want %v", tc.name, err, tc.want)
		}
	}
}

// TestProcessIconAccepts8BitColorTypes covers every accepted 8-bit PNG layout
// (truecolor, truecolor+alpha, palette, palette+tRNS, gray, gray+alpha) and
// checks that the streaming decoder agrees byte-for-byte with the old stdlib
// decode path on a 512² master (where no on-the-fly box filter is involved).
// TestDecodePNGReaderRejectsTruncated pins the reader-based decoder (publish
// streaming path) against truncated input: no IEND, cut inside the last IDAT,
// or cut in the CRC must all be rejected, matching decodePNGToBase and stdlib.
func TestDecodePNGReaderRejectsTruncated(t *testing.T) {
	full := fixturePNG(t, 512, 512)
	if _, _, _, err := decodePNGReaderToBase(bytes.NewReader(full)); err != nil {
		t.Fatalf("full PNG rejected: %v", err)
	}
	if _, _, _, err := decodePNGToBase(full); err != nil {
		t.Fatalf("full PNG rejected by slice decoder: %v", err)
	}
	for _, cut := range []int{1, 4, 12, 40, 200} {
		raw := append([]byte(nil), full[:len(full)-cut]...)
		if _, _, _, err := decodePNGReaderToBase(bytes.NewReader(raw)); err == nil {
			t.Errorf("truncated reader PNG (-%d bytes) accepted", cut)
		}
		if _, _, _, err := decodePNGToBase(raw); err == nil {
			t.Errorf("truncated slice PNG (-%d bytes) accepted", cut)
		}
	}
}

func TestProcessIconAccepts8BitColorTypes(t *testing.T) {
	type tc struct {
		name string
		img  image.Image
	}
	pal := color.Palette{
		color.NRGBA{R: 0x10, G: 0x20, B: 0x30, A: 0xff},
		color.NRGBA{R: 0xf0, G: 0x40, B: 0x80, A: 0xff},
		color.NRGBA{R: 0x01, G: 0xfe, B: 0x07, A: 37},
		color.NRGBA{R: 0xaa, G: 0xbb, B: 0xcc, A: 0x00},
	}
	paletted := image.NewPaletted(image.Rect(0, 0, 512, 512), pal)
	gray := image.NewGray(image.Rect(0, 0, 512, 512))
	grayAlpha := image.NewNRGBA(image.Rect(0, 0, 512, 512))
	for y := 0; y < 512; y++ {
		for x := 0; x < 512; x++ {
			paletted.SetColorIndex(x, y, uint8((x+y)%4))
			gray.SetGray(x, y, color.Gray{Y: uint8(x + y)})
			grayAlpha.SetNRGBA(x, y, color.NRGBA{R: uint8(x), G: uint8(y), B: 0x33, A: uint8(255 - (x+y)%64)})
		}
	}
	cases := []tc{
		{"truecolor", truecolorFixture(512)},
		{"truecolor-alpha", truecolorAlphaFixture(512)},
		{"paletted", paletted},
		{"gray", gray},
		{"gray-alpha", grayAlpha},
	}
	for _, c := range cases {
		raw := encodeFixture(t, c.img)
		gen, err := ProcessIcon(raw)
		if err != nil {
			t.Fatalf("%s: ProcessIcon: %v", c.name, err)
		}
		if len(gen.Sizes) != len(Sizes) {
			t.Fatalf("%s: sizes = %d", c.name, len(gen.Sizes))
		}
		// Reference: stdlib decode -> toNRGBA -> resize -> encode, compared
		// against the streaming path's 1024 and 128 outputs.
		decoded, derr := png.Decode(bytes.NewReader(raw))
		if derr != nil {
			t.Fatalf("%s: stdlib decode: %v", c.name, derr)
		}
		ref := toNRGBA(decoded)
		for _, size := range []int{512, 1024, 128} {
			var want *image.NRGBA
			if size == 512 && ref.Bounds().Dx() == 512 {
				want = ref
			} else {
				want, _ = resizeSquare(ref, size)
			}
			wantPNG, _ := encodePNG(want)
			if !bytes.Equal(gen.Sizes[size], wantPNG) {
				t.Fatalf("%s: size %d bytes differ from stdlib reference path", c.name, size)
			}
		}
	}
}

// TestProcessIconBoxFilterMatchesReference pins the streaming on-the-fly box
// filter (1536->1024 during decode) against the reference resizeSquare on a
// decoded 1536² image, including alpha (premultiplied weighting) cases.
func TestProcessIconBoxFilterMatchesReference(t *testing.T) {
	for _, alpha := range []bool{false, true} {
		name := "opaque"
		if alpha {
			name = "alpha"
		}
		img := image.NewNRGBA(image.Rect(0, 0, 1536, 1536))
		for y := 0; y < 1536; y++ {
			for x := 0; x < 1536; x++ {
				a := uint8(255)
				if alpha && (x+y)%7 == 0 {
					a = uint8(80 + (x+3*y)%160)
				}
				img.SetNRGBA(x, y, color.NRGBA{R: uint8(x + y), G: uint8(3 * x), B: uint8(y / 6), A: a})
			}
		}
		raw := encodeFixture(t, img)
		gen, err := ProcessIcon(raw)
		if err != nil {
			t.Fatalf("%s: ProcessIcon: %v", name, err)
		}
		ref := toNRGBA(img)
		ref1024, _ := resizeSquare(ref, 1024)
		refPNG, _ := encodePNG(ref1024)
		if !bytes.Equal(gen.Sizes[1024], refPNG) {
			t.Fatalf("%s: streaming 1536->1024 box filter differs from resizeSquare", name)
		}
	}
}

// TestProcessIconFileHugeChunkLengthNoAlloc pins the 44-byte attack fix: a
// tiny PNG whose ancillary chunk header declares a multi-GiB length must be
// rejected without allocating from the declared length. The old reader decoder
// did make([]byte, declaredLength) and OOM-killed the 48 MiB api container;
// this test runs the attack under a 24 MiB soft memory limit and asserts the
// heap barely moves (declared lengths 2 GiB, 1 GiB, 64 MiB).
func TestProcessIconFileHugeChunkLengthNoAlloc(t *testing.T) {
	oldLimit := debug.SetMemoryLimit(24 << 20)
	oldGC := debug.SetGCPercent(50)
	defer debug.SetMemoryLimit(oldLimit)
	defer debug.SetGCPercent(oldGC)

	attacks := []struct {
		name string
		len  uint32
	}{
		{"2g", 0x7ffffff0},
		{"1g", 1 << 30},
		{"64m", 64 << 20},
	}
	for _, a := range attacks {
		raw := hugeTextChunkPNG(t, 512, a.len)
		path := writeTempMaster(t, raw)
		runtime.GC()
		debug.FreeOSMemory()
		var before runtime.MemStats
		runtime.ReadMemStats(&before)
		sampler := startPeakHeapSampler()
		_, err := ProcessIconFile(path, map[int]bool{128: true})
		peak := sampler.Stop()
		if !errors.Is(err, ErrIconNotPNG) {
			t.Fatalf("%s-length attack: err = %v, want ErrIconNotPNG", a.name, err)
		}
		var after runtime.MemStats
		runtime.ReadMemStats(&after)
		// HeapSys must not grow by anything close to the declared length; a
		// make([]byte, declaredLength) would raise HeapSys by the declared size.
		if after.HeapSys > before.HeapSys+8<<20 {
			t.Fatalf("%s-length attack grew HeapSys from %d MiB to %d MiB", a.name, before.HeapSys>>20, after.HeapSys>>20)
		}
		if peak > 16<<20 {
			t.Fatalf("%s-length attack sampled peak HeapAlloc = %d MiB, want <= 16 MiB", a.name, peak>>20)
		}
	}
}

// writeTempMaster writes raw to a temp file and returns its path.
func writeTempMaster(t *testing.T, raw []byte) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "master.png")
	if err := os.WriteFile(path, raw, 0o600); err != nil {
		t.Fatalf("write temp master: %v", err)
	}
	return path
}

// TestProcessIconFileMatchesProcessIcon pins the upload path (ProcessIconFile
// on a spooled file) against ProcessIcon(raw):
//   - same ladder bytes and hashes for truecolor, truecolor-alpha, palette+tRNS,
//     gray, gray-alpha (all 8-bit layouts) and a 1536² master that exercises the
//     on-the-fly box filter;
//   - with keep={128} only the 128px preview is retained while the hash still
//     matches the full ProcessIcon ladder;
//   - 16-bit, Adam7-interlaced and malformed/oversized-length inputs are rejected
//     with the same typed errors as ProcessIcon.
func TestProcessIconFileMatchesProcessIcon(t *testing.T) {
	pal := color.Palette{
		color.NRGBA{R: 0x10, G: 0x20, B: 0x30, A: 0xff},
		color.NRGBA{R: 0xf0, G: 0x40, B: 0x80, A: 0xfe},
		color.NRGBA{R: 0x01, G: 0xfe, B: 0x07, A: 37},
		color.NRGBA{R: 0xaa, G: 0xbb, B: 0xcc, A: 0x00},
	}
	paletted := image.NewPaletted(image.Rect(0, 0, 512, 512), pal)
	gray := image.NewGray(image.Rect(0, 0, 512, 512))
	grayAlpha := image.NewNRGBA(image.Rect(0, 0, 512, 512))
	for y := 0; y < 512; y++ {
		for x := 0; x < 512; x++ {
			paletted.SetColorIndex(x, y, uint8((x+y)%4))
			gray.SetGray(x, y, color.Gray{Y: uint8(x + y)})
			grayAlpha.SetNRGBA(x, y, color.NRGBA{R: uint8(x), G: uint8(y), B: 0x33, A: uint8(255 - (x+y)%64)})
		}
	}
	cases := []struct {
		name string
		img  image.Image
	}{
		{"truecolor-512", truecolorFixture(512)},
		{"truecolor-alpha-512", truecolorAlphaFixture(512)},
		{"paletted-512", paletted},
		{"gray-512", gray},
		{"gray-alpha-512", grayAlpha},
		{"truecolor-1536", truecolorFixture(1536)},
	}
	for _, c := range cases {
		raw := encodeFixture(t, c.img)
		want, err := ProcessIcon(raw)
		if err != nil {
			t.Fatalf("%s: ProcessIcon: %v", c.name, err)
		}
		gotFull, err := ProcessIconFile(writeTempMaster(t, raw), nil)
		if err != nil {
			t.Fatalf("%s: ProcessIconFile(full): %v", c.name, err)
		}
		if gotFull.IconSha256 != want.IconSha256 || gotFull.MasterSha256 != want.MasterSha256 {
			t.Fatalf("%s: hash mismatch %s/%s vs %s/%s", c.name, gotFull.IconSha256, gotFull.MasterSha256, want.IconSha256, want.MasterSha256)
		}
		if len(gotFull.Sizes) != len(Sizes) {
			t.Fatalf("%s: full sizes = %d", c.name, len(gotFull.Sizes))
		}
		for _, size := range Sizes {
			if !bytes.Equal(gotFull.Sizes[size], want.Sizes[size]) {
				t.Fatalf("%s: size %d bytes differ from ProcessIcon", c.name, size)
			}
		}
		if gotFull.MasterPNG != nil {
			t.Fatalf("%s: ProcessIconFile must not retain master bytes on heap", c.name)
		}
		// Upload retention: only 128px kept, hash identical.
		up, err := ProcessIconFile(writeTempMaster(t, raw), map[int]bool{128: true})
		if err != nil {
			t.Fatalf("%s: ProcessIconFile(upload): %v", c.name, err)
		}
		if up.IconSha256 != want.IconSha256 {
			t.Fatalf("%s: upload hash mismatch", c.name)
		}
		if len(up.Sizes) != 1 || up.Sizes[128] == nil {
			t.Fatalf("%s: upload retained sizes = %d, want only 128", c.name, len(up.Sizes))
		}
		if !bytes.Equal(up.Sizes[128], want.Sizes[128]) {
			t.Fatalf("%s: upload 128px preview bytes differ", c.name)
		}
	}
	// Rejections match ProcessIcon's typed errors.
	rejectCases := []struct {
		name string
		raw  []byte
		want error
	}{
		{"16bit", fixturePNG16(t, 1024, 1024), ErrIconBitDepth},
		{"interlaced", fixtureInterlacedPNG(t, 1024, 1024), ErrIconInterlaced},
		{"not-png", []byte("hello"), ErrIconNotPNG},
		{"too-small", fixturePNG(t, 256, 256), ErrIconDimensions},
		{"truncated-no-iend", truncatePNG(t, fixturePNG(t, 512, 512), 12), ErrIconNotPNG},
		// 44-byte attack: sig+IHDR+tEXt header declaring ~2 GiB. Must be
		// rejected with no large allocation (the old make([]byte, n) path
		// OOM-killed the 48 MiB container).
		{"huge-tEXt-2g", hugeTextChunkPNG(t, 512, 0x7ffffff0), ErrIconNotPNG},
		{"huge-tEXt-1g", hugeTextChunkPNG(t, 512, 1<<30), ErrIconNotPNG},
		{"huge-tEXt-64m", hugeTextChunkPNG(t, 512, 64<<20), ErrIconNotPNG},
	}
	for _, tc := range rejectCases {
		if _, err := ProcessIconFile(writeTempMaster(t, tc.raw), map[int]bool{128: true}); !errors.Is(err, tc.want) {
			t.Errorf("%s: ProcessIconFile err = %v, want %v", tc.name, err, tc.want)
		}
		if _, _, _, err := decodePNGReaderToBase(bytes.NewReader(tc.raw)); !errors.Is(err, tc.want) {
			t.Errorf("%s: decodePNGReaderToBase err = %v, want %v", tc.name, err, tc.want)
		}
	}
}

// hugeTextChunkPNG builds a tiny valid-signature PNG: 8-byte signature + a
// 25-byte IHDR for size×size 8-bit RGBA + an ancillary tEXt chunk header (type
// + declared length) with NO payload. This is the 44-byte attack shape: the
// old reader decoder did make([]byte, declaredLength) from the header alone.
func hugeTextChunkPNG(t *testing.T, size int, declaredLen uint32) []byte {
	t.Helper()
	out := make([]byte, 0, 8+25+8)
	out = append(out, 0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n')
	ihdr := make([]byte, 13)
	binary.BigEndian.PutUint32(ihdr[0:4], uint32(size))
	binary.BigEndian.PutUint32(ihdr[4:8], uint32(size))
	ihdr[8] = 8  // bit depth
	ihdr[9] = 6  // RGBA
	ihdr[10] = 0 // compression
	ihdr[11] = 0 // filter
	ihdr[12] = 0 // interlace
	chunk := make([]byte, 4+4+13+4)
	binary.BigEndian.PutUint32(chunk[0:4], 13)
	copy(chunk[4:8], "IHDR")
	copy(chunk[8:21], ihdr)
	binary.BigEndian.PutUint32(chunk[21:25], crc32.ChecksumIEEE(chunk[4:21]))
	out = append(out, chunk...)
	// tEXt chunk header only (length + type); payload absent.
	head := make([]byte, 8)
	binary.BigEndian.PutUint32(head[0:4], declaredLen)
	copy(head[4:8], "tEXt")
	out = append(out, head...)
	return out
}

func truncatePNG(t *testing.T, raw []byte, n int) []byte {
	t.Helper()
	if n >= len(raw) {
		t.Fatalf("truncate %d from %d bytes", n, len(raw))
	}
	return append([]byte(nil), raw[:len(raw)-n]...)
}

func fixturePNG16(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewNRGBA64(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetNRGBA64(x, y, color.NRGBA64{R: uint16(x * 37), G: uint16(y * 53), B: 0x8888, A: 0xffff})
		}
	}
	return encodeFixture(t, img)
}

func fixtureGray16PNG(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewGray16(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetGray16(x, y, color.Gray16{Y: uint16(x*17 + y*29)})
		}
	}
	return encodeFixture(t, img)
}

func fixtureInterlacedPNG(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetNRGBA(x, y, color.NRGBA{R: uint8(x), G: uint8(y), B: 0x40, A: 0xff})
		}
	}
	var buf bytes.Buffer
	enc := png.Encoder{CompressionLevel: png.DefaultCompression}
	if err := enc.Encode(&buf, img); err != nil {
		t.Fatalf("encode interlaced fixture: %v", err)
	}
	raw := buf.Bytes()
	// PNG IHDR interlace byte is at offset 28 (8 sig + 4 len + 4 type + 8 w/h
	// + 1 depth + 1 color type + 1 compression + 1 filter). Flip 0 -> 1 and
	// recompute the IHDR CRC so the file is a valid Adam7-interlaced PNG.
	out := append([]byte(nil), raw...)
	out[28] = 1
	crc := crc32.ChecksumIEEE(out[12:29])
	binary.BigEndian.PutUint32(out[29:33], crc)
	return out
}

func truecolorFixture(size int) image.Image {
	img := image.NewRGBA(image.Rect(0, 0, size, size))
	for y := 0; y < size; y++ {
		for x := 0; x < size; x++ {
			img.SetRGBA(x, y, color.RGBA{R: uint8(x + 2*y), G: uint8(y), B: uint8(x / 3), A: 0xff})
		}
	}
	return img
}

func truecolorAlphaFixture(size int) image.Image {
	img := image.NewNRGBA(image.Rect(0, 0, size, size))
	for y := 0; y < size; y++ {
		for x := 0; x < size; x++ {
			img.SetNRGBA(x, y, color.NRGBA{R: uint8(x), G: uint8(y), B: uint8(x + y), A: uint8(255 - (x+y)%128)})
		}
	}
	return img
}

func encodeFixture(t *testing.T, img image.Image) []byte {
	t.Helper()
	var buf bytes.Buffer
	enc := png.Encoder{CompressionLevel: png.DefaultCompression}
	if err := enc.Encode(&buf, img); err != nil {
		t.Fatalf("encode fixture: %v", err)
	}
	return buf.Bytes()
}

// peakHeapSampler polls runtime.MemStats every 1ms in the background and
// records the maximum HeapAlloc observed, so tests assert a PEAK (not a
// post-GC live heap).
type peakHeapSampler struct {
	stop chan struct{}
	done chan struct{}
	peak uint64
}

func startPeakHeapSampler() *peakHeapSampler {
	s := &peakHeapSampler{stop: make(chan struct{}), done: make(chan struct{})}
	go func() {
		defer close(s.done)
		var m runtime.MemStats
		for {
			select {
			case <-s.stop:
				return
			default:
			}
			runtime.ReadMemStats(&m)
			if m.HeapAlloc > s.peak {
				s.peak = m.HeapAlloc
			}
			time.Sleep(time.Millisecond)
		}
	}()
	return s
}

func (s *peakHeapSampler) Stop() uint64 {
	close(s.stop)
	<-s.done
	return s.peak
}

// TestIconUploadThenPublishMemoryPeakWorstCase runs the real admin sequence
// (upload pipeline -> publish pipeline) in the same process on the worst-case
// accepted master (1536² 8-bit random-noise PNG, ~7 MiB) under a 24 MiB soft
// memory limit + GOGC=50, and asserts the PEAK HeapAlloc stays bounded while a
// background sampler polls MemStats every 1ms.
//
// The master is spooled to a temp file (page cache) as the HTTP middleware
// does: production upload reads the body into a file and publish streams the
// DB bytea back in 1 MiB chunks, so the master never exists as a Go heap slice
// during either phase. The heap therefore holds only the ≤4 MiB decoded base
// plus per-step encode buffers.
//
// A legacy-style retention (keeping every ladder PNG []byte in memory, the
// pre-fix publish behaviour) adds ~4.2 MiB of PNG bytes plus their encode
// buffers; the legacy check at the end of this test demonstrates the
// difference and guards the assertion from becoming vacuous.
func TestIconUploadThenPublishMemoryPeakWorstCase(t *testing.T) {
	if testing.Short() {
		t.Skip("short mode skips the 1536² noise memory test")
	}
	oldLimit := debug.SetMemoryLimit(24 << 20)
	oldGC := debug.SetGCPercent(50)
	defer debug.SetMemoryLimit(oldLimit)
	defer debug.SetGCPercent(oldGC)

	raw := noisePNG(t, 1536, 1536)
	if len(raw) < 6<<20 {
		t.Fatalf("noise fixture too small (%d bytes); worst-case needs a multi-MiB noise PNG", len(raw))
	}
	spool, err := os.CreateTemp(t.TempDir(), "master-*.png")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := spool.Write(raw); err != nil {
		t.Fatal(err)
	}
	if err := spool.Close(); err != nil {
		t.Fatal(err)
	}
	raw = nil // production: body lives in the spool file, not the heap
	runtime.GC()
	debug.FreeOSMemory()

	root := t.TempDir()
	pub := NewPublisher(root)
	sampler := startPeakHeapSampler()

	// Phase 1: upload pipeline (spooled-file decode + 128px preview only).
	up, err := ProcessIconFile(spool.Name(), map[int]bool{128: true})
	if err != nil {
		t.Fatalf("ProcessIconFile: %v", err)
	}
	if up.IconSha256 == "" || len(up.Sizes[128]) == 0 {
		t.Fatal("upload result incomplete")
	}
	up.Sizes = nil
	runtime.GC()
	debug.FreeOSMemory()

	// Phase 2: publish pipeline (same process, immediately after upload):
	// streams the master from a reader (standing in for the chunked DB read),
	// decodes row by row and writes each ladder step straight to disk.
	f, err := os.Open(spool.Name())
	if err != nil {
		t.Fatal(err)
	}
	published, iconSha, _, err := pub.PublishIconReader("noise-app", "Noise App", f, fileSize(t, spool.Name()))
	f.Close()
	peak := sampler.Stop()
	if err != nil {
		t.Fatalf("PublishIconReader: %v", err)
	}
	if iconSha != up.IconSha256 {
		t.Fatalf("publish hash %s != upload hash %s", iconSha, up.IconSha256)
	}
	if published.Bytes == 0 {
		t.Fatal("publish wrote no bytes")
	}
	const peakBudget = 16 << 20
	if peak > peakBudget {
		t.Fatalf("upload+publish PEAK HeapAlloc = %d MiB, want <= %d MiB", peak>>20, peakBudget>>20)
	}
	t.Logf("upload+publish sequence peak HeapAlloc = %d MiB (budget %d MiB), icon ladder bytes = %d", peak>>20, peakBudget>>20, published.Bytes)

	// Guard against a vacuous assertion: the pre-fix implementation ran
	// ProcessIcon(keep every step) for upload and again for publish, holding
	// the full master + all seven ladder PNG slices + encode buffers on the
	// heap. Reproduce that sequence here (raw master in heap + full ladder)
	// and assert it exceeds the same budget — i.e. this test WOULD fail on the
	// old implementation.
	legacySampler := startPeakHeapSampler()
	legacyRaw := rawFromFile(t, spool.Name())
	legacyUp, err := ProcessIcon(legacyRaw) // keeps all seven sizes
	if err != nil {
		t.Fatalf("legacy upload ProcessIcon: %v", err)
	}
	if legacyUp.IconSha256 == "" {
		t.Fatal("legacy upload incomplete")
	}
	legacyPub, err := pub2LegacyPublish(t, legacyRaw)
	if err != nil {
		t.Fatalf("legacy publish: %v", err)
	}
	legacyPeak := legacySampler.Stop()
	if legacyPeak <= peakBudget {
		t.Fatalf("legacy full-ladder upload+publish peak %d MiB did not exceed budget %d MiB; the peak assertion cannot detect the regression it guards against", legacyPeak>>20, peakBudget>>20)
	}
	t.Logf("legacy full-ladder upload+publish peak = %d MiB (exceeds budget %d MiB) vs streaming %d MiB; legacy ladder bytes = %d",
		legacyPeak>>20, peakBudget>>20, peak>>20, legacyPub)
}

// pub2LegacyPublish mimics the pre-fix publish memory profile: keep the full
// ladder from ProcessIcon in memory and write all seven steps as byte slices
// (the old PublishIcon path).
func pub2LegacyPublish(t *testing.T, raw []byte) (int, error) {
	t.Helper()
	gen, err := ProcessIcon(raw)
	if err != nil {
		return 0, err
	}
	root := t.TempDir()
	pub := NewPublisher(root)
	if _, err := pub.PublishIcon("legacy-app", "Legacy App", gen); err != nil {
		return 0, err
	}
	total := 0
	for _, size := range Sizes {
		total += len(gen.Sizes[size])
	}
	// Keep references alive across the sampler stop to model the retained
	// ladder the old handler held until its response was written.
	runtime.KeepAlive(gen)
	return total, nil
}

func fileSize(t *testing.T, path string) int64 {
	t.Helper()
	fi, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	return fi.Size()
}

func rawFromFile(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func noisePNG(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	// Deterministic xorshift noise: incompressible, so the PNG stays near the
	// raw 3 bytes/px size and stresses the encoder buffers.
	state := uint32(0x9e3779b9)
	next := func() uint8 {
		state ^= state << 13
		state ^= state >> 17
		state ^= state << 5
		return uint8(state)
	}
	for y := 0; y < h; y++ {
		row := img.Pix[y*img.Stride : y*img.Stride+w*4]
		for x := 0; x < w; x++ {
			row[4*x] = next()
			row[4*x+1] = next()
			row[4*x+2] = next()
			row[4*x+3] = 0xff
		}
	}
	return encodeFixture(t, img)
}

func TestValidatePublicInfo(t *testing.T) {
	ok := PublicInfo{Key: "account", Name: "FDE2E 账号", Summary: "统一登录中心与用户端", Description: "账号站是 FDE2E 的统一登录中心与用户端。", Category: "hub", Keywords: []string{" 账号 ", "登录"}}
	if err := ValidatePublicInfo(&ok); err != nil {
		t.Fatalf("valid info rejected: %v", err)
	}
	if ok.Kind != "app" || ok.PublisherID != "fde2e" {
		t.Fatalf("defaults = %q/%q", ok.Kind, ok.PublisherID)
	}
	if len(ok.Keywords) != 2 || ok.Keywords[0] != "账号" {
		t.Fatalf("keywords not trimmed: %v", ok.Keywords)
	}
	bad := []PublicInfo{
		{Key: "Bad_Key", Name: "x", Summary: "y", Description: "z", Category: "hub", Keywords: []string{"k"}},
		{Key: "bad-path/..", Name: "x", Summary: "y", Description: "z", Category: "hub", Keywords: []string{"k"}},
		{Key: "account", Name: "", Summary: "y", Description: "z", Category: "hub", Keywords: []string{"k"}},
		{Key: "account", Name: "x", Summary: "", Description: "z", Category: "hub", Keywords: []string{"k"}},
		{Key: "account", Name: "x", Summary: "y", Description: "", Category: "hub", Keywords: []string{"k"}},
		{Key: "account", Name: "x", Summary: "y", Description: "z", Category: "nope", Keywords: []string{"k"}},
		{Key: "account", Name: "x", Summary: "y", Description: "z", Category: "hub", Kind: "nope", Keywords: []string{"k"}},
		{Key: "account", Name: "x", Summary: "y", Description: "z", Category: "hub", PublisherID: "other", Keywords: []string{"k"}},
		// Empty keyword list rejected (catalog requires keywords array, but empty
		// list is meaningless for the storefront; whitespace entry is rejected).
		{Key: "account", Name: "x", Summary: "y", Description: "z", Category: "hub", Keywords: nil},
		{Key: "account", Name: "x", Summary: "y", Description: "z", Category: "hub", Keywords: []string{"k", "  "}},
		// 17 keywords rejected.
		{Key: "account", Name: "x", Summary: "y", Description: "z", Category: "hub", Keywords: make17()},
		// NUL byte rejected at validation (PostgreSQL text cannot store NUL).
		{Key: "account", Name: "x\x00", Summary: "y", Description: "z", Category: "hub", Keywords: []string{"k"}},
		{Key: "account", Name: "x", Summary: "y", Description: "z", Category: "hub", Keywords: []string{"k\x00"}},
		// summary > 40 and description > 800 rejected.
		{Key: "account", Name: "x", Summary: strings.Repeat("y", 41), Description: "z", Category: "hub", Keywords: []string{"k"}},
		{Key: "account", Name: "x", Summary: "y", Description: strings.Repeat("z", 801), Category: "hub", Keywords: []string{"k"}},
	}
	for i, info := range bad {
		if err := ValidatePublicInfo(&info); err == nil {
			t.Errorf("case %d: expected validation error for %+v", i, info)
		}
	}
	if err := ValidateAppKey("0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"); err == nil {
		t.Fatal("64-hex key must be rejected (collides with hash dir)")
	}
}

func make17() []string {
	out := make([]string, 17)
	for i := range out {
		out[i] = "k"
	}
	return out
}

func TestPublisherWritesAdditiveBundle(t *testing.T) {
	root := t.TempDir()
	// Seed an existing CI-generated icons/index.json with a catalog entry.
	if err := os.MkdirAll(filepath.Join(root, "icons"), 0o755); err != nil {
		t.Fatal(err)
	}
	existing := `{"version":1,"sizes":[16,32,64,128,256,512,1024],"apps":{"chat":{"name":"Chat","sha256":"` + repeat64("a") + `","masterSha256":"` + repeat64("b") + `","sizes":[16,32,64,128,256,512,1024]}}}`
	if err := os.WriteFile(filepath.Join(root, "icons", "index.json"), []byte(existing), 0o644); err != nil {
		t.Fatal(err)
	}

	pub := NewPublisher(root)
	if !pub.Configured() {
		t.Fatal("publisher should be configured")
	}
	doc := PublicAppDocument{Key: "account", Name: "FDE2E 账号", Summary: "统一登录中心与用户端", Description: "账号站。", Category: "hub", Kind: "app", PublisherID: "fde2e", Keywords: []string{"账号", "登录"}}
	appRes, err := pub.PublishApp(doc)
	if err != nil {
		t.Fatalf("PublishApp: %v", err)
	}
	if appRes.Path != "/api/v1/app-public/account.json" {
		t.Fatalf("app path = %q", appRes.Path)
	}
	raw, err := os.ReadFile(filepath.Join(root, "api", "v1", "app-public", "account.json"))
	if err != nil {
		t.Fatalf("read published app: %v", err)
	}
	var round PublicAppDocument
	if err := json.Unmarshal(raw, &round); err != nil || round.Key != "account" || round.Name != "FDE2E 账号" {
		t.Fatalf("published doc = %+v (%v)", round, err)
	}
	var index PublicAppIndex
	idxRaw, _ := os.ReadFile(filepath.Join(root, "api", "v1", "app-public", "index.json"))
	if err := json.Unmarshal(idxRaw, &index); err != nil || len(index.Apps) != 1 || index.Apps[0].Key != "account" {
		t.Fatalf("public index = %+v (%v)", index, err)
	}

	gen, err := ProcessIcon(fixturePNG(t, 512, 512))
	if err != nil {
		t.Fatalf("ProcessIcon: %v", err)
	}
	iconRes, err := pub.PublishIcon("account", "FDE2E 账号", gen)
	if err != nil {
		t.Fatalf("PublishIcon: %v", err)
	}
	if iconRes.Bytes == 0 {
		t.Fatal("icon bytes = 0")
	}
	for _, size := range Sizes {
		namePath := filepath.Join(root, "icons", "account", itoa(size)+".png")
		hashPath := filepath.Join(root, "icons", gen.IconSha256, itoa(size)+".png")
		nameBytes, err := os.ReadFile(namePath)
		if err != nil {
			t.Fatalf("name route %d: %v", size, err)
		}
		hashBytes, err := os.ReadFile(hashPath)
		if err != nil {
			t.Fatalf("hash route %d: %v", size, err)
		}
		if !bytes.Equal(nameBytes, hashBytes) || !bytes.Equal(nameBytes, gen.Sizes[size]) {
			t.Fatalf("size %d bytes mismatch", size)
		}
	}
	// icons/index.json keeps the existing chat entry and adds account.
	var iconIndex IconIndex
	idxRaw, _ = os.ReadFile(filepath.Join(root, "icons", "index.json"))
	if err := json.Unmarshal(idxRaw, &iconIndex); err != nil {
		t.Fatalf("decode icons index: %v", err)
	}
	if _, ok := iconIndex.Apps["chat"]; !ok {
		t.Fatal("existing chat entry dropped from icons/index.json")
	}
	acct, ok := iconIndex.Apps["account"]
	if !ok {
		t.Fatal("account entry missing from icons/index.json")
	}
	if acct.Sha256 != gen.IconSha256 || acct.MasterSha256 != gen.MasterSha256 || acct.Name != "FDE2E 账号" || len(acct.Sizes) != 7 {
		t.Fatalf("account index entry = %+v", acct)
	}
	if acct.Namespace != HiveIconHashNamespace {
		t.Fatalf("account namespace = %q, want %q", acct.Namespace, HiveIconHashNamespace)
	}
	if len(iconIndex.Sizes) != 7 {
		t.Fatalf("index sizes = %v", iconIndex.Sizes)
	}
	// A CI-generated key (chat, no namespace) must NOT be overwritten by Hive.
	if _, err := pub.PublishIcon("chat", "Chat", gen); !errors.Is(err, ErrIconOwnedByCI) {
		t.Fatalf("publish over CI key err = %v, want ErrIconOwnedByCI", err)
	}
	// CI entry untouched after refusal.
	idxRaw, _ = os.ReadFile(filepath.Join(root, "icons", "index.json"))
	if err := json.Unmarshal(idxRaw, &iconIndex); err != nil {
		t.Fatalf("decode icons index after refusal: %v", err)
	}
	if chat := iconIndex.Apps["chat"]; chat.Sha256 != repeat64("a") || chat.Namespace != "" {
		t.Fatalf("chat entry changed after refusal: %+v", chat)
	}
}

func TestPublisherFailClosedAndConcurrency(t *testing.T) {
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "icons"), 0o755); err != nil {
		t.Fatal(err)
	}
	corrupt := "{not json"
	if err := os.WriteFile(filepath.Join(root, "icons", "index.json"), []byte(corrupt), 0o644); err != nil {
		t.Fatal(err)
	}
	pub := NewPublisher(root)
	gen, err := ProcessIcon(fixturePNG(t, 512, 512))
	if err != nil {
		t.Fatalf("ProcessIcon: %v", err)
	}
	if _, err := pub.PublishIcon("account", "FDE2E 账号", gen); err == nil || !errors.Is(err, ErrCorruptPublishState) {
		t.Fatalf("corrupt index err = %v, want ErrCorruptPublishState", err)
	}
	// Corrupt file must be left untouched (fail closed).
	raw, _ := os.ReadFile(filepath.Join(root, "icons", "index.json"))
	if string(raw) != corrupt {
		t.Fatalf("corrupt index was rewritten: %q", raw)
	}

	// Concurrency: parallel publishes for distinct keys must all land in index.
	root2 := t.TempDir()
	pub2 := NewPublisher(root2)
	type result struct {
		key string
		err error
	}
	results := make(chan result, 8)
	for i := 0; i < 8; i++ {
		key := "app-" + itoa(i)
		go func() {
			_, err := pub2.PublishIcon(key, "App "+key, gen)
			results <- result{key: key, err: err}
		}()
	}
	for i := 0; i < 8; i++ {
		r := <-results
		if r.err != nil {
			t.Fatalf("parallel publish %s: %v", r.key, r.err)
		}
	}
	var index IconIndex
	idxRaw, err := os.ReadFile(filepath.Join(root2, "icons", "index.json"))
	if err != nil {
		t.Fatalf("read index: %v", err)
	}
	if err := json.Unmarshal(idxRaw, &index); err != nil {
		t.Fatalf("decode index: %v", err)
	}
	if len(index.Apps) != 8 {
		t.Fatalf("parallel publish lost entries: %d, want 8", len(index.Apps))
	}
}

// TestPNGChunkFilterGoldenVector pins FilterPNGForHash: only IHDR/PLTE/IDAT/
// IEND are kept (ancillary iCCP/tEXt/eXIf chunks are dropped), so the hash
// input is stable across encoders that attach different metadata.
func TestPNGChunkFilterGoldenVector(t *testing.T) {
	img := image.NewNRGBA(image.Rect(0, 0, 2, 2))
	img.SetNRGBA(0, 0, color.NRGBA{R: 0x10, G: 0x20, B: 0x30, A: 0xff})
	img.SetNRGBA(1, 0, color.NRGBA{R: 0x40, G: 0x50, B: 0x60, A: 0xff})
	img.SetNRGBA(0, 1, color.NRGBA{R: 0x70, G: 0x80, B: 0x90, A: 0xff})
	img.SetNRGBA(1, 1, color.NRGBA{R: 0xa0, G: 0xb0, B: 0xc0, A: 0x80})
	var buf bytes.Buffer
	enc := png.Encoder{CompressionLevel: png.DefaultCompression}
	if err := enc.Encode(&buf, img); err != nil {
		t.Fatalf("encode: %v", err)
	}
	raw := buf.Bytes()
	const wantRaw = "89504e470d0a1a0a0000000d494844520000000200000002080600000072b60d240000001f49444154789c001200edff04102030ff30303000046060600030303081030025210429d669854a0000000049454e44ae426082"
	if hex.EncodeToString(raw) != wantRaw {
		t.Fatalf("fixture PNG bytes changed; update golden vectors")
	}
	filtered := FilterPNGForHash(raw)
	const wantFilteredLen = 88
	const wantFilteredSha = "b049be39253e62e327142a12c13412302f02a67b3d4a69739040d39085ce41a4"
	if len(filtered) != wantFilteredLen {
		t.Fatalf("filtered len = %d, want %d", len(filtered), wantFilteredLen)
	}
	sum := sha256.Sum256(filtered)
	if hex.EncodeToString(sum[:]) != wantFilteredSha {
		t.Fatalf("filtered sha = %s, want %s", hex.EncodeToString(sum[:]), wantFilteredSha)
	}

	// Inserting an ancillary tEXt chunk must not change the hash input.
	textChunk := make([]byte, 0, 64)
	data := []byte("Comment\x00hello")
	textChunk = append(textChunk, 0, 0, 0, uint8(len(data)))
	textChunk = append(textChunk, 't', 'E', 'X', 't')
	textChunk = append(textChunk, data...)
	textChunk = append(textChunk, 0, 0, 0, 0) // placeholder CRC (filter drops the chunk anyway)
	withText := append([]byte{}, raw[:33]...)
	withText = append(withText, textChunk...)
	withText = append(withText, raw[33:]...)
	if !bytes.Equal(FilterPNGForHash(withText), filtered) {
		t.Fatal("ancillary tEXt chunk leaked into the hash input")
	}
}

func TestPublisherUnconfiguredAndBadRoot(t *testing.T) {
	pub := NewPublisher("")
	if pub.Configured() {
		t.Fatal("empty dir must be unconfigured")
	}
	if _, err := pub.PublishApp(PublicAppDocument{Key: "account"}); err != ErrPublishUnconfigured {
		t.Fatalf("err = %v, want ErrPublishUnconfigured", err)
	}
	missing := NewPublisher(filepath.Join(t.TempDir(), "does-not-exist"))
	if _, err := missing.PublishApp(PublicAppDocument{Key: "account"}); err == nil {
		t.Fatal("missing publish dir must fail")
	}
	file := filepath.Join(t.TempDir(), "not-a-dir")
	if err := os.WriteFile(file, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	notDir := NewPublisher(file)
	if _, err := notDir.PublishApp(PublicAppDocument{Key: "account"}); err == nil {
		t.Fatal("non-directory publish root must fail")
	}
}

// TestPublisherUsable pins Usable(): configured + existing directory +
// writable root is the only true case (the list endpoints' publishConfigured).
func TestPublisherUsable(t *testing.T) {
	if (*Publisher)(nil).Usable() {
		t.Fatal("nil publisher must not be usable")
	}
	if NewPublisher("").Usable() {
		t.Fatal("unconfigured publisher must not be usable")
	}
	if NewPublisher(filepath.Join(t.TempDir(), "missing")).Usable() {
		t.Fatal("missing publish dir must not be usable")
	}
	fileRoot := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(fileRoot, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if NewPublisher(fileRoot).Usable() {
		t.Fatal("non-directory publish root must not be usable")
	}
	// Read-only directory (chmod 0555) must not be usable as non-root; root
	// bypasses the mode check, so skip the assertion when ruid==0.
	roRoot := t.TempDir()
	if err := os.Chmod(roRoot, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(roRoot, 0o755) })
	if os.Geteuid() != 0 && NewPublisher(roRoot).Usable() {
		t.Fatal("read-only publish dir must not be usable")
	}
	okRoot := t.TempDir()
	pub := NewPublisher(okRoot)
	if !pub.Usable() {
		t.Fatalf("writable publish dir not usable: %v", pub.checkRoot())
	}
	// Usable must not leave probe files behind.
	entries, err := os.ReadDir(okRoot)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), ".write-probe-") {
			t.Fatalf("write probe left behind: %s", entry.Name())
		}
	}
}

func TestClientFetchesManifestAndIcons(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/api/v1/manifest", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("User-Agent") != UserAgent {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"revision":"abc","generatedAt":"2026-12-20T06:39:44Z","apps":[{"id":"center","name":"FDE2E Center","publisherId":"fde2e","kind":"app","category":"hub","keywords":["center"],"summary":"s","description":"d","icons":{"default":{"sha256":"x","sizes":[16],"fmt":"png"}},"latestVersion":{"version":"0.1.17","releasedAt":"2026-11-03T03:18:46Z","status":"published"},"availability":"available"}]}`))
	})
	mux.HandleFunc("/icons/index.json", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"version":1,"sizes":[16,32,64,128,256,512,1024],"apps":{"chat":{"name":"Chat","sha256":"` + repeat64("c") + `","masterSha256":"` + repeat64("d") + `","sizes":[16,32,64,128,256,512,1024]}}}`))
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	client := NewClient(srv.URL)
	manifest, cErr := client.Manifest(context.Background())
	if cErr != nil {
		t.Fatalf("Manifest: %v", cErr)
	}
	if manifest.Revision != "abc" || len(manifest.Apps) != 1 || manifest.Apps[0].LatestVersion.Version != "0.1.17" {
		t.Fatalf("manifest = %+v", manifest)
	}
	icons, cErr := client.Icons(context.Background())
	if cErr != nil {
		t.Fatalf("Icons: %v", cErr)
	}
	if icons.Apps["chat"].Name != "Chat" || len(icons.Sizes) != 7 {
		t.Fatalf("icons = %+v", icons)
	}

	// 404 maps to KindNotFound.
	notFound := NewClient(srv.URL + "/missing")
	if _, err := notFound.Manifest(context.Background()); err == nil || err.Kind != KindNotFound {
		t.Fatalf("missing path err = %v", err)
	}

	// Unreachable server maps to KindUnavailable, never panics.
	closed := httptest.NewServer(mux)
	origin := closed.URL
	closed.Close()
	down := NewClient(origin)
	if _, err := down.Icons(context.Background()); err == nil || err.Kind != KindUnavailable {
		t.Fatalf("down err = %v", err)
	}
	// Nil client behaves as unavailable.
	var nilClient *Client
	if _, err := nilClient.Manifest(context.Background()); err == nil {
		t.Fatal("nil client must fail")
	}
	if nilClient.Origin() != "" {
		t.Fatal("nil client origin must be empty")
	}
}

func repeat64(s string) string {
	out := ""
	for len(out) < 64 {
		out += s
	}
	return out[:64]
}

func itoa(v int) string {
	if v == 0 {
		return "0"
	}
	var buf [8]byte
	i := len(buf)
	for v > 0 {
		i--
		buf[i] = byte('0' + v%10)
		v /= 10
	}
	return string(buf[i:])
}

// toNRGBA is the TEST-ONLY reference conversion (stdlib decode -> NRGBA) used
// to compare against the production streaming decoder. Production code no
// longer uses it (it would allocate the full-size image the streaming path
// avoids).
func toNRGBA(src image.Image) *image.NRGBA {
	switch typed := src.(type) {
	case *image.NRGBA:
		return typed
	case *image.RGBA:
		if !opaqueRGBA(typed) {
			pix := typed.Pix
			for i := 0; i+4 <= len(pix); i += 4 {
				a := pix[i+3]
				if a == 0 || a == 0xff {
					continue
				}
				pix[i] = uint8(uint32(pix[i]) * 255 / uint32(a))
				pix[i+1] = uint8(uint32(pix[i+1]) * 255 / uint32(a))
				pix[i+2] = uint8(uint32(pix[i+2]) * 255 / uint32(a))
			}
		}
		return &image.NRGBA{Pix: typed.Pix, Stride: typed.Stride, Rect: typed.Rect}
	}
	b := src.Bounds()
	dst := image.NewNRGBA(image.Rect(0, 0, b.Dx(), b.Dy()))
	draw.Draw(dst, dst.Bounds(), src, b.Min, draw.Src)
	return dst
}

// opaqueRGBA reports whether every pixel has alpha 0xff (local helper so the
// image/stdlib import stays minimal; equivalent to image.Opaque for *image.RGBA).
func opaqueRGBA(img *image.RGBA) bool {
	for i := 3; i < len(img.Pix); i += 4 {
		if img.Pix[i] != 0xff {
			return false
		}
	}
	return true
}
