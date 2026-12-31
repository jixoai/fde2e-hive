package avatar

import (
	"bytes"
	"encoding/binary"
	"errors"
	"hash/crc32"
	"image"
	"image/color"
	"image/color/palette"
	"image/gif"
	"image/jpeg"
	"image/png"
	"math/rand"
	"testing"

	"github.com/gen2brain/webp"
)

// solidImage returns a w x h image with a horizontal gradient so scaling and
// cropping produce non-trivial output.
func solidImage(w, h int) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetNRGBA(x, y, color.NRGBA{
				R: uint8((x * 255) / max(1, w-1)),
				G: uint8((y * 255) / max(1, h-1)),
				B: 96,
				A: 255,
			})
		}
	}
	return img
}

// noiseImage returns a fully opaque random RGB image (worst case for lossy
// compression).
func noiseImage(w, h int, seed int64) *image.NRGBA {
	img := image.NewNRGBA(image.Rect(0, 0, w, h))
	r := rand.New(rand.NewSource(seed))
	for i := 0; i < len(img.Pix); i += 4 {
		img.Pix[i] = uint8(r.Intn(256))
		img.Pix[i+1] = uint8(r.Intn(256))
		img.Pix[i+2] = uint8(r.Intn(256))
		img.Pix[i+3] = 255
	}
	return img
}

func pngBytes(t *testing.T, img image.Image) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatalf("encode png: %v", err)
	}
	return buf.Bytes()
}

func jpegBytes(t *testing.T, img image.Image, quality int) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: quality}); err != nil {
		t.Fatalf("encode jpeg: %v", err)
	}
	return buf.Bytes()
}

func gifBytes(t *testing.T, img image.Image) []byte {
	t.Helper()
	// gif supports at most 256 colors; remap through the standard palette.
	bound := img.Bounds()
	converted := image.NewPaletted(bound, palette.Plan9)
	for y := bound.Min.Y; y < bound.Max.Y; y++ {
		for x := bound.Min.X; x < bound.Max.X; x++ {
			converted.Set(x, y, img.At(x, y))
		}
	}
	var buf bytes.Buffer
	if err := gif.Encode(&buf, converted, nil); err != nil {
		t.Fatalf("encode gif: %v", err)
	}
	return buf.Bytes()
}

func webpBytes(t *testing.T, img image.Image, quality int) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := webp.Encode(&buf, img, webp.Options{Quality: quality, Method: 4}); err != nil {
		t.Fatalf("encode webp: %v", err)
	}
	return buf.Bytes()
}

// decodeWebPDims returns the decoded size of a WebP payload.
func decodeWebPDims(t *testing.T, data []byte) (int, int) {
	t.Helper()
	cfg, err := webp.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		t.Fatalf("webp decode config: %v", err)
	}
	return cfg.Width, cfg.Height
}

func TestProcessPNGProducesThreeWebPVariants(t *testing.T) {
	input := pngBytes(t, solidImage(200, 200))
	res, err := Process(input)
	if err != nil {
		t.Fatalf("Process: %v", err)
	}
	if res.SourceFormat != "png" {
		t.Errorf("SourceFormat = %q, want png", res.SourceFormat)
	}
	if res.Width != 200 || res.Height != 200 {
		t.Errorf("source dims = %dx%d, want 200x200", res.Width, res.Height)
	}
	if len(res.Image256) > MaxBytes {
		t.Errorf("Image256 = %d bytes, want <= %d", len(res.Image256), MaxBytes)
	}
	for name, tc := range map[string]struct {
		data []byte
		dim  int
	}{
		"64":  {res.Image64, Size64},
		"128": {res.Image128, Size128},
		"256": {res.Image256, Size256},
	} {
		if !isWebP(tc.data) {
			t.Errorf("%s variant is not WebP (len %d)", name, len(tc.data))
		}
		w, h := decodeWebPDims(t, tc.data)
		if w != tc.dim || h != tc.dim {
			t.Errorf("%s variant = %dx%d, want %dx%d", name, w, h, tc.dim, tc.dim)
		}
	}
}

func TestProcessAcceptsJPEGGIFWebP(t *testing.T) {
	inputImage := solidImage(120, 90)
	cases := []struct {
		name   string
		raw    []byte
		format string
	}{
		{"jpeg", jpegBytes(t, inputImage, 80), "jpeg"},
		{"gif", gifBytes(t, inputImage), "gif"},
		{"webp", webpBytes(t, inputImage, 80), "webp"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			res, err := Process(tc.raw)
			if err != nil {
				t.Fatalf("Process(%s): %v", tc.name, err)
			}
			if res.SourceFormat != tc.format {
				t.Errorf("SourceFormat = %q, want %q", res.SourceFormat, tc.format)
			}
			if res.Width != 120 || res.Height != 90 {
				t.Errorf("dims = %dx%d, want 120x90", res.Width, res.Height)
			}
			for _, data := range [][]byte{res.Image64, res.Image128, res.Image256} {
				if !isWebP(data) {
					t.Errorf("%s input did not produce WebP output", tc.name)
				}
			}
		})
	}
}

func TestProcessCenterCropsNonSquare(t *testing.T) {
	// 256x128 wide WebP: the center 128x128 square is taken and scaled to 256.
	img := image.NewNRGBA(image.Rect(0, 0, 256, 128))
	for y := 0; y < 128; y++ {
		for x := 0; x < 256; x++ {
			var c color.NRGBA
			switch {
			case x < 64 || x >= 192:
				c = color.NRGBA{R: 255, A: 255} // red edges must be cropped away
			default:
				c = color.NRGBA{B: 255, A: 255} // blue center survives
			}
			img.SetNRGBA(x, y, c)
		}
	}
	res, err := Process(webpBytes(t, img, 90))
	if err != nil {
		t.Fatalf("Process: %v", err)
	}
	if res.Width != 256 || res.Height != 128 {
		t.Errorf("source dims = %dx%d, want 256x128", res.Width, res.Height)
	}
	w, h := decodeWebPDims(t, res.Image256)
	if w != Size256 || h != Size256 {
		t.Fatalf("256 variant = %dx%d, want 256x256", w, h)
	}
	decoded, err := webp.Decode(bytes.NewReader(res.Image256))
	if err != nil {
		t.Fatalf("decode 256 variant: %v", err)
	}
	// Check the corners and center: the cropped-away red edges must not appear.
	for _, pt := range []image.Point{{X: 2, Y: 2}, {X: 253, Y: 2}, {X: 128, Y: 128}, {X: 2, Y: 253}} {
		r, _, b, _ := decoded.At(pt.X, pt.Y).RGBA()
		if r>>8 > 180 && b>>8 < 80 {
			t.Errorf("pixel %v is red (%d,%d,%d), crop leaked edge", pt, r>>8, b>>8, b>>8)
		}
	}
	r, _, b, _ := decoded.At(128, 128).RGBA()
	if b < r {
		t.Errorf("center pixel should be blue-dominant, got r=%d b=%d", r>>8, b>>8)
	}
}

func TestProcessRejectsOversizedDimensionsWithoutDecoding(t *testing.T) {
	// A 24-bit RGB PNG header claiming 300x300 is 33 bytes total: if Process
	// tried to decode pixels it would fail differently; it must report
	// ErrDimensions from the header alone. Also a 10000x10000 header (would be
	// a decompression bomb if decoded).
	for _, dim := range [][2]int{{300, 300}, {300, 10}, {10, 300}, {10000, 10000}} {
		raw := pngHeaderOnly(dim[0], dim[1])
		if _, err := Process(raw); !errors.Is(err, ErrDimensions) {
			t.Errorf("Process(%dx%d header) err = %v, want ErrDimensions", dim[0], dim[1], err)
		}
	}
	// The real 300x300 PNG is also rejected (body < 50 KiB).
	big := pngBytes(t, solidImage(300, 300))
	if len(big) > MaxBytes {
		t.Fatalf("fixture too large: %d", len(big))
	}
	if _, err := Process(big); !errors.Is(err, ErrDimensions) {
		t.Errorf("Process(300x300 png) err = %v, want ErrDimensions", err)
	}
}

// pngHeaderOnly builds a minimal PNG signature + IHDR chunk (no pixel data).
func pngHeaderOnly(w, h int) []byte {
	ihdr := make([]byte, 13)
	binary.BigEndian.PutUint32(ihdr[0:4], uint32(w))
	binary.BigEndian.PutUint32(ihdr[4:8], uint32(h))
	ihdr[8] = 8
	ihdr[9] = 2 // RGB
	var chunk bytes.Buffer
	_ = binary.Write(&chunk, binary.BigEndian, uint32(len(ihdr)))
	chunk.WriteString("IHDR")
	chunk.Write(ihdr)
	_ = binary.Write(&chunk, binary.BigEndian, crc32.ChecksumIEEE(append([]byte("IHDR"), ihdr...)))
	var out bytes.Buffer
	out.WriteString("\x89PNG\r\n\x1a\n")
	out.Write(chunk.Bytes())
	return out.Bytes()
}

func TestProcessRejectsInvalidInputs(t *testing.T) {
	cases := map[string][]byte{
		"empty":   nil,
		"zero":    {},
		"text":    []byte("hello"),
		"json":    []byte(`{"hello":"world"}`),
		"bad png": []byte("\x89PNG\r\n\x1a\nnot-a-real-png"),
		"bad wb":  append([]byte("RIFF\x00\x00\x00\x00WEBP"), 0x00, 0x01, 0x02, 0x03),
		"short":   []byte{0xff, 0xd8, 0xff},
	}
	for name, raw := range cases {
		if _, err := Process(raw); !errors.Is(err, ErrInvalid) {
			t.Errorf("Process(%s) err = %v, want ErrInvalid", name, err)
		}
	}
}

func TestProcessBoundarySizes(t *testing.T) {
	// 1x1 is the smallest valid image; it upscales to all three variants.
	res, err := Process(pngBytes(t, solidImage(1, 1)))
	if err != nil {
		t.Fatalf("Process(1x1): %v", err)
	}
	if res.Width != 1 || res.Height != 1 {
		t.Errorf("dims = %dx%d, want 1x1", res.Width, res.Height)
	}
	for _, tc := range []struct {
		data []byte
		dim  int
	}{{res.Image64, Size64}, {res.Image128, Size128}, {res.Image256, Size256}} {
		w, h := decodeWebPDims(t, tc.data)
		if w != tc.dim || h != tc.dim {
			t.Errorf("variant = %dx%d, want %d", w, h, tc.dim)
		}
	}

	// 256x256 is the largest accepted edge and must not be rejected or scaled.
	res, err = Process(pngBytes(t, solidImage(256, 256)))
	if err != nil {
		t.Fatalf("Process(256x256): %v", err)
	}
	if res.Width != 256 || res.Height != 256 {
		t.Errorf("dims = %dx%d, want 256x256", res.Width, res.Height)
	}
	if len(res.Image256) > MaxBytes {
		t.Errorf("Image256 = %d bytes, want <= %d", len(res.Image256), MaxBytes)
	}
}

func TestProcessNoiseStaysWithinBudget(t *testing.T) {
	// Fully opaque noise is the worst realistic case. A 112x112 noise PNG is
	// 50370 bytes (under the 51200 body limit) yet WebP at high quality blows
	// past 50 KiB; the quality/posterize ladder must still produce <= 51200.
	raw := pngBytes(t, noiseImage(112, 112, 42))
	if len(raw) > MaxBytes {
		t.Fatalf("noise fixture = %d bytes, want <= %d", len(raw), MaxBytes)
	}
	res, err := Process(raw)
	if err != nil {
		t.Fatalf("Process(noise): %v", err)
	}
	if len(res.Image256) > MaxBytes {
		t.Errorf("Image256 = %d bytes, want <= %d", len(res.Image256), MaxBytes)
	}
	if len(res.Image128) > MaxBytes || len(res.Image64) > MaxBytes {
		t.Errorf("derived variants exceed budget: 128=%d 64=%d", len(res.Image128), len(res.Image64))
	}
	w, h := decodeWebPDims(t, res.Image256)
	if w != Size256 || h != Size256 {
		t.Errorf("Image256 = %dx%d, want 256x256", w, h)
	}
}

func TestProcessFullyTransparentNoiseStaysWithinBudget(t *testing.T) {
	// Random alpha + random RGB: many semi-transparent pixels defeat WebP even
	// at quality 1; posterization still has to fit.
	img := image.NewNRGBA(image.Rect(0, 0, 96, 96))
	r := rand.New(rand.NewSource(7))
	for i := range img.Pix {
		img.Pix[i] = uint8(r.Intn(256))
	}
	raw := pngBytes(t, img)
	if len(raw) > MaxBytes {
		t.Skipf("fixture exceeds body limit: %d", len(raw))
	}
	res, err := Process(raw)
	if err != nil {
		t.Fatalf("Process(semi-alpha noise): %v", err)
	}
	if len(res.Image256) > MaxBytes {
		t.Errorf("Image256 = %d bytes, want <= %d", len(res.Image256), MaxBytes)
	}
}

func TestProcessDeterministicForSameInput(t *testing.T) {
	raw := pngBytes(t, solidImage(180, 140))
	a, err := Process(raw)
	if err != nil {
		t.Fatalf("Process: %v", err)
	}
	b, err := Process(raw)
	if err != nil {
		t.Fatalf("Process second: %v", err)
	}
	if !bytes.Equal(a.Image256, b.Image256) {
		t.Error("Image256 differs between identical inputs")
	}
}

func TestProcessGIFAnimationUsesFirstFrame(t *testing.T) {
	// Two-frame GIF with different colors: the first frame must win.
	frame1 := image.NewPaletted(image.Rect(0, 0, 40, 40), color.Palette{color.NRGBA{R: 255, A: 255}, color.NRGBA{B: 255, A: 255}})
	frame2 := image.NewPaletted(image.Rect(0, 0, 40, 40), color.Palette{color.NRGBA{R: 255, A: 255}, color.NRGBA{B: 255, A: 255}})
	for i := range frame2.Pix {
		frame2.Pix[i] = 1 // blue
	}
	var buf bytes.Buffer
	if err := gif.EncodeAll(&buf, &gif.GIF{Image: []*image.Paletted{frame1, frame2}, Delay: []int{10, 10}}); err != nil {
		t.Fatalf("encode animated gif: %v", err)
	}
	res, err := Process(buf.Bytes())
	if err != nil {
		t.Fatalf("Process(animated gif): %v", err)
	}
	if res.SourceFormat != "gif" {
		t.Errorf("SourceFormat = %q, want gif", res.SourceFormat)
	}
	decoded, err := webp.Decode(bytes.NewReader(res.Image256))
	if err != nil {
		t.Fatalf("decode variant: %v", err)
	}
	r, _, b, _ := decoded.At(128, 128).RGBA()
	if r < b {
		t.Errorf("first frame is red but output center is blue-dominant (r=%d b=%d)", r>>8, b>>8)
	}
}
