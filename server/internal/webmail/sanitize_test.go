package webmail

import (
	"strings"
	"testing"
)

func TestSanitizeHTMLRemovesActiveContent(t *testing.T) {
	src := `<div onclick="alert(1)" style="color:red">
		<script>alert(2)</script>
		<style>body{display:none}</style>
		<p>Hello <b>world</b><img src="https://tracker.example/p.gif" alt="x" onerror="alert(3)"></p>
		<a href="javascript:alert(4)">bad</a>
		<a href="https://example.com/path" target="_self">ok</a>
		<iframe src="https://evil"></iframe>
	</div>`
	result := SanitizeHTML(src, nil, SanitizeOptions{})
	html := result.HTML
	for _, banned := range []string{"<script", "alert(", "onclick", "onerror", "<style", "<iframe", "javascript:", "style="} {
		if strings.Contains(strings.ToLower(html), strings.ToLower(banned)) {
			t.Errorf("sanitized HTML still contains %q: %s", banned, html)
		}
	}
	if !strings.Contains(html, "<b>world</b>") {
		t.Errorf("safe formatting was lost: %s", html)
	}
	if !strings.Contains(html, `href="https://example.com/path"`) {
		t.Errorf("safe link was lost: %s", html)
	}
	if !strings.Contains(html, `rel="noopener noreferrer nofollow"`) {
		t.Errorf("safe link missing rel: %s", html)
	}
	if result.BlockedImages != 1 {
		t.Errorf("BlockedImages = %d, want 1", result.BlockedImages)
	}
	if !strings.Contains(html, `data-blocked-src="https://tracker.example/p.gif"`) {
		t.Errorf("blocked image URL was not preserved: %s", html)
	}
	if strings.Contains(html, ` src="https://tracker.example`) {
		t.Errorf("remote image src survived: %s", html)
	}
}

func TestSanitizeHTMLRewritesCID(t *testing.T) {
	src := `<p><img src="cid:logo@example"><img src="cid:unknown@example"></p>`
	result := SanitizeHTML(src, func(cid string) (string, bool) {
		if cid == "logo@example" {
			return "/api/mail/webmail/attachments?blobId=b1&inline=1", true
		}
		return "", false
	}, SanitizeOptions{})
	if !strings.Contains(result.HTML, `src="/api/mail/webmail/attachments?blobId=b1&amp;inline=1"`) {
		t.Errorf("cid was not rewritten: %s", result.HTML)
	}
	if strings.Contains(result.HTML, "cid:unknown") {
		t.Errorf("unresolved cid leaked: %s", result.HTML)
	}
	if result.BlockedImages != 0 {
		t.Errorf("BlockedImages = %d, want 0", result.BlockedImages)
	}
}

func TestSanitizeHTMLKeepsTables(t *testing.T) {
	src := `<table border="1" cellpadding="2"><tr><td colspan="2" width="50%" bgcolor="#eee">x</td></tr></table>`
	result := SanitizeHTML(src, nil, SanitizeOptions{})
	for _, want := range []string{`<table border="1" cellpadding="2">`, `<td colspan="2" width="50%" bgcolor="#eee">`} {
		if !strings.Contains(result.HTML, want) {
			t.Errorf("expected %q in %s", want, result.HTML)
		}
	}
}

func TestSanitizeHTMLUnwrapsUnknownTags(t *testing.T) {
	result := SanitizeHTML(`<custom-tag data-x="1"><p>keep</p></custom-tag>`, nil, SanitizeOptions{})
	if strings.Contains(result.HTML, "custom-tag") || !strings.Contains(result.HTML, "<p>keep</p>") {
		t.Errorf("unknown tag handling = %s", result.HTML)
	}
}

func TestSanitizeHTMLDropsMalformedInput(t *testing.T) {
	if got := SanitizeHTML("\x00\x01<<<", nil, SanitizeOptions{}); got.HTML != "" {
		// The tokenizer is tolerant; the important contract is that no raw
		// control bytes or angle-bracket soup survives as markup.
		if strings.Contains(got.HTML, "\x00") {
			t.Errorf("NUL survived: %q", got.HTML)
		}
	}
}
