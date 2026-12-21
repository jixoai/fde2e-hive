package export

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"fmt"
	"hash/crc32"
	"image"
	"math"

	"github.com/tdewolff/canvas"
	"github.com/tdewolff/canvas/renderers/rasterizer"
)

// Pad standard geometry: an iPad portrait canvas is 768pt wide; the raster is
// rendered at 2x (1536px wide), two card columns with a 16pt gutter.
const (
	padWidthPt   = 768.0
	padPaddingPt = 32.0
	padGutterPt  = 16.0
	padScale     = 2.0
	padBandPx    = 384 // streaming band height in pixels

	// MaxPNGHeightPx keeps the raster within common decoder limits (32k) while
	// still allowing a full export of the documented lead cap.
	MaxPNGHeightPx = 32000
)

// RenderPNG renders the document as a Pad-standard long image: 1536px wide,
// two columns, solid-glass cards. Rasterization is banded: the image is never
// held in memory as a whole, and PNG rows are streamed into a zlib writer.
func RenderPNG(d Document) ([]byte, error) {
	r, err := newRenderer(d.Theme)
	if err != nil {
		return nil, err
	}
	t := d.Theme

	pageW := pt(padWidthPt)
	pad := pt(padPaddingPt)
	gutter := pt(padGutterPt)
	contentW := pageW - 2*pad
	cardW := (contentW - gutter) / 2
	cardM := padCardMetrics()
	cardM.width = cardW

	// --- Layout: masthead on top, then masonry columns of whole cards. ---
	ops := make([]op, 0, len(d.Leads)*48)
	mastBlocks := r.buildMasthead(d, contentW, false)
	mastOps, mastH := emitBlocks(&flowDoc{blocks: mastBlocks}, pad, pad)
	// Glass pane behind the masthead.
	panePad := pt(20)
	ops = append(ops,
		op{kind: opRoundRect, x: pad, y: pad, w: contentW, h: mastH + 2*panePad, r: 6.0, col: t.Card},
		op{kind: opRect, x: pad + 2, y: pad + 0.35, w: contentW - 4, h: 0.5, col: t.Rim},
	)
	// Shift masthead content inside the pane.
	for _, o := range mastOps {
		o.x += panePad - pad
		o.y += panePad
		o.ty += panePad
		ops = append(ops, o)
	}
	colsY := [2]float64{pad + mastH + 2*panePad + 6.4, pad + mastH + 2*panePad + 6.4}

	if len(d.Leads) == 0 {
		h := 22.0
		ops = append(ops,
			op{kind: opRoundRect, x: pad, y: colsY[0], w: contentW, h: h, r: 4.4, col: t.Card},
			op{kind: opText, x: pad + 6, ty: colsY[0] + 7.4, text: r.text("当前筛选没有命中线索。", contentW-12, 11, false, t.Secondary, canvas.Left)},
		)
		colsY[0] += h
	}

	cardGap := 4.6
	for _, lead := range d.Leads {
		col := 0
		if colsY[1] < colsY[0] {
			col = 1
		}
		blocks := r.buildLeadBlocks(lead, cardM)
		flow := &flowDoc{blocks: blocks}
		contentH := flow.totalHeight()
		cardH := contentH + 2*cardM.padding
		x := pad + float64(col)*(cardW+gutter)
		y := colsY[col]
		// Glass pane + rim highlight + bottom shade line.
		ops = append(ops,
			op{kind: opRoundRect, x: x, y: y, w: cardW, h: cardH, r: 6.0, col: t.Card},
			op{kind: opRect, x: x + 2, y: y + 0.35, w: cardW - 4, h: 0.5, col: t.Rim},
			op{kind: opRect, x: x + 1, y: y + cardH - 0.6, w: cardW - 2, h: 0.6, col: t.Shade},
		)
		cardOps, _ := emitBlocks(flow, x+cardM.padding, y+cardM.padding)
		ops = append(ops, cardOps...)
		colsY[col] = y + cardH + cardGap
	}

	// Footer line.
	footerY := math.Max(colsY[0], colsY[1]) + 2.0
	footerH := 16.0
	docH := footerY + footerH
	footLeft := r.text("FDE2E Hive · 联系线索导出 · "+GeneratedAt(d.Now), contentW*0.7, 9, false, t.Subtle, canvas.Left)
	footRight := r.text(fmt.Sprintf("共 %d 条 · %s", d.Summary.Total, d.Filter.Describe()), contentW*0.3, 9, false, t.Subtle, canvas.Right)
	ops = append(ops,
		op{kind: opLine, x: pad, y: footerY, w: contentW, col: t.Edge, sw: 0.25},
		op{kind: opText, x: pad, ty: footerY + 2.4, text: footLeft},
		op{kind: opText, x: pageW - pad - footRight.Width, ty: footerY + 2.4, text: footRight},
	)

	// --- Raster geometry. ---
	pxPerMm := padScale * 72.0 / 25.4 // 2x of 72dpi points
	imgW := int(math.Round(pageW * pxPerMm))
	imgH := int(math.Round(docH * pxPerMm))
	if imgH > MaxPNGHeightPx {
		return nil, fmt.Errorf("%w: height %dpx exceeds %dpx", ErrTooManyForPNG, imgH, MaxPNGHeightPx)
	}
	if imgW > MaxPNGHeightPx*2 {
		return nil, fmt.Errorf("%w: width %dpx too large", ErrTooManyForPNG, imgW)
	}
	resolution := canvas.DPMM(pxPerMm)

	var out bytes.Buffer
	writePNGHeader(&out, imgW, imgH)
	chunks := newIDATWriter(&out)
	zw := zlib.NewWriter(chunks)
	bgOp := op{kind: opRect, x: 0, y: 0, w: pageW, h: docH, col: t.Bg}

	bandPX := padBandPx
	rowBuf := make([]byte, 1+imgW*3)
	pixels := image.NewRGBA(image.Rect(0, 0, imgW, minInt(bandPX, imgH)))
	for topPx := 0; topPx < imgH; topPx += bandPX {
		bandPx := minInt(bandPX, imgH-topPx)
		bandH := float64(bandPx) / pxPerMm
		y0 := float64(topPx) / pxPerMm
		// Reuse the pixel buffer; zero it not required because background is
		// painted first for every band.
		ras := rasterizer.FromImage(pixels, resolution, canvas.DefaultColorSpace)
		ctx := canvas.NewContext(ras)
		ctx.SetCoordSystem(canvas.CartesianIV)
		ctx.SetView(canvas.Identity.Translate(0, -y0))
		// Background covers the whole document rect so the band is opaque.
		ctx.SetFillColor(t.canvasColor(bgOp.col))
		ctx.SetStrokeColor(canvas.Transparent)
		ctx.DrawPath(0, 0, canvas.Rectangle(pageW, docH))
		// Replay only visible ops, clipped to the band.
		for i := range ops {
			o := &ops[i]
			if o.bottom() < y0 || topOf(o) > y0+bandH {
				continue
			}
			drawOp(ctx, o, t)
		}
		if bandPx < bandPX {
			// last band: bounds height is bandPx; rasterizer.Size uses pixels.
		}
		ras.Close()
		// Emit RGB scanlines (filter 0) for the band.
		for row := 0; row < bandPx; row++ {
			off := row * imgW * 4
			rowBuf[0] = 0
			for x := 0; x < imgW; x++ {
				p := pixels.Pix[off+x*4 : off+x*4+3]
				rowBuf[1+x*3] = p[0]
				rowBuf[2+x*3] = p[1]
				rowBuf[3+x*3] = p[2]
			}
			if _, err := zw.Write(rowBuf); err != nil {
				return nil, fmt.Errorf("export png: write band: %w", err)
			}
		}
	}
	if err := zw.Close(); err != nil {
		return nil, fmt.Errorf("export png: close zlib: %w", err)
	}
	if err := chunks.Flush(); err != nil {
		return nil, err
	}
	writePNGChunk(&out, "IEND", nil)
	return out.Bytes(), nil
}

func drawOp(ctx *canvas.Context, o *op, t Theme) {
	switch o.kind {
	case opRect:
		ctx.SetFillColor(t.canvasColor(o.col))
		ctx.SetStrokeColor(canvas.Transparent)
		ctx.DrawPath(o.x, o.y, canvas.Rectangle(o.w, o.h))
	case opRoundRect:
		ctx.SetFillColor(t.canvasColor(o.col))
		ctx.SetStrokeColor(canvas.Transparent)
		ctx.DrawPath(o.x, o.y, canvas.RoundedRectangle(o.w, o.h, o.r))
	case opCircle:
		ctx.SetFillColor(t.canvasColor(o.col))
		ctx.SetStrokeColor(canvas.Transparent)
		ctx.DrawPath(o.x, o.y, canvas.Circle(o.r))
	case opLine:
		ctx.SetStrokeColor(t.canvasColor(o.col))
		ctx.SetStrokeWidth(o.sw)
		ctx.DrawPath(o.x, o.y, canvas.Line(o.w, 0))
	case opText:
		if o.text != nil {
			ctx.DrawText(o.x, o.ty, o.text)
		}
	}
}

// topOf returns the top edge of an op for band culling.
func topOf(o *op) float64 {
	switch o.kind {
	case opText:
		return o.ty
	default:
		return o.y
	}
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

// --- Minimal streaming PNG writer (8-bit RGB, filter 0) ---

var pngSignature = []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}

func writePNGHeader(w *bytes.Buffer, width, height int) {
	w.Write(pngSignature)
	ihdr := make([]byte, 13)
	binary.BigEndian.PutUint32(ihdr[0:4], uint32(width))
	binary.BigEndian.PutUint32(ihdr[4:8], uint32(height))
	ihdr[8] = 8 // bit depth
	ihdr[9] = 2 // color type: truecolor RGB
	ihdr[10] = 0
	ihdr[11] = 0
	ihdr[12] = 0
	writePNGChunk(w, "IHDR", ihdr)
}

func writePNGChunk(w *bytes.Buffer, kind string, data []byte) {
	var length [4]byte
	binary.BigEndian.PutUint32(length[:], uint32(len(data)))
	w.Write(length[:])
	w.WriteString(kind)
	w.Write(data)
	crc := crc32.NewIEEE()
	crc.Write([]byte(kind))
	crc.Write(data)
	var sum [4]byte
	binary.BigEndian.PutUint32(sum[:], crc.Sum32())
	w.Write(sum[:])
}

// idatWriter accumulates compressed bytes and emits them as IDAT chunks of at
// most 64 KiB so the PNG stream stays chunked without buffering the whole image.
type idatWriter struct {
	out      *bytes.Buffer
	buf      bytes.Buffer
	perChunk int
}

func newIDATWriter(out *bytes.Buffer) *idatWriter {
	return &idatWriter{out: out, perChunk: 64 << 10}
}

func (w *idatWriter) Write(p []byte) (int, error) {
	n := len(p)
	_, _ = w.buf.Write(p)
	for w.buf.Len() >= w.perChunk {
		chunk := w.buf.Next(w.perChunk)
		writePNGChunk(w.out, "IDAT", chunk)
	}
	return n, nil
}

func (w *idatWriter) Flush() error {
	for w.buf.Len() > 0 {
		n := w.buf.Len()
		if n > w.perChunk {
			n = w.perChunk
		}
		chunk := w.buf.Next(n)
		writePNGChunk(w.out, "IDAT", chunk)
	}
	return nil
}
