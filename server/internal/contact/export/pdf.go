package export

import (
	"bytes"
	"fmt"
	"image/color"

	"github.com/tdewolff/canvas"
	"github.com/tdewolff/canvas/renderers/pdf"
)

// A4 page geometry (mm). Margins follow the web console's 4px rhythm scaled
// for print: 16mm side, 16mm top, 18mm bottom (footer band lives in the margin).
const (
	pdfPageW  = 210.0
	pdfPageH  = 297.0
	pdfMargin = 16.0
	pdfBottom = 18.0
)

// RenderPDF lays out the document as A4 pages of vector cards, then writes a
// real PDF with embedded Noto Sans SC so the Chinese text stays searchable.
// Cards never split across pages; when the remaining page space is too small
// the card moves to the next page.
func RenderPDF(d Document) ([]byte, error) {
	r, err := newRenderer(d.Theme)
	if err != nil {
		return nil, err
	}
	t := d.Theme
	contentW := pdfPageW - 2*pdfMargin

	// Page 0 carries the masthead panel and the first cards; later pages carry a
	// compact running header line and continued cards.
	type page struct {
		blocks []block // absolute-positioned ops builder inputs
		ops    []op
	}
	pages := []*page{{}}
	appendOps := func(pg *page, ops []op) { pg.ops = append(pg.ops, ops...) }

	// Masthead pane on page 1.
	const panePad = 6.0
	headerInnerW := contentW - 2*panePad
	mastBlocks := r.buildMasthead(d, headerInnerW, false)
	mastOps, mastH := emitBlocks(&flowDoc{blocks: mastBlocks}, 0, 0)
	mastPanelH := mastH + 2*panePad
	paneBg := block{ops: []op{
		{kind: opRoundRect, x: pdfMargin, y: pdfMargin, w: contentW, h: mastPanelH, r: 4.2, col: t.Card},
		{kind: opRoundRect, x: pdfMargin + 0.5, y: pdfMargin + 0.5, w: contentW - 1, h: mastPanelH - 1, r: 3.8, col: t.Card},
	}}
	appendOps(pages[0], paneBg.ops)
	translatedMast := make([]op, 0, len(mastOps))
	for _, o := range mastOps {
		o.x += pdfMargin + panePad
		o.y += pdfMargin + panePad
		o.ty += pdfMargin + panePad
		translatedMast = append(translatedMast, o)
	}
	appendOps(pages[0], translatedMast)

	cardM := a4CardMetrics()
	cardW := contentW
	cardM.width = cardW
	y := pdfMargin + mastPanelH + 5.0

	// Empty state.
	if len(d.Leads) == 0 {
		empty := block{height: 16, ops: []op{
			{kind: opRoundRect, x: pdfMargin, y: y, w: contentW, h: 16, r: 3.2, col: t.Card},
			{kind: opText, x: pdfMargin + 4, ty: y + 5.4, text: r.text("当前筛选没有命中线索。", cardW-8, 10, false, t.Secondary, canvas.Left)},
		}}
		appendOps(pages[0], empty.ops)
		y += 16
	}

	cardGap := 4.2
	for _, lead := range d.Leads {
		blocks := r.buildLeadBlocks(lead, cardM)
		flow := &flowDoc{blocks: blocks}
		contentH := flow.totalHeight()
		cardH := contentH + 2*cardM.padding + 4.4 // footer padding already inside content
		// Keep a card whole when it fits a page; very tall single cards still get
		// placed on a fresh page (clipped at page bottom only when taller than a
		// full page, which the 2000-rune openA cap keeps rare).
		pageBottom := pdfPageH - pdfBottom
		if y+cardH > pageBottom && y > pdfMargin+10 { // page 0 has content only after masthead
			pages = append(pages, &page{})
			current := pages[len(pages)-1]
			// Running header zone (compact).
			run := r.text(fmt.Sprintf("FDE2E Hive · 联系线索汇总 · 续第 %d 页", len(pages)), contentW, 8, false, t.Secondary, canvas.Left)
			appendOps(current, []op{{kind: opText, x: pdfMargin, ty: pdfMargin - 2, text: run}})
			y = pdfMargin + 6
		}
		current := pages[len(pages)-1]
		// Card glass panel.
		appendOps(current, []op{
			{kind: opRoundRect, x: pdfMargin, y: y, w: cardW, h: cardH, r: 4.0, col: t.Card},
			// top rim hairline (reads as the lit edge in print)
			{kind: opRoundRect, x: pdfMargin + 0.6, y: y + 0.6, w: cardW - 1.2, h: cardH - 1.2, r: 3.4, col: t.Card},
		})
		// Lowest ops first: panel, then content.
		innerX := pdfMargin + cardM.padding
		innerY := y + cardM.padding
		ops, _ := emitBlocks(flow, innerX, innerY)
		appendOps(current, ops)
		// Rim / edge hairlines drawn as thin rectangles on top (top highlight +
		// outer edge) keep the solid-glass pane readable in vector output.
		appendOps(current, []op{
			{kind: opRect, x: pdfMargin + 1.2, y: y + 0.55, w: cardW - 2.4, h: 0.35, col: t.Rim},
			{kind: opRect, x: pdfMargin, y: y + cardH - 0.5, w: cardW, h: 0.5, col: t.Shade},
		})
		y += cardH + cardGap
	}

	// Footer per page: page number + generated timestamp. The right text starts
	// at the right box's left edge and right-aligns inside its full width, so a
	// narrow TextBox.Width cannot push the page number off the page.
	totalPages := len(pages)
	footerLeftW := contentW * 0.7
	footerRightW := contentW * 0.3
	for i, pg := range pages {
		footerLeft := r.text("FDE2E Hive · 联系线索导出 · "+GeneratedAt(d.Now), footerLeftW, 7.8, false, t.Secondary, canvas.Left)
		footerRight := r.text(fmt.Sprintf("第 %d / %d 页", i+1, totalPages), footerRightW, 7.8, false, t.Secondary, canvas.Right)
		appendOps(pg, []op{
			{kind: opLine, x: pdfMargin, y: pdfPageH - 12.5, w: contentW, col: t.Edge, sw: 0.2},
			{kind: opText, x: pdfMargin, ty: pdfPageH - 10.8, text: footerLeft},
			{kind: opText, x: pdfPageW - pdfMargin - footerRightW, ty: pdfPageH - 10.8, text: footerRight},
		})
	}

	var buf bytes.Buffer
	opts := pdf.DefaultOptions
	opts.Title = "联系线索汇总"
	opts.Subject = d.Filter.Describe()
	opts.Creator = "FDE2E Hive"
	opts.Author = "FDE2E Hive"
	opts.Language = "zh-CN"
	writer := pdf.New(&buf, pdfPageW, pdfPageH, &opts)
	defer func() { _ = writer.Close() }()

	for i, pg := range pages {
		if i > 0 {
			writer.NewPage(pdfPageW, pdfPageH)
		}
		pageCanvas := canvas.New(pdfPageW, pdfPageH)
		ctx := canvas.NewContext(pageCanvas)
		ctx.SetCoordSystem(canvas.CartesianIV)
		ctx.SetFillColor(t.canvasColor(t.Bg))
		ctx.DrawPath(0, 0, canvas.Rectangle(pdfPageW, pdfPageH))
		replay(ctx, pg.ops, t, 0, 0)
		pageCanvas.RenderTo(writer)
	}
	if err := writer.Close(); err != nil {
		return nil, fmt.Errorf("export pdf: close: %w", err)
	}
	return buf.Bytes(), nil
}

var _ = color.RGBA{}
