// Package avatar validates and normalizes uploaded account avatars.
//
// The client crops a square image in the browser and encodes it as WebP; the
// server still treats the body as untrusted bytes:
//
//   - sniff the real format from content (WebP/PNG/JPEG/GIF), never Content-Type;
//   - read only the image header (DecodeConfig) before allocating pixels and
//     reject any image whose width or height exceeds 256px;
//   - center-crop to a square, resample to 256x256, then derive 128x128 and
//     64x64 with CatmullRom;
//   - encode all three sizes as lossy WebP and guarantee the 256 variant fits
//     within MaxBytes (51200 bytes) by walking a quality ladder, falling back
//     to progressive channel posterization for adversarial high-entropy inputs.
package avatar

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	stddraw "image/draw"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"

	"github.com/gen2brain/webp"
	xdraw "golang.org/x/image/draw"
)

const (
	// MaxBytes is the hard per-avatar byte budget (50 KiB) enforced by the
	// HTTP body limit and guaranteed for the 256px variant.
	MaxBytes = 51200
	// MaxDimension is the largest accepted source edge in pixels.
	MaxDimension = 256
	// Size64, Size128 and Size256 are the three stored variants.
	Size64  = 64
	Size128 = 128
	Size256 = 256
)

// Errors returned by Process. HTTP maps ErrInvalid/ErrDimensions/ErrTooComplex
// to 400 E_VALIDATION; anything else is an internal failure.
var (
	// ErrInvalid means the payload is empty, not a supported image, or corrupt.
	ErrInvalid = errors.New("avatar: invalid image")
	// ErrDimensions means the decoded header exceeds MaxDimension on either edge.
	ErrDimensions = errors.New("avatar: image dimensions exceed 256px")
	// ErrTooComplex means even the most aggressive compression step could not
	// fit the 256px variant within MaxBytes.
	ErrTooComplex = errors.New("avatar: image content cannot be compressed within 50 KiB")
)

// Result holds the three encoded WebP variants plus the source metadata
// recorded in account_avatars.
type Result struct {
	Image64  []byte
	Image128 []byte
	Image256 []byte
	// Width and Height are the source image dimensions (1..256).
	Width  int
	Height int
	// SourceFormat is one of webp, png, jpeg, gif.
	SourceFormat string
}

// qualityLadder is walked from high to low until the 256px WebP fits MaxBytes.
// The first entry keeps normal photos visually crisp; lower entries only matter
// for high-entropy adversarial images.
var qualityLadder = []int{85, 75, 65, 55, 45, 38, 32, 26, 20, 14, 10, 6, 3, 1}

// posterizeLadder kicks in only when every quality still exceeds MaxBytes.
// Reducing each channel to fewer levels (5,4,3,2,1 bits) caps the entropy so
// WebP's lossy mode can always fit a 256x256 frame under 51200 bytes.
var posterizeLadder = []uint{7, 6, 5, 4, 3, 2, 1}

// posterizeQualities is the short quality set tried for each posterized frame.
var posterizeQualities = []int{85, 40, 10, 1}

// Process validates raw bytes, center-crops and resamples them to 256x256 and
// derives 64x64/128x128, returning three WebP images. Image256 is guaranteed
// to be <= MaxBytes.
func Process(raw []byte) (res Result, err error) {
	// The pure-Go libwebp wasm build is defensive, but treat any panic from a
	// hostile bitstream as a corrupt image instead of crashing the request.
	defer func() {
		if r := recover(); r != nil {
			res = Result{}
			err = ErrInvalid
		}
	}()

	if len(raw) == 0 {
		return Result{}, ErrInvalid
	}
	format, cfg, cfgErr := sniffConfig(raw)
	if cfgErr != nil {
		return Result{}, cfgErr
	}
	width, height := cfg.Width, cfg.Height
	if width <= 0 || height <= 0 {
		return Result{}, ErrInvalid
	}
	if width > MaxDimension || height > MaxDimension {
		return Result{}, ErrDimensions
	}

	img, decodeErr := decodeImage(raw, format)
	if decodeErr != nil || img == nil {
		return Result{}, ErrInvalid
	}
	bounds := img.Bounds()
	if bounds.Dx() <= 0 || bounds.Dy() <= 0 {
		return Result{}, ErrInvalid
	}

	canonical := image.NewNRGBA(image.Rect(0, 0, Size256, Size256))
	side := bounds.Dx()
	if bounds.Dy() < side {
		side = bounds.Dy()
	}
	crop := image.Rect(
		bounds.Min.X+(bounds.Dx()-side)/2,
		bounds.Min.Y+(bounds.Dy()-side)/2,
		bounds.Min.X+(bounds.Dx()-side)/2+side,
		bounds.Min.Y+(bounds.Dy()-side)/2+side,
	)
	if side == Size256 {
		stddraw.Draw(canonical, canonical.Bounds(), img, crop.Min, stddraw.Src)
	} else {
		xdraw.CatmullRom.Scale(canonical, canonical.Bounds(), img, crop, xdraw.Src, nil)
	}

	image256, source, quality, encErr := encode256WithinBudget(canonical)
	if encErr != nil {
		return Result{}, encErr
	}
	image128, err := scaledVariant(source, Size128, quality)
	if err != nil {
		return Result{}, err
	}
	image64, err := scaledVariant(source, Size64, quality)
	if err != nil {
		return Result{}, err
	}
	if len(image128) > MaxBytes || len(image64) > MaxBytes {
		return Result{}, ErrTooComplex
	}

	return Result{
		Image64:      image64,
		Image128:     image128,
		Image256:     image256,
		Width:        width,
		Height:       height,
		SourceFormat: format,
	}, nil
}

// sniffConfig identifies the format by content and reads only the header.
// WebP support in gen2brain/webp is recognised explicitly via its RIFF magic
// (webp.DecodeConfig works on WebP, while image.DecodeConfig returns 0x0).
func sniffConfig(raw []byte) (string, image.Config, error) {
	if isWebP(raw) {
		cfg, err := webp.DecodeConfig(bytes.NewReader(raw))
		if err != nil {
			return "", image.Config{}, ErrInvalid
		}
		return "webp", cfg, nil
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(raw))
	if err != nil {
		return "", image.Config{}, ErrInvalid
	}
	switch format {
	case "png", "jpeg", "gif":
		return format, cfg, nil
	case "webp":
		// Non-standard magic matched by the registered webp decoder: re-read the
		// config through the webp package so the dimensions are trustworthy.
		wcfg, werr := webp.DecodeConfig(bytes.NewReader(raw))
		if werr != nil {
			return "", image.Config{}, ErrInvalid
		}
		return "webp", wcfg, nil
	default:
		return "", image.Config{}, ErrInvalid
	}
}

// isWebP reports whether raw carries the RIFF....WEBP container magic.
func isWebP(raw []byte) bool {
	return len(raw) >= 12 && string(raw[0:4]) == "RIFF" && string(raw[8:12]) == "WEBP"
}

// decodeImage decodes the full pixel payload. It is called only after
// sniffConfig accepted the format and dimensions.
func decodeImage(raw []byte, format string) (image.Image, error) {
	if format == "webp" {
		return webp.Decode(bytes.NewReader(raw))
	}
	img, _, err := image.Decode(bytes.NewReader(raw))
	return img, err
}

// encode256WithinBudget encodes canonical and returns the first encoding that
// fits MaxBytes together with the (possibly posterized) source frame and the
// quality used, so the smaller variants match the 256px look.
func encode256WithinBudget(canonical *image.NRGBA) (data []byte, source *image.NRGBA, quality int, err error) {
	for _, q := range qualityLadder {
		encoded, encErr := encodeWebP(canonical, q)
		if encErr != nil {
			return nil, nil, 0, encErr
		}
		if len(encoded) <= MaxBytes {
			return encoded, canonical, q, nil
		}
	}
	for _, bits := range posterizeLadder {
		reduced := posterize(canonical, bits)
		for _, q := range posterizeQualities {
			encoded, encErr := encodeWebP(reduced, q)
			if encErr != nil {
				return nil, nil, 0, encErr
			}
			if len(encoded) <= MaxBytes {
				return encoded, reduced, q, nil
			}
		}
	}
	return nil, nil, 0, ErrTooComplex
}

// scaledVariant resamples source to size x size and encodes it at quality.
// If the result somehow exceeds MaxBytes (unlikely: fewer pixels than the
// 256px frame), it walks down the remaining quality ladder.
func scaledVariant(source *image.NRGBA, size, quality int) ([]byte, error) {
	dst := image.NewNRGBA(image.Rect(0, 0, size, size))
	xdraw.CatmullRom.Scale(dst, dst.Bounds(), source, source.Bounds(), xdraw.Src, nil)
	for _, q := range qualityLadder {
		if q > quality {
			continue
		}
		encoded, err := encodeWebP(dst, q)
		if err != nil {
			return nil, err
		}
		if len(encoded) <= MaxBytes {
			return encoded, nil
		}
	}
	if encoded, err := encodeWebP(dst, 1); err == nil && len(encoded) <= MaxBytes {
		return encoded, nil
	}
	return nil, ErrTooComplex
}

// encodeWebP runs the pure-Go libwebp encoder (Method 4) at the given quality.
func encodeWebP(img image.Image, quality int) ([]byte, error) {
	var buf bytes.Buffer
	if err := webp.Encode(&buf, img, webp.Options{Quality: quality, Method: 4}); err != nil {
		return nil, fmt.Errorf("avatar: encode webp: %w", err)
	}
	return buf.Bytes(), nil
}

// posterize quantizes every NRGBA channel to bits bits (1..7), capping the
// entropy of adversarial noise frames so the lossy encoder can fit MaxBytes.
func posterize(src *image.NRGBA, bits uint) *image.NRGBA {
	levels := (1 << bits) - 1
	if levels < 1 {
		levels = 1
	}
	out := image.NewNRGBA(src.Rect)
	for i, v := range src.Pix {
		q := (int(v)*levels + 127) / 255
		out.Pix[i] = uint8((q*255 + levels/2) / levels)
	}
	return out
}
