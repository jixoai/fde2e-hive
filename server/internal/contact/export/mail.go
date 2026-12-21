package export

import (
	"fmt"
	"html"
	"strings"
	"time"
)

// MailFormHTML renders the subscription notification for a new form lead as an
// email-safe HTML document in the same solid-glass language as the exported
// documents: tables and inline styles only (email clients drop stylesheets and
// CSS variables), system CJK font stack, 640px content column, no external
// resources. Every field is escaped with html.EscapeString.
//
// The caller keeps sending the plain-text body alongside this HTML
// (multipart/alternative) so text-only clients keep the legacy contract.
func MailFormHTML(lead Lead, now time.Time) string {
	t := Light
	if now.IsZero() {
		now = time.Now()
	}
	pal := t.TonePalette(StatusTone(lead.Status))

	kindCol, kindBg := t.BrandStrong, t.BrandSoft
	if lead.Kind != KindPersonal {
		kindCol, kindBg = t.Info, t.InfoSoft
	}

	var b strings.Builder
	b.Grow(6 << 10)
	b.WriteString("<!doctype html>\n<html lang=\"zh-CN\">\n<head>\n<meta charset=\"utf-8\">\n")
	b.WriteString("<meta name=\"viewport\" content=\"width=device-width, initial-scale=1\">\n")
	b.WriteString("<meta name=\"color-scheme\" content=\"light\">\n")
	fmt.Fprintf(&b, "<title>%s</title>\n</head>\n", html.EscapeString(formMailSubject(lead)))
	fmt.Fprintf(&b, "<body style=\"margin:0;padding:0;background-color:%s;\">\n", t.CSS(t.Bg))
	b.WriteString("<table role=\"presentation\" width=\"100%\" cellpadding=\"0\" cellspacing=\"0\" border=\"0\" style=\"background-color:" + t.CSS(t.Bg) + ";\">\n")
	b.WriteString("<tr><td align=\"center\" style=\"padding:24px 12px;\">\n")

	// Content column.
	b.WriteString("<table role=\"presentation\" width=\"640\" cellpadding=\"0\" cellspacing=\"0\" border=\"0\" style=\"width:100%;max-width:640px;background-color:" + t.CSS(t.Card) + ";border:1px solid " + t.CSS(t.Edge) + ";border-top:3px solid " + t.CSS(t.Brand) + ";border-radius:14px;\">\n")

	// Brand row.
	b.WriteString("<tr><td style=\"padding:20px 24px 0 24px;\">\n")
	b.WriteString("  <table role=\"presentation\" width=\"100%\" cellpadding=\"0\" cellspacing=\"0\" border=\"0\"><tr>\n")
	fmt.Fprintf(&b, "    <td style=\"font-family:%s;font-size:16px;font-weight:700;color:%s;\"><span style=\"display:inline-block;width:26px;height:26px;line-height:26px;text-align:center;border-radius:8px;background-color:%s;color:%s;font-weight:700;\">F</span>&nbsp; FDE2E™ Hive</td>\n",
		fontStack(), t.CSS(t.Ink), t.CSS(t.Brand), t.CSS(t.BrandInk))
	fmt.Fprintf(&b, "    <td align=\"right\" style=\"font-family:%s;font-size:12px;color:%s;\">联系中台 · %s</td>\n",
		fontStack(), t.CSS(t.Subtle), html.EscapeString(GeneratedAt(now)))
	b.WriteString("  </tr></table>\n")
	b.WriteString("</td></tr>\n")

	// Title + badges.
	b.WriteString("<tr><td style=\"padding:16px 24px 0 24px;\">\n")
	fmt.Fprintf(&b, "  <span style=\"display:inline-block;padding:2px 10px;border-radius:999px;font-family:%s;font-size:12px;font-weight:600;color:%s;background-color:%s;border:1px solid %s;\">%s</span>&nbsp;\n",
		fontStack(), t.CSS(kindCol), t.CSS(kindBg), t.CSS(t.Brand), html.EscapeString(KindLabel(lead.Kind)))
	fmt.Fprintf(&b, "  <span style=\"display:inline-block;padding:2px 10px;border-radius:999px;font-family:%s;font-size:12px;font-weight:600;color:%s;background-color:%s;border:1px solid %s;\">%s</span>\n",
		fontStack(), pal.Fg.Hex(), pal.Bg.Hex(), pal.Line.Hex(), html.EscapeString(StatusLabel(lead.Status)))
	fmt.Fprintf(&b, "  <h1 style=\"margin:12px 0 4px 0;font-family:%s;font-size:22px;line-height:1.35;font-weight:700;color:%s;\">%s</h1>\n",
		fontStack(), t.CSS(t.Ink), html.EscapeString(lead.Name))
	fmt.Fprintf(&b, "  <p style=\"margin:0;font-family:%s;font-size:13px;color:%s;\">%s</p>\n",
		fontStack(), t.CSS(t.Secondary), html.EscapeString(formMailMeta(lead)))
	b.WriteString("</td></tr>\n")

	// Message well.
	if lead.Message != "" {
		label := "留言"
		if lead.Kind != KindPersonal {
			label = "诊断摘要"
		}
		b.WriteString("<tr><td style=\"padding:16px 24px 0 24px;\">\n")
		fmt.Fprintf(&b, "  <table role=\"presentation\" width=\"100%%\" cellpadding=\"0\" cellspacing=\"0\" border=\"0\" style=\"background-color:%s;border:1px solid %s;border-radius:10px;\"><tr><td style=\"padding:12px 14px;\">\n",
			t.CSS(t.Popover), t.CSS(t.Edge))
		fmt.Fprintf(&b, "    <div style=\"font-family:%s;font-size:11px;font-weight:600;letter-spacing:.06em;color:%s;\">%s</div>\n",
			fontStack(), t.CSS(t.Subtle), label)
		fmt.Fprintf(&b, "    <div style=\"margin-top:6px;font-family:%s;font-size:14px;line-height:1.7;color:%s;white-space:pre-wrap;word-break:break-word;\">%s</div>\n",
			fontStack(), t.CSS(t.Ink), html.EscapeString(lead.Message))
		b.WriteString("  </td></tr></table>\n</td></tr>\n")
	}

	// Facts.
	facts := make([][2]string, 0, 6)
	if lead.Scale != "" {
		facts = append(facts, [2]string{"规模", lead.Scale})
	}
	if lead.ContactName != "" && lead.ContactName != lead.Name {
		facts = append(facts, [2]string{"联系人", lead.ContactName})
	}
	facts = append(facts, [2]string{"联系方式", orDash(lead.Contact)})
	facts = append(facts, [2]string{"来源", SourceLabel(lead.Source)})
	facts = append(facts, [2]string{"提交时间", FormatTime(lead.CreatedAt)})
	if len(facts) > 0 {
		b.WriteString("<tr><td style=\"padding:16px 24px 0 24px;\">\n")
		b.WriteString("  <table role=\"presentation\" width=\"100%\" cellpadding=\"0\" cellspacing=\"0\" border=\"0\">\n")
		for i, fact := range facts {
			if i%2 == 0 {
				b.WriteString("  <tr>\n")
			}
			fmt.Fprintf(&b, "    <td width=\"50%%\" valign=\"top\" style=\"padding:6px 0;font-family:%s;font-size:13px;color:%s;\"><span style=\"font-size:11px;color:%s;\">%s</span><br><b style=\"color:%s;\">%s</b></td>\n",
				fontStack(), t.CSS(t.Secondary), t.CSS(t.Subtle), html.EscapeString(fact[0]), t.CSS(t.Ink), html.EscapeString(fact[1]))
			if i%2 == 1 || i == len(facts)-1 {
				b.WriteString("  </tr>\n")
			}
		}
		b.WriteString("  </table>\n</td></tr>\n")
	}

	if len(lead.Topics) > 0 {
		writeMailChips(&b, t, "关注话题", lead.Topics)
	}

	if lead.Kind == KindPersonal {
		entries := lead.ProfileEntries()
		if len(entries) > 0 {
			chips := make([]string, 0, len(entries))
			for _, e := range entries {
				chips = append(chips, e[0]+" · "+e[1])
			}
			writeMailChips(&b, t, "画像", chips)
		}
	} else {
		if len(lead.Depts) > 0 {
			chips := make([]string, 0, len(lead.Depts))
			for _, d := range lead.Depts {
				label := d.Name
				if d.HasHeadcount() {
					label += " · " + d.Headcount + " 人"
				}
				chips = append(chips, label)
			}
			writeMailChips(&b, t, "部门结构", chips)
		}
		if len(lead.Pains) > 0 {
			b.WriteString("<tr><td style=\"padding:16px 24px 0 24px;\">\n")
			fmt.Fprintf(&b, "  <div style=\"font-family:%s;font-size:11px;font-weight:600;letter-spacing:.06em;color:%s;\">繁琐任务</div>\n",
				fontStack(), t.CSS(t.Subtle))
			fmt.Fprintf(&b, "  <div style=\"margin-top:6px;font-family:%s;font-size:13.5px;line-height:1.7;color:%s;\">\n", fontStack(), t.CSS(t.Ink))
			for _, p := range lead.Pains {
				line := "• " + p.Task
				if p.Freq != "" {
					line += " · 频率 " + p.Freq
				}
				if p.Hours != "" {
					line += " · 耗时 " + p.Hours
				}
				if p.Note != "" {
					line += " · " + p.Note
				}
				fmt.Fprintf(&b, "    <div>%s</div>\n", html.EscapeString(line))
			}
			b.WriteString("  </div>\n</td></tr>\n")
		}
		for _, kv := range [][2]string{{"必须人审", lead.HumanReview}, {"期望", lead.Expectation}} {
			if strings.TrimSpace(kv[1]) == "" {
				continue
			}
			b.WriteString("<tr><td style=\"padding:16px 24px 0 24px;\">\n")
			fmt.Fprintf(&b, "  <div style=\"font-family:%s;font-size:11px;font-weight:600;letter-spacing:.06em;color:%s;\">%s</div>\n",
				fontStack(), t.CSS(t.Subtle), html.EscapeString(kv[0]))
			fmt.Fprintf(&b, "  <div style=\"margin-top:6px;padding:10px 12px;background-color:%s;border:1px solid %s;border-radius:10px;font-family:%s;font-size:13.5px;line-height:1.7;color:%s;white-space:pre-wrap;word-break:break-word;\">%s</div>\n",
				t.CSS(t.Popover), t.CSS(t.Edge), fontStack(), t.CSS(t.Ink), html.EscapeString(kv[1]))
			b.WriteString("</td></tr>\n")
		}
	}

	// Footer.
	b.WriteString("<tr><td style=\"padding:20px 24px 22px 24px;\">\n")
	fmt.Fprintf(&b, "  <div style=\"border-top:1px solid %s;padding-top:12px;font-family:%s;font-size:12px;line-height:1.6;color:%s;\">此邮件由 FDE2E Hive 联系中台自动发送（提交号 <span style=\"font-family:ui-monospace,Menlo,monospace;\">%s</span>）。请勿直接回复；如需查看或流转状态，请登录 Hive 联系线索控制台。</div>\n",
		t.CSS(t.Edge), fontStack(), t.CSS(t.Subtle), html.EscapeString(lead.ID))
	b.WriteString("</td></tr>\n")

	b.WriteString("</table>\n")
	fmt.Fprintf(&b, "<p style=\"margin:12px 0 0 0;font-family:%s;font-size:11px;color:%s;\">FDE2E Hive · 联系线索汇总 · %s</p>\n",
		fontStack(), t.CSS(t.Subtle), html.EscapeString(GeneratedAt(now)))
	b.WriteString("</td></tr>\n</table>\n</body>\n</html>\n")
	return b.String()
}

// MailForwardHTML renders an inbound contact@ message forwarded to subscribers
// in the same email-safe solid-glass frame. The original message body is
// escaped and shown in a popover well (HTML source is never injected).
func MailForwardHTML(fromName, fromEmail, subject, received, body, mailbox string, now time.Time) string {
	t := Light
	if now.IsZero() {
		now = time.Now()
	}
	if strings.TrimSpace(fromName) == "" {
		fromName = "未知发件人"
	}
	if strings.TrimSpace(subject) == "" {
		subject = "（无主题）"
	}
	var b strings.Builder
	b.Grow(5 << 10)
	b.WriteString("<!doctype html>\n<html lang=\"zh-CN\">\n<head>\n<meta charset=\"utf-8\">\n")
	b.WriteString("<meta name=\"viewport\" content=\"width=device-width, initial-scale=1\">\n")
	b.WriteString("<meta name=\"color-scheme\" content=\"light\">\n")
	fmt.Fprintf(&b, "<title>%s</title>\n</head>\n", html.EscapeString("[转发] "+subject))
	fmt.Fprintf(&b, "<body style=\"margin:0;padding:0;background-color:%s;\">\n", t.CSS(t.Bg))
	b.WriteString("<table role=\"presentation\" width=\"100%\" cellpadding=\"0\" cellspacing=\"0\" border=\"0\" style=\"background-color:" + t.CSS(t.Bg) + ";\">\n")
	b.WriteString("<tr><td align=\"center\" style=\"padding:24px 12px;\">\n")
	b.WriteString("<table role=\"presentation\" width=\"640\" cellpadding=\"0\" cellspacing=\"0\" border=\"0\" style=\"width:100%;max-width:640px;background-color:" + t.CSS(t.Card) + ";border:1px solid " + t.CSS(t.Edge) + ";border-top:3px solid " + t.CSS(t.Brand) + ";border-radius:14px;\">\n")

	b.WriteString("<tr><td style=\"padding:20px 24px 0 24px;\">\n")
	b.WriteString("  <table role=\"presentation\" width=\"100%\" cellpadding=\"0\" cellspacing=\"0\" border=\"0\"><tr>\n")
	fmt.Fprintf(&b, "    <td style=\"font-family:%s;font-size:16px;font-weight:700;color:%s;\"><span style=\"display:inline-block;width:26px;height:26px;line-height:26px;text-align:center;border-radius:8px;background-color:%s;color:%s;font-weight:700;\">F</span>&nbsp; FDE2E™ Hive</td>\n",
		fontStack(), t.CSS(t.Ink), t.CSS(t.Brand), t.CSS(t.BrandInk))
	fmt.Fprintf(&b, "    <td align=\"right\" style=\"font-family:%s;font-size:12px;color:%s;\">外部来信转发 · %s</td>\n",
		fontStack(), t.CSS(t.Subtle), html.EscapeString(GeneratedAt(now)))
	b.WriteString("  </tr></table>\n</td></tr>\n")

	b.WriteString("<tr><td style=\"padding:14px 24px 0 24px;\">\n")
	fmt.Fprintf(&b, "  <span style=\"display:inline-block;padding:2px 10px;border-radius:999px;font-family:%s;font-size:12px;font-weight:600;color:%s;background-color:%s;border:1px solid %s;\">邮件来信</span>\n",
		fontStack(), t.CSS(t.Info), t.CSS(t.InfoSoft), t.CSS(t.InfoLine))
	fmt.Fprintf(&b, "  <h1 style=\"margin:12px 0 4px 0;font-family:%s;font-size:20px;line-height:1.4;font-weight:700;color:%s;word-break:break-word;\">%s</h1>\n",
		fontStack(), t.CSS(t.Ink), html.EscapeString(subject))
	fmt.Fprintf(&b, "  <p style=\"margin:0;font-family:%s;font-size:13px;color:%s;\">来自 %s &lt;%s&gt; · 发往 %s</p>\n",
		fontStack(), t.CSS(t.Secondary), html.EscapeString(fromName), html.EscapeString(fromEmail), html.EscapeString(mailbox))
	fmt.Fprintf(&b, "  <p style=\"margin:4px 0 0 0;font-family:%s;font-size:12px;color:%s;\">收到时间 %s</p>\n",
		fontStack(), t.CSS(t.Subtle), html.EscapeString(received))
	b.WriteString("</td></tr>\n")

	b.WriteString("<tr><td style=\"padding:16px 24px 22px 24px;\">\n")
	fmt.Fprintf(&b, "  <div style=\"padding:12px 14px;background-color:%s;border:1px solid %s;border-radius:10px;font-family:%s;font-size:14px;line-height:1.7;color:%s;white-space:pre-wrap;word-break:break-word;\">%s</div>\n",
		t.CSS(t.Popover), t.CSS(t.Edge), fontStack(), t.CSS(t.Ink), html.EscapeString(body))
	fmt.Fprintf(&b, "  <div style=\"margin-top:12px;font-family:%s;font-size:12px;line-height:1.6;color:%s;\">这是一封发往 contact 邮箱的外部来信（自动转发）。附件一期不转发。回复请直接联系原发件人。</div>\n",
		fontStack(), t.CSS(t.Subtle))
	b.WriteString("</td></tr>\n")

	b.WriteString("</table>\n")
	fmt.Fprintf(&b, "<p style=\"margin:12px 0 0 0;font-family:%s;font-size:11px;color:%s;\">FDE2E Hive · 联系中台 · %s</p>\n",
		fontStack(), t.CSS(t.Subtle), html.EscapeString(GeneratedAt(now)))
	b.WriteString("</td></tr>\n</table>\n</body>\n</html>\n")
	return b.String()
}

func writeMailChips(b *strings.Builder, t Theme, label string, chips []string) {
	if len(chips) == 0 {
		return
	}
	b.WriteString("<tr><td style=\"padding:16px 24px 0 24px;\">\n")
	fmt.Fprintf(b, "  <div style=\"font-family:%s;font-size:11px;font-weight:600;letter-spacing:.06em;color:%s;\">%s</div>\n",
		fontStack(), t.CSS(t.Subtle), html.EscapeString(label))
	fmt.Fprintf(b, "  <div style=\"margin-top:6px;font-family:%s;font-size:12px;line-height:1.5;\">\n", fontStack())
	for i, chip := range chips {
		if i > 0 {
			b.WriteString("    &nbsp;")
		}
		fmt.Fprintf(b, "<span style=\"display:inline-block;padding:3px 9px;margin:2px 0;border-radius:8px;background-color:%s;border:1px solid %s;color:%s;\">%s</span>\n",
			t.CSS(t.Popover), t.CSS(t.Edge), t.CSS(t.Secondary), html.EscapeString(chip))
	}
	b.WriteString("  </div>\n</td></tr>\n")
}

func fontStack() string {
	return "'PingFang SC','Hiragino Sans GB','Microsoft YaHei UI','Microsoft YaHei',system-ui,-apple-system,sans-serif"
}

func formMailSubject(lead Lead) string {
	return "[联系表单] " + KindLabel(lead.Kind) + " · " + lead.Name
}

func formMailMeta(lead Lead) string {
	parts := []string{}
	if lead.Industry != "" {
		parts = append(parts, lead.Industry)
	}
	if lead.Scale != "" {
		parts = append(parts, lead.Scale)
	}
	parts = append(parts, SourceLabel(lead.Source), FormatTime(lead.CreatedAt))
	return strings.Join(parts, "  ·  ")
}
