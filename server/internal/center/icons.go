package center

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"image"
	"image/draw"
	"image/png"
	"math"
)

// Icon errors. Callers map them to 400 E_VALIDATION / 413.
var (
	ErrIconTooLarge   = errors.New("center: icon master exceeds byte budget")
	ErrIconNotPNG     = errors.New("center: icon master is not a valid PNG")
	ErrIconDimensions = errors.New("center: icon master must be square 512..1024 px")
	ErrIconEmpty      = errors.New("center: empty icon body")
)

// GeneratedIcon holds the processed master and the 7-size ladder.
type GeneratedIcon struct {
	// MasterPNG is the original uploaded bytes (persisted for future re-derive).
	MasterPNG    []byte
	MasterSha256 string
	Width        int
	Height       int
	// Sizes maps size -> PNG bytes.
	Sizes map[int][]byte
	// IconSha256 is the IconSet hash: sha256 over key-chunk-filtered PNG bytes
	// concatenated in ascending size order (same rule as gen-api.mjs).
	IconSha256 string
}

// ProcessIcon validates an uploaded PNG master and derives the canonical icon
// ladder. It never writes to disk. Memory stays bounded (~2 source RGBA
// buffers) because the container runs under a 48 MiB cap.
func ProcessIcon(raw []byte) (*GeneratedIcon, error) {
	if len(raw) == 0 {
		return nil, ErrIconEmpty
	}
	if len(raw) > MaxIconBytes {
		return nil, ErrIconTooLarge
	}
	if !bytes.HasPrefix(raw, []byte("\x89PNG\r\n\x1a\n")) {
		return nil, ErrIconNotPNG
	}
	cfg, err := png.DecodeConfig(bytes.NewReader(raw))
	if err != nil {
		return nil, ErrIconNotPNG
	}
	if cfg.Width != cfg.Height || cfg.Width < MinMasterPx || cfg.Width > MaxMasterPx {
		return nil, ErrIconDimensions
	}
	src, err := png.Decode(bytes.NewReader(raw))
	if err != nil {
		return nil, ErrIconNotPNG
	}
	if src.Bounds().Dx() != cfg.Width || src.Bounds().Dy() != cfg.Height {
		return nil, ErrIconNotPNG
	}

	masterSum := sha256.Sum256(raw)
	out := &GeneratedIcon{
		MasterPNG:    raw,
		MasterSha256: hex.EncodeToString(masterSum[:]),
		Width:        cfg.Width,
		Height:       cfg.Height,
		Sizes:        make(map[int][]byte, len(Sizes)),
	}

	// Hash input: key chunks of each encoded PNG in ascending size order.
	hash := sha256.New()
	for _, size := range Sizes {
		encoded, encErr := encodeSquarePNG(src, size)
		if encErr != nil {
			return nil, encErr
		}
		out.Sizes[size] = encoded
		hash.Write(filterPNGForHash(encoded))
	}
	out.IconSha256 = hex.EncodeToString(hash.Sum(nil))
	return out, nil
}

// encodeSquarePNG area-averages src into a size×size NRGBA image and encodes
// it as PNG. Box filtering is deterministic, allocates only the destination
// and avoids the large float buffers of kernel scalers.
func encodeSquarePNG(src image.Image, size int) ([]byte, error) {
	b := src.Bounds()
	sw, sh := b.Dx(), b.Dy()
	dst := image.NewNRGBA(image.Rect(0, 0, size, size))
	if sw == size && sh == size {
		// Same size: copy pixels (alpha-preserving) without resampling.
		draw.Draw(dst, dst.Bounds(), src, b.Min, draw.Src)
	} else {
		scaleX := float64(sw) / float64(size)
		scaleY := float64(sh) / float64(size)
		for dy := 0; dy < size; dy++ {
			y0 := float64(dy) * scaleY
			y1 := float64(dy+1) * scaleY
			for dx := 0; dx < size; dx++ {
				x0 := float64(dx) * scaleX
				x1 := float64(dx+1) * scaleX
				var rSum, gSum, bSum, aSum, wSum float64
				// Iterate integer source pixels overlapped by the box.
				for sy := int(math.Floor(y0)); sy < int(math.Ceil(y1)) && sy < sh; sy++ {
					if sy < 0 {
						continue
					}
					wy := math.Min(y1, float64(sy+1)) - math.Max(y0, float64(sy))
					if wy <= 0 {
						continue
					}
					for sx := int(math.Floor(x0)); sx < int(math.Ceil(x1)) && sx < sw; sx++ {
						if sx < 0 {
							continue
						}
						wx := math.Min(x1, float64(sx+1)) - math.Max(x0, float64(sx))
						if wx <= 0 {
							continue
						}
						w := wx * wy
						pr, pg, pb, pa := src.At(b.Min.X+sx, b.Min.Y+sy).RGBA()
						// color.RGBA is alpha-premultiplied 16-bit; average premultiplied
						// values then un-premultiply to NRGBA to avoid dark fringes.
						rSum += float64(pr) * w
						gSum += float64(pg) * w
						bSum += float64(pb) * w
						aSum += float64(pa) * w
						wSum += w
					}
				}
				if wSum == 0 {
					continue
				}
				idx := dst.PixOffset(dx, dy)
				a := aSum / wSum
				if a <= 0 {
					dst.Pix[idx+3] = 0
					continue
				}
				dst.Pix[idx] = clamp8((rSum / wSum) * 0xffff / a)
				dst.Pix[idx+1] = clamp8((gSum / wSum) * 0xffff / a)
				dst.Pix[idx+2] = clamp8((bSum / wSum) * 0xffff / a)
				dst.Pix[idx+3] = clamp8(a)
			}
		}
	}
	var buf bytes.Buffer
	enc := png.Encoder{CompressionLevel: png.BestCompression}
	if err := enc.Encode(&buf, dst); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func clamp8(v float64) uint8 {
	if v <= 0 {
		return 0
	}
	if v >= 0xffff {
		return 255
	}
	return uint8(math.Round(v / 0x101))
}

// filterPNGForHash keeps only IHDR/PLTE/IDAT/IEND chunks (the pixel-content
// hash rule from gen-api.mjs pngForHash).
func filterPNGForHash(buf []byte) []byte {
	if len(buf) < 8 || buf[0] != 0x89 || buf[1] != 'P' || buf[2] != 'N' || buf[3] != 'G' {
		return buf
	}
	out := make([]byte, 0, len(buf))
	out = append(out, buf[:8]...)
	o := 8
	for o+12 <= len(buf) {
		length := int(uint32(buf[o])<<24 | uint32(buf[o+1])<<16 | uint32(buf[o+2])<<8 | uint32(buf[o+3]))
		typ := string(buf[o+4 : o+8])
		end := o + 12 + length
		if length < 0 || end > len(buf) {
			break
		}
		switch typ {
		case "IHDR", "PLTE", "IDAT", "IEND":
			out = append(out, buf[o:end]...)
		}
		o = end
	}
	return out
}
