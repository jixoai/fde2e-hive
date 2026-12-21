package export

import (
	"fmt"
	"image/color"
	"math"
	"strings"

	"github.com/tdewolff/canvas"
	"github.com/tdewolff/font"
)

// Unit helpers: canvas PDF/PNG geometry is in millimetres; typography is in
// points (1pt = 25.4/72 mm). The design grid mirrors the web console's 4px
// space ladder (4/8/12/16px) scaled to a print-friendly rhythm.
func pt(v float64) float64 { return v * 25.4 / 72.0 }

// rgbaOf lifts the format-neutral RGB into image/color.RGBA.
func rgbaOf(c RGB) color.RGBA { return color.RGBA{R: c.R, G: c.G, B: c.B, A: 0xff} }

// renderer wraps the embedded font family and theme for one document layout.
type renderer struct {
	family *canvas.FontFamily
	theme  Theme
}

func newRenderer(theme Theme) (*renderer, error) {
	family, err := loadFontFamily()
	if err != nil {
		return nil, err
	}
	return &renderer{family: family, theme: theme}, nil
}

// text builds a measured text box (top-aligned). width>0 wraps at that width;
// width==0 means single-line natural width. Hinting is disabled so PNG band
// rasterization and PDF vector output share identical glyph geometry.
func (r *renderer) text(s string, width float64, size float64, bold bool, col color.RGBA, halign canvas.TextAlign) *canvas.Text {
	style := canvas.FontRegular
	if bold {
		style = canvas.FontBold
	}
	face := r.family.Face(size, r.theme.canvasColor(col), style, font.NoHinting)
	return canvas.NewTextBox(face, s, width, 0, halign, canvas.Top, &canvas.TextOptions{
		LineStretch: 0.12,
	})
}

// fitText truncates a single-line chip label to maxW with an ellipsis. Chips
// are measured and drawn on one line, so an over-long CJK topic must not leak
// past the card edge.
func (r *renderer) fitText(s string, size float64, bold bool, maxW float64) string {
	if maxW <= 0 {
		return ""
	}
	if r.text(s, 0, size, bold, r.theme.Ink, canvas.Left).Width <= maxW {
		return s
	}
	runes := []rune(s)
	for len(runes) > 1 {
		runes = runes[:len(runes)-1]
		candidate := string(runes) + "…"
		if r.text(candidate, 0, size, bold, r.theme.Ink, canvas.Left).Width <= maxW {
			return candidate
		}
	}
	return "…"
}

// measure returns the rendered height of a wrapped text box.
func (r *renderer) measure(s string, width float64, size float64, bold bool) float64 {
	if strings.TrimSpace(s) == "" {
		return 0
	}
	return r.text(s, width, size, bold, r.theme.Ink, canvas.Left).Height
}

// block is one atomic vertical slice of a card or the document header.
type block struct {
	height float64
	ops    []op
}

// flowDoc is a sequence of blocks that can span pages.
type flowDoc struct {
	blocks []block
}

func (f *flowDoc) totalHeight() float64 {
	total := 0.0
	for _, b := range f.blocks {
		total += b.height
	}
	return total
}

// appendBlock adds a block; a zero-height block is ignored.
func (f *flowDoc) appendBlock(b block) {
	if b.height > 0 {
		f.blocks = append(f.blocks, b)
	}
}

// emitOps places the flow blocks at (x, startY) returning absolute ops and the
// final Y. Each block's own ops are authored in a local coordinate space with
// x=0 at the block's left edge and y=0 at its top.
func emitBlocks(f *flowDoc, x, startY float64) ([]op, float64) {
	var out []op
	y := startY
	for _, blk := range f.blocks {
		for _, o := range blk.ops {
			o.x += x
			translateOpY(&o, y)
			out = append(out, o)
		}
		y += blk.height
	}
	return out, y
}

func translateOpY(o *op, dy float64) {
	o.y += dy
	o.ty += dy
}

// handBlock builds a horizontal spacer.
func spacer(h float64) block { return block{height: h} }

// --- Card construction (shared block-set for PDF single column and PNG grid) ---

// cardWidth-dependent layout constants (mm).
type cardMetrics struct {
	width    float64
	padding  float64
	gap      float64 // vertical gap between blocks
	radius   float64
	fontSize float64 // body pt
	smallPt  float64
	titlePt  float64
}

func a4CardMetrics() cardMetrics {
	return cardMetrics{width: 182, padding: 4.2, gap: 2.6, radius: 3.2, fontSize: 9.2, smallPt: 8.2, titlePt: 13}
}

func padCardMetrics() cardMetrics {
	return cardMetrics{width: pt(344), padding: 4.4, gap: 2.6, radius: 3.4, fontSize: 10, smallPt: 8.8, titlePt: 13.5}
}

// buildLeadBlock creates the card flow (without the panel background); the
// caller draws the glass panel behind the blocks. y is relative to the card
// content top (after padding).
func (r *renderer) buildLeadBlocks(lead Lead, m cardMetrics) []block {
	t := r.theme
	inner := m.width - 2*m.padding
	blocks := make([]block, 0, 10)

	pal := t.TonePalette(StatusTone(lead.Status))
	fg, bg := pal.Fg, pal.Bg
	fgCol, bgCol := rgbaOf(fg), rgbaOf(bg)
	kindLabel := KindLabel(lead.Kind)
	kindCol, kindBgCol := t.BrandStrong, t.BrandSoft
	if lead.Kind != KindPersonal {
		kindCol, kindBgCol = t.Info, t.InfoSoft
	}

	// Row 1: badges (kind left, status right).
	const badgeH = 4.6
	const badgePt = 8.0
	row1 := block{height: badgeH}
	badgeWidth := func(label string, ptSize float64, bold bool) float64 {
		tb := r.text(label, 0, ptSize, bold, t.Ink, canvas.Left)
		return tb.Width + 5.2 // horizontal padding
	}
	// draw kind badge
	kw := badgeWidth(kindLabel, badgePt, true)
	row1.ops = append(row1.ops,
		op{kind: opRoundRect, x: 0, y: 0, w: kw, h: badgeH, r: badgeH / 2, col: kindBgCol},
		op{kind: opText, x: (kw - r.text(kindLabel, 0, badgePt, true, kindCol, canvas.Left).Width) / 2, ty: 0.45, text: r.text(kindLabel, 0, badgePt, true, kindCol, canvas.Left)},
	)
	offsetX := kw
	if lead.Source == "email" {
		label := "邮件来信"
		w2 := badgeWidth(label, badgePt, false)
		row1.ops = append(row1.ops,
			op{kind: opRoundRect, x: offsetX + 1.6, y: 0, w: w2, h: badgeH, r: badgeH / 2, col: t.Muted},
			op{kind: opText, x: offsetX + 1.6 + (w2-r.text(label, 0, badgePt, false, t.Secondary, canvas.Left).Width)/2, ty: 0.55, text: r.text(label, 0, badgePt, false, t.Secondary, canvas.Left)},
		)
		offsetX += w2 + 1.6
	}
	statusLabel := StatusLabel(lead.Status)
	sw := badgeWidth(statusLabel, badgePt, true)
	// draw status badge
	row1.ops = append(row1.ops,
		op{kind: opRoundRect, x: inner - sw, y: 0, w: sw, h: badgeH, r: badgeH / 2, col: bgCol},
		op{kind: opText, x: inner - sw + (sw-r.text(statusLabel, 0, badgePt, true, fgCol, canvas.Left).Width)/2, ty: 0.45, text: r.text(statusLabel, 0, badgePt, true, fgCol, canvas.Left)},
	)
	blocks = append(blocks, row1)
	blocks = append(blocks, spacer(m.gap))

	// Row 2: title.
	title := r.text(lead.Name, inner, m.titlePt, true, t.Ink, canvas.Left)
	blocks = append(blocks, block{height: title.Height, ops: []op{{kind: opText, x: 0, ty: 0, text: title}}})
	blocks = append(blocks, spacer(1.0))

	// Row 3: meta line (contact · industry · time). Build as a single wrapped line
	// with the contact emphasized via a separate coloured segment: simplest is
	// wrap the whole meta as muted text, then draw the contact prefix bold only
	// when it fits on its own line; two-line layout stays clean.
	metaLine := orDash(lead.Contact)
	if lead.Industry != "" {
		metaLine += "  ·  " + lead.Industry
	}
	metaLine += "  ·  " + FormatTime(lead.CreatedAt)
	metaText := r.text(metaLine, inner, m.smallPt, false, t.Secondary, canvas.Left)
	blocks = append(blocks, block{height: metaText.Height, ops: []op{{kind: opText, x: 0, ty: 0, text: metaText}}})
	blocks = append(blocks, spacer(m.gap))

	// Message (留言 for personal / 诊断摘要 for company) in a popover well.
	if lead.Message != "" {
		label := "留言"
		if lead.Kind != KindPersonal {
			label = "诊断摘要"
		}
		// Combine label + message into a single floating panel block.
		const wellPad = 2.6
		msg := r.text(lead.Message, inner-2*wellPad, m.fontSize, false, t.Ink, canvas.Left)
		labelText := r.text(label, inner-2*wellPad, m.smallPt, true, t.Subtle, canvas.Left)
		wellH := wellPad + labelText.Height + 0.8 + msg.Height + wellPad
		well := block{height: wellH}
		well.ops = append(well.ops,
			op{kind: opRoundRect, x: 0, y: 0, w: inner, h: wellH, r: 2.2, col: t.Popover},
			op{kind: opRect, x: 2.4, y: 0.35, w: inner - 4.8, h: 0.35, col: t.Rim},
			op{kind: opText, x: wellPad, ty: wellPad, text: labelText},
			op{kind: opText, x: wellPad, ty: wellPad + labelText.Height + 0.8, text: msg},
		)
		blocks = append(blocks, well)
	}

	// Facts grid: 3 columns on wide cards, 2 on narrow? Card inner ≥ 80mm so 3.
	facts := make([]struct{ label, value string }, 0, 4)
	if lead.Scale != "" {
		facts = append(facts, struct{ label, value string }{"规模", lead.Scale})
	}
	if lead.ContactName != "" && lead.ContactName != lead.Name {
		facts = append(facts, struct{ label, value string }{"联系人", lead.ContactName})
	}
	if lead.Contact != "" && len(strings.Split(metaLine, "  ·  ")) == 1 {
		facts = append(facts, struct{ label, value string }{"联系方式", lead.Contact})
	}
	if len(facts) > 0 {
		cols := 3
		colW := inner / float64(cols)
		const factLabelPt = 7.4
		linesPerRow := make([]float64, (len(facts)+cols-1)/cols)
		for i, fact := range facts {
			row := i / cols
			h := r.text(fact.value, colW-2.4, m.fontSize, true, t.Ink, canvas.Left).Height
			if h > linesPerRow[row] {
				linesPerRow[row] = h
			}
			_ = i
		}
		cardH := 0.0
		rowHeights := make([]float64, len(linesPerRow))
		for i, h := range linesPerRow {
			rowHeights[i] = pt(7.4)*1.3*0.6 + h + 1.6
			cardH += rowHeights[i]
		}
		factsBlock := block{height: cardH}
		for i, fact := range facts {
			row := i / cols
			col := i % cols
			y := 0.0
			for r2 := 0; r2 < row; r2++ {
				y += rowHeights[r2]
			}
			x := float64(col) * colW
			labText := r.text(fact.label, colW-2.4, factLabelPt, false, t.Subtle, canvas.Left)
			valText := r.text(fact.value, colW-2.4, m.fontSize, true, t.Ink, canvas.Left)
			factsBlock.ops = append(factsBlock.ops,
				op{kind: opText, x: x, ty: y, text: labText},
				op{kind: opText, x: x, ty: y + labText.Height + 0.1, text: valText},
			)
		}
		blocks = append(blocks, factsBlock, spacer(m.gap))
	}

	// Topics chips.
	if len(lead.Topics) > 0 {
		blocks = append(blocks, r.chipsBlock(lead.Topics, inner, m, t.Subtle, t.Popover, t.Edge)...)
		blocks = append(blocks, spacer(m.gap))
	}

	if lead.Kind == KindPersonal {
		entries := lead.ProfileEntries()
		if len(entries) > 0 {
			labels := make([]string, 0, len(entries))
			for _, e := range entries {
				labels = append(labels, e[0]+" · "+e[1])
			}
			blocks = append(blocks, r.sectionLabel("画像", inner, m)...)
			blocks = append(blocks, r.chipsBlock(labels, inner, m, t.Secondary, t.Popover, t.Edge)...)
			blocks = append(blocks, spacer(m.gap))
		}
	} else {
		// Departments: omit the whole section when the lead left it blank.
		if len(lead.Depts) > 0 {
			blocks = append(blocks, r.sectionLabel("部门结构", inner, m)...)
			labels := make([]string, 0, len(lead.Depts))
			for _, d := range lead.Depts {
				label := d.Name
				if d.HasHeadcount() {
					label += " · " + d.Headcount + " 人"
				}
				labels = append(labels, label)
			}
			blocks = append(blocks, r.chipsBlock(labels, inner, m, t.Secondary, t.Popover, t.Edge)...)
			blocks = append(blocks, spacer(m.gap))
		}

		// Pain points: likewise omit when empty.
		if len(lead.Pains) > 0 {
			blocks = append(blocks, r.sectionLabel("繁琐任务", inner, m)...)
			lines := make([]string, 0, len(lead.Pains))
			for _, p := range lead.Pains {
				line := "• " + p.Task
				if p.Freq != "" {
					line += "  ·  频率 " + p.Freq
				}
				if p.Hours != "" {
					line += "  ·  耗时 " + p.Hours
				}
				if p.Note != "" {
					line += "  ·  " + p.Note
				}
				lines = append(lines, line)
			}
			blocks = append(blocks, r.paragraph(strings.Join(lines, "\n"), inner, m.fontSize, false, t.Ink)...)
			blocks = append(blocks, spacer(m.gap))
		}

		if lead.HumanReview != "" {
			blocks = append(blocks, r.labeledWell("必须人审", lead.HumanReview, inner, m)...)
			blocks = append(blocks, spacer(m.gap))
		}
		if lead.Expectation != "" {
			blocks = append(blocks, r.labeledWell("期望", lead.Expectation, inner, m)...)
			blocks = append(blocks, spacer(m.gap))
		}
	}

	// Card footer: source + id. The id box spans the card's inner width so a
	// 36-char UUID right-aligns to the card edge at a legible print size.
	foot := r.text(SourceLabel(lead.Source), inner/2, 7.2, false, t.Secondary, canvas.Left)
	idText := r.text(lead.ID, inner, 7.2, false, t.Secondary, canvas.Right)
	footH := math.Max(foot.Height, idText.Height) + 1.2
	footBlock := block{height: footH}
	footBlock.ops = append(footBlock.ops,
		op{kind: opText, x: 0, ty: 1.2, text: foot},
		op{kind: opText, x: 0, ty: 1.2, text: idText},
	)
	blocks = append(blocks, footBlock)
	return blocks
}

// glassPaneOps paints one solid-glass pane: a hairline edge, the card face
// inset inside it, a lit top rim and a soft shade along the foot. Vector and
// raster renderers share the same four primitives so PDF/PNG match HTML.
func glassPaneOps(x, y, w, h, r float64, t Theme) []op {
	const edge = 0.28
	return []op{
		{kind: opRoundRect, x: x, y: y, w: w, h: h, r: r, col: t.Shade},
		{kind: opRoundRect, x: x + edge, y: y + edge, w: w - 2*edge, h: h - 2*edge, r: r - edge, col: t.Card},
		{kind: opRect, x: x + 3*edge, y: y + 0.55, w: w - 6*edge, h: 0.35, col: t.Rim},
		{kind: opRect, x: x + edge, y: y + h - edge - 0.5, w: w - 2*edge, h: 0.5, col: t.Shade},
	}
}

// sectionLabel renders a small uppercase-ish section heading.
func (r *renderer) sectionLabel(label string, width float64, m cardMetrics) []block {
	text := r.text(label, width, m.smallPt-1.2, true, r.theme.Subtle, canvas.Left)
	return []block{{height: text.Height + 1.0, ops: []op{{kind: opText, x: 0, ty: 0, text: text}}}}
}

// paragraph renders wrapped body text (newlines preserved as paragraphs).
func (r *renderer) paragraph(text string, width float64, size float64, bold bool, col color.RGBA) []block {
	if strings.TrimSpace(text) == "" {
		return nil
	}
	tb := r.text(text, width, size, bold, col, canvas.Left)
	return []block{{height: tb.Height, ops: []op{{kind: opText, x: 0, ty: 0, text: tb}}}}
}

// labeledWell renders a label + body inside a light popover well.
func (r *renderer) labeledWell(label, body string, width float64, m cardMetrics) []block {
	const wellPad = 2.4
	innerW := width - 2*wellPad
	lab := r.text(label, innerW, m.smallPt-0.6, true, r.theme.Subtle, canvas.Left)
	txt := r.text(body, innerW, m.fontSize, false, r.theme.Ink, canvas.Left)
	height := wellPad + lab.Height + 0.7 + txt.Height + wellPad
	blk := block{height: height, ops: []op{
		{kind: opRoundRect, x: 0, y: 0, w: width, h: height, r: 2.2, col: r.theme.Popover},
		{kind: opRect, x: 2.4, y: 0.35, w: width - 4.8, h: 0.35, col: r.theme.Rim},
		{kind: opText, x: wellPad, ty: wellPad, text: lab},
		{kind: opText, x: wellPad, ty: wellPad + lab.Height + 0.7, text: txt},
	}}
	return []block{blk}
}

// chipsBlock lays chips out in rows, wrapping at the card width.
func (r *renderer) chipsBlock(labels []string, width float64, m cardMetrics, fg, bg, edge color.RGBA) []block {
	if len(labels) == 0 {
		return nil
	}
	const chipH = 4.4
	const chipPadX = 2.4
	const gapX = 1.6
	const gapY = 1.4
	ptSize := m.smallPt - 0.6

	type chip struct {
		text  string
		width float64
	}
	chips := make([]chip, 0, len(labels))
	maxTextW := width - 2*chipPadX
	if maxTextW < 1 {
		maxTextW = 1
	}
	for _, label := range labels {
		label = r.fitText(label, ptSize, false, maxTextW)
		tb := r.text(label, 0, ptSize, false, fg, canvas.Left)
		chips = append(chips, chip{text: label, width: tb.Width + 2*chipPadX})
	}
	rows := make([][]chip, 0, 2)
	rowWidths := make([]float64, 0, 2)
	current := make([]chip, 0, 4)
	currentW := 0.0
	for _, c := range chips {
		if currentW > 0 && currentW+gapX+c.width > width {
			rows = append(rows, current)
			rowWidths = append(rowWidths, currentW)
			current = nil
			currentW = 0
		}
		if currentW > 0 {
			currentW += gapX
		}
		current = append(current, c)
		currentW += c.width
	}
	if len(current) > 0 {
		rows = append(rows, current)
		rowWidths = append(rowWidths, currentW)
	}
	height := float64(len(rows))*chipH + float64(len(rows)-1)*gapY
	blk := block{height: height}
	for rowIdx, row := range rows {
		y := float64(rowIdx) * (chipH + gapY)
		x := 0.0
		for _, c := range row {
			blk.ops = append(blk.ops,
				op{kind: opRoundRect, x: x, y: y, w: c.width, h: chipH, r: 1.8, col: bg},
				op{kind: opText, x: x + chipPadX, ty: y + 0.55, text: r.text(c.text, 0, ptSize, false, fg, canvas.Left)},
			)
			x += c.width + gapX
		}
	}
	return []block{blk}
}

// buildMasthead creates the document header flow (brand bar, title, filter
// line, stat tiles). Used at the top of the first page of PDF and PNG.
func (r *renderer) buildMasthead(d Document, width float64, narrow bool) []block {
	t := r.theme
	blocks := make([]block, 0, 8)
	innerW := width
	pad := 5.0
	if narrow {
		pad = 4.4
	}

	// Brand row: mark + wordmark + pill.
	markSize := 8.4
	brandRow := block{height: markSize}
	brandText := r.text("FDE2E™ Hive", 0, 13, true, t.Ink, canvas.Left)
	brandRow.ops = append(brandRow.ops,
		op{kind: opRoundRect, x: 0, y: 0, w: markSize, h: markSize, r: 2.2, col: t.Brand},
		op{kind: opText, x: 0.9, ty: 1.15, text: r.text("F", 0, 15, true, t.BrandInk, canvas.Left)},
		op{kind: opText, x: markSize + 2.2, ty: 1.6, text: brandText},
	)
	pillLabel := fmt.Sprintf("联系线索 · %d 条", d.Summary.Total)
	pillW := r.text(pillLabel, 0, 8.2, true, t.BrandStrong, canvas.Left).Width + 5.4
	brandRow.ops = append(brandRow.ops,
		op{kind: opRoundRect, x: innerW - pillW, y: 1.2, w: pillW, h: 4.8, r: 2.4, col: t.BrandSoft},
		op{kind: opText, x: innerW - pillW + 2.7, ty: 2.0, text: r.text(pillLabel, 0, 8.2, true, t.BrandStrong, canvas.Left)},
	)
	blocks = append(blocks, brandRow, spacer(4.4))

	title := r.text("联系线索汇总", innerW, 21, true, t.Ink, canvas.Left)
	blocks = append(blocks, block{height: title.Height, ops: []op{{kind: opText, x: 0, ty: 0, text: title}}}, spacer(1.4))

	sub := r.text("生成时间 "+GeneratedAt(d.Now)+"  ·  筛选："+d.Filter.Describe(), innerW, 8.6, false, t.Secondary, canvas.Left)
	blocks = append(blocks, block{height: sub.Height, ops: []op{{kind: opText, x: 0, ty: 0, text: sub}}}, spacer(4.2))

	// Stat tiles: total / personal / company / each present status.
	tiles := make([]struct {
		label  string
		value  int
		accent color.RGBA
	}, 0, 6)
	tiles = append(tiles, struct {
		label  string
		value  int
		accent color.RGBA
	}{"全部线索", d.Summary.Total, t.Ink})
	tiles = append(tiles, struct {
		label  string
		value  int
		accent color.RGBA
	}{"个人", d.Summary.Personal, t.BrandStrong})
	tiles = append(tiles, struct {
		label  string
		value  int
		accent color.RGBA
	}{"企业", d.Summary.Company, t.Info})
	for _, status := range d.Summary.SortedStatuses() {
		pal := t.TonePalette(StatusTone(status))
		tiles = append(tiles, struct {
			label  string
			value  int
			accent color.RGBA
		}{StatusLabel(status), d.Summary.ByStatus[status], color.RGBA{R: pal.Fg.R, G: pal.Fg.G, B: pal.Fg.B, A: 0xff}})
	}
	cols := len(tiles)
	if narrow && cols > 3 {
		cols = 3
	}
	if cols < 1 {
		cols = 1
	}
	gap := 2.6
	tileW := (innerW - float64(cols-1)*gap) / float64(cols)
	const tileH = 14.2
	rows := (len(tiles) + cols - 1) / cols
	statBlock := block{height: float64(rows)*tileH + float64(rows-1)*gap}
	for i, tile := range tiles {
		row := i / cols
		col := i % cols
		x := float64(col) * (tileW + gap)
		y := float64(row) * (tileH + gap)
		statBlock.ops = append(statBlock.ops,
			op{kind: opRoundRect, x: x, y: y, w: tileW, h: tileH, r: 2.6, col: t.Popover},
			op{kind: opText, x: x + 3.0, ty: y + 2.1, text: r.text(fmt.Sprintf("%d", tile.value), 0, 17, true, tile.accent, canvas.Left)},
			op{kind: opText, x: x + 3.0, ty: y + 8.7, text: r.text(tile.label, 0, 7.8, false, t.Secondary, canvas.Left)},
		)
	}
	blocks = append(blocks, statBlock)
	_ = pad
	return blocks
}
