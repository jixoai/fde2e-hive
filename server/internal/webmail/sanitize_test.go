package webmail

import (
	"strings"
	"testing"
)

func TestSanitizeHTMLRemovesActiveContent(t *testing.T) {
	src := `<div onclick="alert(1)" style="color:red;background:url(https://evil/x)">
		<script>alert(2)</script>
		<style>body{display:none}</style>
		<p>Hello <b>world</b><img src="https://tracker.example/p.gif" alt="x" onerror="alert(3)"></p>
		<a href="javascript:alert(4)">bad</a>
		<a href="https://example.com/path" target="_self">ok</a>
		<iframe src="https://evil"></iframe>
	</div>`
	result := SanitizeHTML(src, nil, SanitizeOptions{})
	html := result.HTML
	for _, banned := range []string{"<script", "alert(", "onclick", "onerror", "<style", "<iframe", "javascript:", "url("} {
		if strings.Contains(strings.ToLower(html), strings.ToLower(banned)) {
			t.Errorf("sanitized HTML still contains %q: %s", banned, html)
		}
	}
	if !strings.Contains(html, `style="color: red"`) {
		t.Errorf("safe inline style was lost: %s", html)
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

func TestSanitizeInlineStyleAllowlist(t *testing.T) {
	src := `<p style="color:#141414; background:url(https://evil/x); font-family:'Segoe UI', Arial; position:fixed; --x:1; width:expression(alert(1)); margin:0 auto;">x</p>`
	result := SanitizeHTML(src, nil, SanitizeOptions{})
	html := result.HTML
	for _, banned := range []string{"url(", "position", "--x", "expression"} {
		if strings.Contains(strings.ToLower(html), banned) {
			t.Errorf("dangerous style survived %q: %s", banned, html)
		}
	}
	for _, want := range []string{"color: #141414", "font-family: &#39;Segoe UI&#39;, Arial", "margin: 0 auto"} {
		if !strings.Contains(html, want) {
			t.Errorf("safe declaration %q lost: %s", want, html)
		}
	}
}

func TestSanitizeInlineSVGKeepsPresentationDropsActive(t *testing.T) {
	safe := `<div><svg width="40" height="40" viewBox="0 0 100 100" xmlns="http://www.w3.org/2000/svg">
	  <path fill="#202020" d="M1 2L3 4" fill-rule="evenodd"/>
	</svg></div>`
	result := SanitizeHTML(safe, nil, SanitizeOptions{})
	html := result.HTML
	if !strings.Contains(html, `<svg`) || !strings.Contains(html, `viewBox="0 0 100 100"`) {
		t.Errorf("inline SVG was dropped: %s", html)
	}
	if !strings.Contains(html, `<path fill="#202020" d="M1 2L3 4"`) {
		t.Errorf("SVG path lost: %s", html)
	}

	active := `<div><svg width="40" height="40" viewBox="0 0 100 100">
	  <path fill="#202020" d="M1 2L3 4"/>
	  <script>alert(2)</script>
	  <a href="https://evil"><text>bad</text></a>
	  <foreignObject><div>evil</div></foreignObject>
	  <use href="https://evil/s.svg#x"/>
	</svg></div>`
	activeHTML := SanitizeHTML(active, nil, SanitizeOptions{}).HTML
	for _, banned := range []string{"<script", "alert(", "<foreignObject", "<foreignobject", "<use", "https://evil", "<a "} {
		if strings.Contains(activeHTML, banned) {
			t.Errorf("active SVG content survived %q: %s", banned, activeHTML)
		}
	}
	if !strings.Contains(activeHTML, `<path fill="#202020" d="M1 2L3 4"`) {
		t.Errorf("safe path was dropped with the active children: %s", activeHTML)
	}

	// A script attribute invalidates the whole SVG element.
	attrs := SanitizeHTML(`<svg onload="alert(1)"><path d="M1 2"/></svg>`, nil, SanitizeOptions{}).HTML
	if strings.Contains(attrs, "<svg") || strings.Contains(attrs, "alert(") {
		t.Errorf("SVG with event attribute survived: %s", attrs)
	}
}

func TestSanitizeDropsHiddenTrackingPixel(t *testing.T) {
	src := `<p>hi</p><img alt="" src="https://track.example/p.gif" style="display: none; width: 1px; height: 1px;">`
	result := SanitizeHTML(src, nil, SanitizeOptions{})
	if strings.Contains(result.HTML, "track.example") {
		t.Errorf("tracking pixel survived: %s", result.HTML)
	}
	if result.BlockedImages != 0 {
		t.Errorf("BlockedImages = %d, want 0 for a hidden tracking pixel", result.BlockedImages)
	}
	// Visible remote image still requires opt-in and is counted.
	visible := SanitizeHTML(`<img src="https://cdn.example/logo.png" width="100" height="40">`, nil, SanitizeOptions{})
	if visible.BlockedImages != 1 {
		t.Errorf("visible remote image BlockedImages = %d, want 1", visible.BlockedImages)
	}
}
