package export

import (
	"fmt"
	"html"
	"image/color"
	"math"
	"strings"
)

// RenderHTML produces a standalone responsive document: inline CSS, no
// external resources, solid-glass panes, print-friendly. All lead data is
// escaped with html.EscapeString before interpolation.
func RenderHTML(d Document) ([]byte, error) {
	t := d.Theme
	var b strings.Builder
	b.Grow(8 << 10)

	b.WriteString("<!doctype html>\n<html lang=\"zh-CN\">\n<head>\n<meta charset=\"utf-8\">\n")
	b.WriteString("<meta name=\"viewport\" content=\"width=device-width, initial-scale=1\">\n")
	b.WriteString("<meta name=\"color-scheme\" content=\"light\">\n")
	fmt.Fprintf(&b, "<title>联系线索汇总 · %s</title>\n", html.EscapeString(GeneratedAt(d.Now)))
	b.WriteString("<style>\n")
	writeHTMLCSS(&b, t)
	b.WriteString("</style>\n</head>\n<body>\n")
	b.WriteString("<div class=\"page\">\n")

	// Masthead.
	b.WriteString("<header class=\"masthead glass panel\">\n")
	b.WriteString("  <div class=\"brand-row\">\n")
	b.WriteString("    <div class=\"brand\">\n")
	fmt.Fprintf(&b, "      <span class=\"brand-mark\" aria-hidden=\"true\"><svg viewBox=\"0 0 100 100\" width=\"22\" height=\"22\"><path fill=\"%s\" d=\"M0 0 H55 V14 H14 V86 H86 V42 H100 V100 H0 Z\"></path><path fill=\"%s\" d=\"M61 0 H100 V36 H86 V14 H61 Z\"></path></svg></span>\n", t.CSS(t.BrandInk), t.CSS(t.Brand))
	b.WriteString("      <span class=\"brand-name\">FDE2E<sup>™</sup> Hive</span>\n")
	b.WriteString("    </div>\n")
	fmt.Fprintf(&b, "    <span class=\"pill\">联系线索 · %d 条</span>\n", d.Summary.Total)
	b.WriteString("  </div>\n")
	b.WriteString("  <h1>联系线索汇总</h1>\n")
	fmt.Fprintf(&b, "  <p class=\"sub\">生成时间 %s · 筛选：%s</p>\n",
		html.EscapeString(GeneratedAt(d.Now)), html.EscapeString(d.Filter.Describe()))
	b.WriteString("  <div class=\"stats\">\n")
	writeStatTile(&b, t, "全部线索", d.Summary.Total, RGB{t.Ink.R, t.Ink.G, t.Ink.B})
	writeStatTile(&b, t, "个人", d.Summary.Personal, RGB{t.BrandStrong.R, t.BrandStrong.G, t.BrandStrong.B})
	writeStatTile(&b, t, "企业", d.Summary.Company, RGB{t.Info.R, t.Info.G, t.Info.B})
	for _, status := range d.Summary.SortedStatuses() {
		pal := t.TonePalette(StatusTone(status))
		writeStatTile(&b, t, StatusLabel(status), d.Summary.ByStatus[status], rgbFromPalette(pal.Fg))
	}
	b.WriteString("  </div>\n</header>\n")

	if len(d.Leads) == 0 {
		b.WriteString("<section class=\"empty glass panel\"><p>当前筛选没有命中线索。</p></section>\n")
	} else {
		b.WriteString("<section class=\"grid\" aria-label=\"线索列表\">\n")
		for _, lead := range d.Leads {
			writeLeadCard(&b, t, lead)
		}
		b.WriteString("</section>\n")
	}

	// Footer.
	fmt.Fprintf(&b, "<footer class=\"doc-foot\"><span>FDE2E Hive · 联系线索导出</span><span>%s · 共 %d 条</span></footer>\n",
		html.EscapeString(GeneratedAt(d.Now)), d.Summary.Total)
	b.WriteString("</div>\n</body>\n</html>\n")
	return []byte(b.String()), nil
}

func writeStatTile(b *strings.Builder, t Theme, label string, value int, accent RGB) {
	fmt.Fprintf(b, "    <div class=\"stat\"><span class=\"stat-value\" style=\"color:%s\">%d</span><span class=\"stat-label\">%s</span></div>\n",
		accent.Hex(), value, html.EscapeString(label))
}

func rgbFromPalette(c RGB) RGB { return c }

func writeLeadCard(b *strings.Builder, t Theme, lead Lead) {
	pal := t.TonePalette(StatusTone(lead.Status))
	kindLabel := KindLabel(lead.Kind)
	kindColor := t.Info
	kindSoft := t.InfoSoft
	kindLine := t.InfoLine
	if lead.Kind == KindPersonal {
		kindColor = t.BrandStrong
		kindSoft = t.BrandSoft
		kindLine = t.Brand
	}

	b.WriteString("  <article class=\"card glass\">\n")
	b.WriteString("    <div class=\"card-top\">\n")
	b.WriteString("      <div class=\"badges\">\n")
	fmt.Fprintf(b, "        <span class=\"badge\" style=\"color:%s;background:%s;border-color:%s\">%s</span>\n",
		t.CSS(kindColor), t.CSS(kindSoft), t.CSS(kindLine), html.EscapeString(kindLabel))
	if lead.Source == "email" {
		fmt.Fprintf(b, "        <span class=\"badge\" style=\"color:%s;background:%s;border-color:%s\">邮件来信</span>\n",
			t.CSS(t.Secondary), t.CSS(t.Muted), t.CSS(t.Edge))
	}
	b.WriteString("      </div>\n")
	fmt.Fprintf(b, "      <span class=\"badge\" style=\"color:%s;background:%s;border-color:%s\">%s</span>\n",
		pal.Fg.Hex(), pal.Bg.Hex(), pal.Line.Hex(), html.EscapeString(StatusLabel(lead.Status)))
	b.WriteString("    </div>\n")

	fmt.Fprintf(b, "    <h2 class=\"lead-name\">%s</h2>\n", html.EscapeString(lead.Name))
	b.WriteString("    <p class=\"lead-meta\">\n")
	fmt.Fprintf(b, "      <span class=\"contact\">%s</span>", html.EscapeString(orDash(lead.Contact)))
	if lead.Industry != "" {
		fmt.Fprintf(b, "<span class=\"dot\" aria-hidden=\"true\">·</span><span>%s</span>", html.EscapeString(lead.Industry))
	}
	fmt.Fprintf(b, "<span class=\"dot\" aria-hidden=\"true\">·</span><span>%s</span>\n", html.EscapeString(FormatTime(lead.CreatedAt)))
	b.WriteString("    </p>\n")

	if lead.Message != "" {
		fmt.Fprintf(b, "    <section class=\"block\">\n      <h3>%s</h3>\n      <p class=\"message\">%s</p>\n    </section>\n",
			html.EscapeString(messageLabel(lead)), html.EscapeString(lead.Message))
	}

	b.WriteString("    <dl class=\"facts\">\n")
	if lead.Scale != "" {
		writeFact(b, "规模", lead.Scale)
	}
	if lead.ContactName != "" && lead.ContactName != lead.Name {
		writeFact(b, "联系人", lead.ContactName)
	}
	b.WriteString("    </dl>\n")

	if len(lead.Topics) > 0 {
		b.WriteString("    <div class=\"chips\">\n")
		for _, topic := range lead.Topics {
			fmt.Fprintf(b, "      <span class=\"chip\" style=\"color:%s;background:%s;border-color:%s\">%s</span>\n",
				t.CSS(t.Secondary), t.CSS(t.Popover), t.CSS(t.Edge), html.EscapeString(topic))
		}
		b.WriteString("    </div>\n")
	}

	if lead.Kind == KindPersonal {
		entries := lead.ProfileEntries()
		b.WriteString("    <section class=\"block\">\n      <h3>画像</h3>\n")
		if len(entries) > 0 {
			b.WriteString("      <div class=\"chips\">\n")
			for _, entry := range entries {
				fmt.Fprintf(b, "        <span class=\"chip\">%s · %s</span>\n", html.EscapeString(entry[0]), html.EscapeString(entry[1]))
			}
			b.WriteString("      </div>\n")
		} else {
			b.WriteString("      <p class=\"muted\">未填写公司 / 职务 / 行业画像。</p>\n")
		}
		b.WriteString("    </section>\n")
	} else {
		b.WriteString("    <section class=\"block\">\n      <h3>部门结构</h3>\n")
		if len(lead.Depts) > 0 {
			b.WriteString("      <div class=\"chips\">\n")
			for _, dept := range lead.Depts {
				label := dept.Name
				if dept.HasHeadcount() {
					label += " · " + dept.Headcount + " 人"
				}
				fmt.Fprintf(b, "        <span class=\"chip\">%s</span>\n", html.EscapeString(label))
			}
			b.WriteString("      </div>\n")
		} else {
			b.WriteString("      <p class=\"muted\">未填写部门结构。</p>\n")
		}
		b.WriteString("    </section>\n")

		b.WriteString("    <section class=\"block\">\n      <h3>繁琐任务</h3>\n")
		if len(lead.Pains) > 0 {
			b.WriteString("      <ul class=\"pains\">\n")
			for _, pain := range lead.Pains {
				fmt.Fprintf(b, "        <li><span class=\"pain-task\">%s</span>", html.EscapeString(pain.Task))
				if pain.Freq != "" {
					fmt.Fprintf(b, "<span class=\"pain-meta\">频率 %s</span>", html.EscapeString(pain.Freq))
				}
				if pain.Hours != "" {
					fmt.Fprintf(b, "<span class=\"pain-meta\">耗时 %s</span>", html.EscapeString(pain.Hours))
				}
				if pain.Note != "" {
					fmt.Fprintf(b, "<span class=\"pain-meta\">%s</span>", html.EscapeString(pain.Note))
				}
				b.WriteString("</li>\n")
			}
			b.WriteString("      </ul>\n")
		} else {
			b.WriteString("      <p class=\"muted\">未填写繁琐任务。</p>\n")
		}
		b.WriteString("    </section>\n")

		if lead.HumanReview != "" {
			fmt.Fprintf(b, "    <section class=\"block\">\n      <h3>必须人审</h3>\n      <p class=\"message small\">%s</p>\n    </section>\n",
				html.EscapeString(lead.HumanReview))
		}
		if lead.Expectation != "" {
			fmt.Fprintf(b, "    <section class=\"block\">\n      <h3>期望</h3>\n      <p class=\"message small\">%s</p>\n    </section>\n",
				html.EscapeString(lead.Expectation))
		}
	}

	fmt.Fprintf(b, "    <footer class=\"card-foot\"><span>%s</span><code>%s</code></footer>\n",
		html.EscapeString(SourceLabel(lead.Source)), html.EscapeString(lead.ID))
	b.WriteString("  </article>\n")
}

func writeFact(b *strings.Builder, label, value string) {
	fmt.Fprintf(b, "      <div class=\"fact\"><dt>%s</dt><dd>%s</dd></div>\n",
		html.EscapeString(label), html.EscapeString(value))
}

func messageLabel(lead Lead) string {
	if lead.Kind == KindPersonal {
		return "留言"
	}
	return "诊断摘要"
}

func orDash(value string) string {
	if strings.TrimSpace(value) == "" {
		return "—"
	}
	return value
}

// writeHTMLCSS emits the inline stylesheet. Every color comes from the theme.
func writeHTMLCSS(b *strings.Builder, t Theme) {
	fmt.Fprintf(b, `:root{color-scheme:light}
*{box-sizing:border-box}
html{-webkit-text-size-adjust:100%%}
body{margin:0;background:%s;color:%s;font-family:"Geist Variable","PingFang SC","Hiragino Sans GB","Microsoft YaHei UI","Microsoft YaHei",system-ui,-apple-system,sans-serif;font-size:14px;line-height:1.65;font-synthesis-weight:none;background-image:radial-gradient(62rem 42rem at 12%% -6rem,%s,transparent 62%%),radial-gradient(52rem 38rem at 92%% 4rem,%s,transparent 60%%),radial-gradient(64rem 46rem at 55%% 110%% ,%s,transparent 62%%);background-repeat:no-repeat}
.page{max-width:1120px;margin:0 auto;padding:32px 24px 40px}
.glass{background:%s;border-radius:16px;box-shadow:inset 0 1px 0 %s,inset 0 0 0 1px %s,0 0 0 1px %s,0 1px 2px %s,0 12px 32px -14px %s}
.panel{background:%s}
.masthead{padding:28px 28px 24px;margin-bottom:24px}
.brand-row{display:flex;align-items:center;justify-content:space-between;gap:12px;flex-wrap:wrap}
.brand{display:flex;align-items:center;gap:10px}
.brand-mark{display:inline-flex;width:34px;height:34px;border-radius:10px;background:%s;align-items:center;justify-content:center;box-shadow:inset 0 1px 0 %s,0 0 0 1px %s}
.brand-name{font-weight:700;font-size:16px;letter-spacing:.2px}
.brand-name sup{font-size:9px;margin-left:1px}
.pill{display:inline-flex;align-items:center;padding:4px 12px;border-radius:999px;background:%s;color:%s;font-size:12px;font-weight:600;border:1px solid %s}
.masthead h1{margin:20px 0 4px;font-size:28px;line-height:1.25;letter-spacing:-.3px}
.sub{margin:0;color:%s;font-size:13px}
.stats{display:grid;grid-template-columns:repeat(auto-fit,minmax(120px,1fr));gap:10px;margin-top:20px}
.stat{display:flex;flex-direction:column;gap:2px;padding:12px 14px;border-radius:12px;background:%s;border:1px solid %s}
.stat-value{font-size:24px;font-weight:700;font-variant-numeric:tabular-nums;line-height:1.2}
.stat-label{font-size:12px;color:%s}
.grid{display:grid;grid-template-columns:repeat(auto-fill,minmax(320px,1fr));gap:16px;align-items:start}
.card{padding:18px 18px 14px;display:flex;flex-direction:column;gap:12px;break-inside:avoid;overflow-wrap:anywhere}
.card-top{display:flex;align-items:center;justify-content:space-between;gap:8px}
.badges{display:flex;gap:6px;flex-wrap:wrap}
.badge{display:inline-flex;align-items:center;padding:2px 10px;border-radius:999px;font-size:12px;font-weight:600;border:1px solid transparent;white-space:nowrap;line-height:1.55}
.lead-name{margin:0;font-size:18px;line-height:1.35;font-weight:700;letter-spacing:-.1px}
.lead-meta{margin:0;display:flex;flex-wrap:wrap;align-items:center;gap:6px;color:%s;font-size:12.5px}
.lead-meta .contact{color:%s;font-weight:600;font-variant-numeric:tabular-nums}
.dot{opacity:.55}
.block{margin:0}
.block h3{margin:0 0 6px;font-size:11px;font-weight:600;letter-spacing:.08em;text-transform:uppercase;color:%s}
.message{margin:0;padding:10px 12px;border-radius:10px;background:%s;border:1px solid %s;white-space:pre-wrap;word-break:break-word;font-size:13.5px;line-height:1.7}
.message.small{font-size:13px}
.facts{display:grid;grid-template-columns:repeat(3,minmax(0,1fr));gap:8px 12px;margin:0}
.fact{display:flex;flex-direction:column;gap:1px;min-width:0}
.fact dt{font-size:11px;color:%s}
.fact dd{margin:0;font-size:13px;font-weight:500;overflow-wrap:anywhere}
.chips{display:flex;flex-wrap:wrap;gap:6px}
.chip{display:inline-flex;align-items:center;padding:3px 9px;border-radius:8px;font-size:12px;background:%s;border:1px solid %s;color:%s;line-height:1.5;overflow-wrap:anywhere}
.pains{margin:0;padding:0;list-style:none;display:flex;flex-direction:column;gap:6px;font-size:13px}
.pains li{display:flex;flex-wrap:wrap;align-items:baseline;gap:4px 8px}
.pain-task{font-weight:600}
.pain-meta{font-size:11.5px;color:%s}
.muted{margin:0;color:%s;font-size:13px}
.card-foot{display:flex;align-items:center;justify-content:space-between;gap:8px;padding-top:10px;border-top:1px solid %s;color:%s;font-size:11.5px}
.card-foot code{font-family:"Geist Mono Variable",ui-monospace,SFMono-Regular,Menlo,monospace;font-size:11px;color:%s}
.empty{padding:40px 24px;text-align:center;color:%s}
.doc-foot{display:flex;align-items:center;justify-content:space-between;gap:12px;flex-wrap:wrap;margin-top:24px;padding:0 4px;color:%s;font-size:12px}
@media (max-width:640px){
  .page{padding:16px 12px 28px}
  .masthead{padding:20px 16px 18px}
  .masthead h1{font-size:22px}
  .grid{grid-template-columns:1fr;gap:12px}
  .card{padding:16px}
  .facts{grid-template-columns:repeat(2,minmax(0,1fr))}
}
@media print{
  body{background:#fff;background-image:none}
  .page{max-width:none;padding:0}
  .glass,.panel{background:#fff;box-shadow:none;border:1px solid %s}
  .masthead{margin-bottom:12px}
  .card{page-break-inside:avoid;break-inside:avoid}
  a{color:inherit}
}
`, t.CSS(t.Bg), // 1 body bg
		t.CSS(t.Ink),                        // 2 body ink
		blend(t.Bg, t.Brand, 0.07).Hex(),    // 3 radial 1
		blend(t.Bg, t.InfoLine, 0.11).Hex(), // 4 radial 2
		blend(t.Bg, t.Brand, 0.04).Hex(),    // 5 radial 3
		t.CSS(t.Card),                       // 6 .glass bg
		t.CSS(t.Rim),                        // 7 glass rim
		t.CSS(t.Inner),                      // 8 glass inner
		t.CSS(t.Edge),                       // 9 glass edge
		t.CSS(t.Shade),                      // 10 contact
		t.CSS(t.Shade),                      // 11 shade
		t.CSS(t.Panel),                      // 12 .panel bg
		t.CSS(t.Brand),                      // 13 brand-mark bg
		t.CSS(t.Rim),                        // 14 brand-mark rim
		t.CSS(t.Brand),                      // 15 brand-mark edge
		t.CSS(t.BrandSoft),                  // 16 pill bg
		t.CSS(t.BrandStrong),                // 17 pill color
		t.CSS(t.Brand),                      // 18 pill border
		t.CSS(t.Secondary),                  // 19 sub
		t.CSS(t.Panel),                      // 20 stat bg
		t.CSS(t.Edge),                       // 21 stat border
		t.CSS(t.Secondary),                  // 22 stat-label
		t.CSS(t.Secondary),                  // 23 lead-meta
		t.CSS(t.Ink),                        // 24 contact
		t.CSS(t.Subtle),                     // 25 block h3
		t.CSS(t.Popover),                    // 26 message bg
		t.CSS(t.Edge),                       // 27 message border
		t.CSS(t.Subtle),                     // 28 fact dt
		t.CSS(t.Popover),                    // 29 chip bg
		t.CSS(t.Edge),                       // 30 chip border
		t.CSS(t.Secondary),                  // 31 chip color
		t.CSS(t.Subtle),                     // 32 pain-meta
		t.CSS(t.Secondary),                  // 33 muted
		t.CSS(t.Edge),                       // 34 card-foot border
		t.CSS(t.Secondary),                  // 35 card-foot color
		t.CSS(t.Subtle),                     // 36 card-foot code
		t.CSS(t.Secondary),                  // 37 empty
		t.CSS(t.Secondary),                  // 38 doc-foot
		t.CSS(t.Edge),                       // 39 print border
	)
}

// blend mixes a color over the theme background so the CSS uses flat hex
// values (older mail/print renderers drop rgb(r g b / a) syntax).
func blend(base, over color.RGBA, alpha float64) RGB {
	mix := func(a, b uint8) uint8 {
		return uint8(math.Round(alpha*float64(b) + (1-alpha)*float64(a)))
	}
	return RGB{mix(base.R, over.R), mix(base.G, over.G), mix(base.B, over.B)}
}
