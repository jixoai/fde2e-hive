package export

import (
	"fmt"
	"image/color"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/xuri/excelize/v2"
)

// RenderXLSX builds a two-sheet workbook:
//
//	线索 — the lead rows in a human-friendly column set (mirrors the 18-column
//	       CSV semantics but with Chinese headers, readable status labels, wrap
//	       text, frozen header, auto filter and status-tone fills);
//	汇总 — title, export time, active filter, counts and a colour legend.
func RenderXLSX(d Document) ([]byte, error) {
	t := d.Theme
	f := excelize.NewFile()
	defer func() { _ = f.Close() }()
	leadsSheet := "线索"
	summarySheet := "汇总"
	if err := f.SetSheetName("Sheet1", leadsSheet); err != nil {
		return nil, fmt.Errorf("export xlsx: rename sheet: %w", err)
	}
	if _, err := f.NewSheet(summarySheet); err != nil {
		return nil, fmt.Errorf("export xlsx: new sheet: %w", err)
	}

	headerStyle, err := f.NewStyle(&excelize.Style{
		Font:      &excelize.Font{Bold: true, Size: 11, Color: hexOf(t.BrandInk), Family: "Noto Sans SC"},
		Fill:      excelize.Fill{Type: "pattern", Pattern: 1, Color: []string{hexOf(t.BrandStrong)}},
		Alignment: &excelize.Alignment{Vertical: "center", Horizontal: "left", WrapText: true},
		Border: []excelize.Border{
			{Type: "bottom", Color: hexOf(t.Brand), Style: 1},
		},
	})
	if err != nil {
		return nil, err
	}
	bodyStyle, err := f.NewStyle(&excelize.Style{
		Font:      &excelize.Font{Size: 10, Color: hexOf(t.Ink), Family: "Noto Sans SC"},
		Alignment: &excelize.Alignment{Vertical: "top", Horizontal: "left", WrapText: true},
		Border: []excelize.Border{
			{Type: "bottom", Color: hexOf(t.Edge), Style: 1},
		},
	})
	if err != nil {
		return nil, err
	}
	altBodyStyle, err := f.NewStyle(&excelize.Style{
		Font:      &excelize.Font{Size: 10, Color: hexOf(t.Ink), Family: "Noto Sans SC"},
		Fill:      excelize.Fill{Type: "pattern", Pattern: 1, Color: []string{hexOf(t.Panel)}},
		Alignment: &excelize.Alignment{Vertical: "top", Horizontal: "left", WrapText: true},
		Border: []excelize.Border{
			{Type: "bottom", Color: hexOf(t.Edge), Style: 1},
		},
	})
	if err != nil {
		return nil, err
	}

	headers := []string{
		"ID", "提交时间", "状态", "类型", "公司 / 昵称", "行业", "联系人", "联系方式",
		"规模", "关注话题", "诊断摘要 / 留言", "部门结构", "繁琐任务", "必须人审", "期望",
		"画像公司", "画像职务", "画像行业", "来源", "页面来源",
	}
	widths := []float64{42, 17, 9, 7, 24, 16, 12, 20, 12, 28, 52, 34, 40, 26, 30, 18, 16, 16, 11, 34}
	for i, header := range headers {
		cell, _ := excelize.CoordinatesToCellName(i+1, 1)
		if err := f.SetCellValue(leadsSheet, cell, header); err != nil {
			return nil, err
		}
		col, _ := excelize.ColumnNumberToName(i + 1)
		if err := f.SetColWidth(leadsSheet, col, col, widths[i]); err != nil {
			return nil, err
		}
	}
	lastCol, _ := excelize.ColumnNumberToName(len(headers))
	if err := f.SetCellStyle(leadsSheet, "A1", lastCol+"1", headerStyle); err != nil {
		return nil, err
	}
	if err := f.SetRowHeight(leadsSheet, 1, 26); err != nil {
		return nil, err
	}
	if err := f.SetPanes(leadsSheet, &excelize.Panes{
		Freeze:      true,
		Split:       false,
		YSplit:      1,
		TopLeftCell: "A2",
		ActivePane:  "bottomLeft",
	}); err != nil {
		return nil, err
	}
	if err := f.AutoFilter(leadsSheet, "A1:"+lastCol+"1", nil); err != nil {
		return nil, err
	}
	if err := configureXLSXPrint(f, leadsSheet, 2, d, true); err != nil {
		return nil, err
	}

	// Status-tone fills are keyed on the status label; the style map keeps the
	// NewStyle count bounded (one style per status per row parity).
	statusStyles := map[string][2]int{}
	for row, lead := range d.Leads {
		rowNum := row + 2
		tone := StatusTone(lead.Status)
		pal := t.TonePalette(tone)
		base := bodyStyle
		if row%2 == 1 {
			base = altBodyStyle
		}
		key := lead.Status + fmt.Sprintf("/%d", row%2)
		ids, ok := statusStyles[key]
		if !ok {
			id, styleErr := f.NewStyle(&excelize.Style{
				Font:      &excelize.Font{Size: 10, Bold: true, Color: pal.Fg.Hex(), Family: "Noto Sans SC"},
				Fill:      excelize.Fill{Type: "pattern", Pattern: 1, Color: []string{pal.Bg.Hex()}},
				Alignment: &excelize.Alignment{Vertical: "top", Horizontal: "center", WrapText: true},
				Border: []excelize.Border{
					{Type: "bottom", Color: hexOf(t.Edge), Style: 1},
				},
			})
			if styleErr != nil {
				return nil, styleErr
			}
			ids = [2]int{id, id}
			statusStyles[key] = ids
		}
		values := []string{
			lead.ID,
			FormatTime(lead.CreatedAt),
			StatusLabel(lead.Status),
			KindLabel(lead.Kind),
			lead.Name,
			lead.Industry,
			lead.ContactName,
			lead.Contact,
			lead.Scale,
			strings.Join(lead.Topics, " / "),
			lead.Message,
			xlsxDepts(lead.Depts),
			xlsxPains(lead.Pains),
			lead.HumanReview,
			lead.Expectation,
			lead.ProfileCompany,
			lead.ProfileRole,
			lead.ProfileIndustry,
			SourceLabel(lead.Source),
			PageSourceLabel(lead.OpenB),
		}
		for col, value := range values {
			cell, _ := excelize.CoordinatesToCellName(col+1, rowNum)
			if err := f.SetCellStr(leadsSheet, cell, sanitizeCell(value)); err != nil {
				return nil, err
			}
		}
		lastCell, _ := excelize.CoordinatesToCellName(len(headers), rowNum)
		if err := f.SetCellStyle(leadsSheet, fmt.Sprintf("A%d", rowNum), lastCell, base); err != nil {
			return nil, err
		}
		// Status column (C) wears its semantic badge palette.
		if err := f.SetCellStyle(leadsSheet, fmt.Sprintf("C%d", rowNum), fmt.Sprintf("C%d", rowNum), ids[0]); err != nil {
			return nil, err
		}
		// Row height: estimate wrapped lines from the widest cells so the sheet
		// opens without clipped text (excelize does not auto-fit wrap heights).
		if err := f.SetRowHeight(leadsSheet, rowNum, estimateRowHeight(values, widths)); err != nil {
			return nil, err
		}
	}

	if err := renderXLSXSummary(f, summarySheet, d, headerStyle, bodyStyle); err != nil {
		return nil, err
	}

	f.SetActiveSheet(0)
	f.SetPanes(leadsSheet, &excelize.Panes{Freeze: true, YSplit: 1, TopLeftCell: "A2", ActivePane: "bottomLeft"})
	buf, err := f.WriteToBuffer()
	if err != nil {
		return nil, fmt.Errorf("export xlsx: write: %w", err)
	}
	return buf.Bytes(), nil
}

func renderXLSXSummary(f *excelize.File, sheet string, d Document, headerStyle, bodyStyle int) error {
	t := d.Theme
	titleStyle, err := f.NewStyle(&excelize.Style{
		Font: &excelize.Font{Bold: true, Size: 16, Color: hexOf(t.BrandStrong), Family: "Noto Sans SC"},
	})
	if err != nil {
		return err
	}
	if err := f.SetCellValue(sheet, "A1", "FDE2E Hive · 联系线索汇总"); err != nil {
		return err
	}
	if err := f.SetCellStyle(sheet, "A1", "A1", titleStyle); err != nil {
		return err
	}
	if err := f.SetRowHeight(sheet, 1, 30); err != nil {
		return err
	}
	rows := [][2]string{
		{"生成时间", GeneratedAt(d.Now)},
		{"筛选条件", d.Filter.Describe()},
		{"线索总数", fmt.Sprintf("%d", d.Summary.Total)},
		{"个人线索", fmt.Sprintf("%d", d.Summary.Personal)},
		{"企业线索", fmt.Sprintf("%d", d.Summary.Company)},
	}
	for _, status := range StatusOrder {
		rows = append(rows, [2]string{StatusLabel(status), fmt.Sprintf("%d", d.Summary.ByStatus[status])})
	}
	row := 3
	for _, kv := range rows {
		if err := f.SetCellValue(sheet, fmt.Sprintf("A%d", row), kv[0]); err != nil {
			return err
		}
		if err := f.SetCellValue(sheet, fmt.Sprintf("B%d", row), kv[1]); err != nil {
			return err
		}
		if err := f.SetCellStyle(sheet, fmt.Sprintf("A%d", row), fmt.Sprintf("B%d", row), bodyStyle); err != nil {
			return err
		}
		row++
	}
	// Status legend with the semantic fills so readers can map colours back to labels.
	legendStart := row + 1
	if err := f.SetCellValue(sheet, fmt.Sprintf("A%d", legendStart), "状态图例"); err != nil {
		return err
	}
	for i, status := range StatusOrder {
		pal := t.TonePalette(StatusTone(status))
		styleID, styleErr := f.NewStyle(&excelize.Style{
			Font:      &excelize.Font{Bold: true, Size: 10, Color: pal.Fg.Hex(), Family: "Noto Sans SC"},
			Fill:      excelize.Fill{Type: "pattern", Pattern: 1, Color: []string{pal.Bg.Hex()}},
			Alignment: &excelize.Alignment{Vertical: "center", Horizontal: "center"},
			Border:    []excelize.Border{{Type: "bottom", Color: pal.Line.Hex(), Style: 1}},
		})
		if styleErr != nil {
			return styleErr
		}
		cell := fmt.Sprintf("A%d", legendStart+1+i)
		if err := f.SetCellValue(sheet, cell, StatusLabel(status)); err != nil {
			return err
		}
		if err := f.SetCellStyle(sheet, cell, cell, styleID); err != nil {
			return err
		}
		_ = headerStyle
	}
	if err := f.SetColWidth(sheet, "B", "B", 48); err != nil {
		return err
	}
	if err := configureXLSXPrint(f, sheet, 1, d, false); err != nil {
		return err
	}
	return nil
}

// configureXLSXPrint makes the workbook printable: A4, landscape for the wide
// ledger, fit-to-width so columns are not cut at the right margin, and a footer
// with generation time + page numbers. `fitWidth` 2 keeps the 20-column ledger
// legible instead of shrinking it onto one page.
func configureXLSXPrint(f *excelize.File, sheet string, fitWidth int, d Document, landscape bool) error {
	orientation := "portrait"
	if landscape {
		orientation = "landscape"
	}
	fitHeight := 0
	paperA4 := 9
	margin := 0.4
	scale := true
	if err := f.SetPageLayout(sheet, &excelize.PageLayoutOptions{
		Orientation: &orientation,
		FitToWidth:  &fitWidth,
		FitToHeight: &fitHeight,
		Size:        &paperA4,
	}); err != nil {
		return err
	}
	if err := f.SetSheetProps(sheet, &excelize.SheetPropsOptions{FitToPage: &scale}); err != nil {
		return err
	}
	if err := f.SetPageMargins(sheet, &excelize.PageLayoutMarginsOptions{
		Left: &margin, Right: &margin, Top: &margin, Bottom: &margin,
		Header: &margin, Footer: &margin,
	}); err != nil {
		return err
	}
	generated := GeneratedAt(d.Now)
	return f.SetHeaderFooter(sheet, &excelize.HeaderFooterOptions{
		OddHeader: "&L线索台账&R" + generated,
		OddFooter: "&LFDÉ2E 联系线索导出&R第 &P / &N 页",
	})
}

func xlsxDepts(depts []Dept) string {
	parts := make([]string, 0, len(depts))
	for _, dept := range depts {
		label := dept.Name
		if dept.HasHeadcount() {
			label += "（" + dept.Headcount + " 人）"
		}
		parts = append(parts, label)
	}
	return strings.Join(parts, "；")
}

func xlsxPains(pains []Pain) string {
	parts := make([]string, 0, len(pains))
	for _, pain := range pains {
		item := pain.Task
		if pain.Freq != "" {
			item += " / " + pain.Freq
		}
		if pain.Hours != "" {
			item += " / " + pain.Hours
		}
		if pain.Note != "" {
			item += "（" + pain.Note + "）"
		}
		parts = append(parts, item)
	}
	return strings.Join(parts, "；")
}

// sanitizeCell neutralizes values that Excel would interpret as formulas
// (same rule as the CSV export) while leaving ordinary text untouched. The
// prefix scan mirrors csvSafe: Unicode whitespace/control/format characters are
// skipped because Excel ignores them before deciding a cell is a formula.
func sanitizeCell(value string) string {
	trimmed := strings.TrimLeftFunc(value, func(r rune) bool {
		return unicode.IsSpace(r) || unicode.IsControl(r) || unicode.Is(unicode.Cf, r)
	})
	if trimmed == "" {
		return value
	}
	switch trimmed[0] {
	case '=', '+', '-', '@':
		return "'" + value
	}
	return value
}

func estimateRowHeight(values []string, widths []float64) float64 {
	maxLines := 1
	for i, value := range values {
		if value == "" || i >= len(widths) {
			continue
		}
		// CJK glyphs are ~2 columns wide in Excel's width units.
		units := 0.0
		for _, r := range value {
			if utf8.RuneLen(r) > 1 && r >= 0x2E80 {
				units += 2
			} else {
				units += 1
			}
		}
		lines := int(units/widths[i]) + 1
		if lines > maxLines {
			maxLines = lines
		}
	}
	if maxLines > 24 {
		maxLines = 24
	}
	height := float64(maxLines)*14 + 6
	if height < 20 {
		height = 20
	}
	return height
}

func hexOf(c color.RGBA) string { return Hex(c) }
