package webmail

import (
	"net/url"
	"strconv"
	"strings"

	"golang.org/x/net/html"
)

// SanitizeResult is the sanitized HTML plus the number of remote images that
// were blocked by default.
type SanitizeResult struct {
	HTML          string
	BlockedImages int
}

// SanitizeOptions controls the only user-visible relaxation of the sanitizer.
type SanitizeOptions struct {
	// AllowRemoteImages keeps remote http(s) <img src> instead of replacing it
	// with data-blocked-src. It must only be set after an explicit user opt-in.
	AllowRemoteImages bool
	// RemoteImageProxy rewrites a validated remote image URL to the same-origin
	// BFF proxy. When set, remote images never reach the browser directly.
	RemoteImageProxy func(string) (string, bool)
}

// SanitizeHTML applies a strict allowlist to engine-provided email HTML.
//
// The engine returns untrusted HTML verbatim. The sanitizer removes scripts,
// event handlers, styles, frames, forms and unknown attributes; only http(s)
// and mailto links survive; remote images are blocked by default (their URL is
// preserved in data-blocked-src for an explicit user opt-in), and cid: images
// are rewritten to the BFF attachment proxy when a blob mapping exists.
func SanitizeHTML(src string, rewriteCID func(cid string) (string, bool), opts SanitizeOptions) SanitizeResult {
	if strings.TrimSpace(src) == "" {
		return SanitizeResult{}
	}
	doc, err := html.Parse(strings.NewReader(src))
	if err != nil {
		// Parse failures must never fall back to raw HTML.
		return SanitizeResult{}
	}
	body := findBody(doc)
	if body == nil {
		body = doc
	}
	s := &sanitizer{
		rewriteCID:        rewriteCID,
		allowRemoteImages: opts.AllowRemoteImages,
		remoteImageProxy:  opts.RemoteImageProxy,
	}
	var out strings.Builder
	for child := body.FirstChild; child != nil; child = child.NextSibling {
		s.walk(&out, child)
	}
	return SanitizeResult{HTML: out.String(), BlockedImages: s.blockedImages}
}

type sanitizer struct {
	rewriteCID        func(string) (string, bool)
	allowRemoteImages bool
	remoteImageProxy  func(string) (string, bool)
	blockedImages     int
}

var allowedTags = map[string]bool{
	"a": true, "abbr": true, "b": true, "blockquote": true, "br": true,
	"caption": true, "code": true, "col": true, "colgroup": true,
	"dd": true, "div": true, "dl": true, "dt": true, "em": true,
	"h1": true, "h2": true, "h3": true, "h4": true, "h5": true, "h6": true,
	"hr": true, "i": true, "img": true, "li": true, "ol": true, "p": true,
	"pre": true, "s": true, "small": true, "span": true, "strong": true,
	"sub": true, "sup": true, "table": true, "tbody": true, "td": true,
	"tfoot": true, "th": true, "thead": true, "tr": true, "u": true, "ul": true,
	"wbr": true,
}

// dropSubtree tags are removed together with their content. Unwrapping them
// would keep script/style source as visible text.
var dropSubtree = map[string]bool{
	"script": true, "style": true, "iframe": true, "frame": true, "frameset": true,
	"object": true, "embed": true, "applet": true, "param": true,
	"form": true, "input": true, "textarea": true, "select": true, "option": true,
	"button": true, "meta": true, "link": true, "base": true, "title": true,
	"head": true, "svg": true, "math": true, "video": true, "audio": true,
	"source": true, "track": true, "canvas": true, "template": true,
	"noscript": true,
}

var voidTags = map[string]bool{
	"area": true, "base": true, "br": true, "col": true, "embed": true,
	"hr": true, "img": true, "input": true, "link": true, "meta": true,
	"param": true, "source": true, "track": true, "wbr": true,
}

func findBody(n *html.Node) *html.Node {
	if n.Type == html.ElementNode && n.Data == "body" {
		return n
	}
	for child := n.FirstChild; child != nil; child = child.NextSibling {
		if found := findBody(child); found != nil {
			return found
		}
	}
	return nil
}

func (s *sanitizer) walk(out *strings.Builder, n *html.Node) {
	switch n.Type {
	case html.TextNode:
		out.WriteString(html.EscapeString(n.Data))
		return
	case html.ElementNode:
	default:
		return // comments, doctype, raw nodes
	}
	tag := strings.ToLower(n.Data)
	// Inline SVG is handled by the dedicated presentation-only sanitizer.
	if tag == "svg" && n.Namespace == "svg" {
		s.walkSVG(out, n)
		return
	}
	if dropSubtree[tag] {
		return
	}
	// Hidden 1x1 remote images are tracking pixels: drop them silently so they
	// neither render nor raise the "remote images blocked" banner.
	if tag == "img" && s.isHiddenTrackingPixel(n) {
		return
	}
	if !allowedTags[tag] {
		for child := n.FirstChild; child != nil; child = child.NextSibling {
			s.walk(out, child)
		}
		return
	}

	out.WriteString("<")
	out.WriteString(tag)
	hasHref := false
	for _, attr := range n.Attr {
		key := strings.ToLower(attr.Key)
		switch key {
		case "href":
			if tag != "a" {
				continue
			}
			if cleaned, ok := safeURL(attr.Val, true); ok {
				writeAttr(out, "href", cleaned)
				hasHref = true
			}
		case "src":
			if tag != "img" {
				continue
			}
			s.writeImageSrc(out, attr.Val)
		case "alt":
			if tag == "img" {
				writeAttr(out, "alt", clip(attr.Val, 500))
			}
		case "title":
			if tag == "a" || tag == "img" || tag == "abbr" {
				writeAttr(out, "title", clip(attr.Val, 500))
			}
		case "width", "height":
			if v := dimension(attr.Val); v != "" {
				writeAttr(out, key, v)
			}
		case "colspan", "rowspan":
			if tag == "td" || tag == "th" {
				if v := digits(attr.Val, 3); v != "" && v != "0" {
					writeAttr(out, key, v)
				}
			}
		case "align", "valign":
			if v := alignment(attr.Val, key == "valign"); v != "" {
				writeAttr(out, key, v)
			}
		case "border", "cellpadding", "cellspacing":
			if tag == "table" {
				if v := digits(attr.Val, 3); v != "" {
					writeAttr(out, key, v)
				}
			}
		case "bgcolor":
			if tag == "table" || tag == "td" || tag == "th" || tag == "tr" {
				if v := colorValue(attr.Val); v != "" {
					writeAttr(out, key, v)
				}
			}
		case "start":
			if tag == "ol" {
				if v := signedDigits(attr.Val); v != "" {
					writeAttr(out, key, v)
				}
			}
		case "type":
			if tag == "ol" || tag == "ul" {
				v := strings.ToLower(strings.TrimSpace(attr.Val))
				switch v {
				case "1", "a", "i":
					writeAttr(out, key, v)
				}
			}
		case "dir":
			switch strings.ToLower(strings.TrimSpace(attr.Val)) {
			case "ltr", "rtl", "auto":
				writeAttr(out, key, strings.ToLower(strings.TrimSpace(attr.Val)))
			}
		case "lang":
			if v := langValue(attr.Val); v != "" {
				writeAttr(out, key, v)
			}
		case "style":
			if v := sanitizeInlineStyle(attr.Val); v != "" {
				writeAttr(out, key, v)
			}
		case "class":
			if v := classValue(attr.Val); v != "" {
				writeAttr(out, key, v)
			}
		}
	}
	if tag == "a" && hasHref {
		writeAttr(out, "rel", "noopener noreferrer nofollow")
		writeAttr(out, "target", "_blank")
	}
	if tag == "img" {
		writeAttr(out, "loading", "lazy")
		writeAttr(out, "referrerpolicy", "no-referrer")
	}
	out.WriteString(">")
	if voidTags[tag] {
		return
	}
	for child := n.FirstChild; child != nil; child = child.NextSibling {
		s.walk(out, child)
	}
	out.WriteString("</")
	out.WriteString(tag)
	out.WriteString(">")
}

// isHiddenTrackingPixel reports whether an img is invisible (display/visibility
// hidden or a <=1px box) AND points at a remote URL. Such nodes are tracking
// beacons used by mail senders; they should not be shown in the blocked banner.
func (s *sanitizer) isHiddenTrackingPixel(n *html.Node) bool {
	var src string
	hidden := false
	tiny := false
	var width, height int
	hasW, hasH := false, false
	for _, attr := range n.Attr {
		key := strings.ToLower(attr.Key)
		switch key {
		case "src":
			src = strings.TrimSpace(attr.Val)
		case "style":
			clean := strings.ToLower(sanitizeInlineStyle(attr.Val))
			if strings.Contains(clean, "display: none") || strings.Contains(clean, "visibility: hidden") {
				hidden = true
			}
			if strings.Contains(clean, "width: 1px") || strings.Contains(clean, "width: 0px") ||
				strings.Contains(clean, "height: 1px") || strings.Contains(clean, "height: 0px") {
				tiny = true
			}
		case "width":
			if v, err := strconv.Atoi(strings.TrimSpace(strings.TrimSuffix(strings.ToLower(attr.Val), "px"))); err == nil {
				width, hasW = v, true
			}
		case "height":
			if v, err := strconv.Atoi(strings.TrimSpace(strings.TrimSuffix(strings.ToLower(attr.Val), "px"))); err == nil {
				height, hasH = v, true
			}
		}
	}
	lowerSrc := strings.ToLower(src)
	remote := strings.HasPrefix(lowerSrc, "http://") || strings.HasPrefix(lowerSrc, "https://")
	if !remote {
		return false
	}
	if hidden {
		return true
	}
	if hasW && hasH && width <= 1 && height <= 1 {
		return true
	}
	if tiny && ((hasW && width <= 1) || (hasH && height <= 1)) {
		return true
	}
	return false
}

func (s *sanitizer) writeImageSrc(out *strings.Builder, raw string) {
	value := strings.TrimSpace(raw)
	lower := strings.ToLower(value)
	if strings.HasPrefix(lower, "cid:") {
		if s.rewriteCID == nil {
			return
		}
		cid := normalizeCID(value[4:])
		if proxy, ok := s.rewriteCID(cid); ok && proxy != "" {
			writeAttr(out, "src", proxy)
		}
		return
	}
	// Remote (and relative/data) images are blocked by default. The original
	// URL is kept on a data attribute so the UI can offer an explicit load
	// affordance. Once the user opts in, only absolute http(s) images survive.
	if value == "" {
		return
	}
	if s.allowRemoteImages {
		if cleaned, ok := safeURL(value, false); ok {
			if s.remoteImageProxy != nil {
				if proxied, ok := s.remoteImageProxy(cleaned); ok && proxied != "" {
					writeAttr(out, "src", proxied)
					writeAttr(out, "referrerpolicy", "no-referrer")
					return
				}
			} else {
				// Fallback for callers that intentionally do not proxy (tests /
				// non-browser consumers). Production always supplies a proxy.
				writeAttr(out, "src", cleaned)
				writeAttr(out, "referrerpolicy", "no-referrer")
				return
			}
		}
	}
	s.blockedImages++
	writeAttr(out, "data-blocked-src", clip(value, 2000))
}

func writeAttr(out *strings.Builder, key, value string) {
	out.WriteString(" ")
	out.WriteString(key)
	out.WriteString(`="`)
	out.WriteString(html.EscapeString(value))
	out.WriteString(`"`)
}

func safeURL(raw string, allowMailto bool) (string, bool) {
	value := strings.TrimSpace(raw)
	if value == "" {
		return "", false
	}
	for _, r := range value {
		if r < 0x20 || r == 0x7f {
			return "", false
		}
	}
	if strings.HasPrefix(value, "#") {
		return value, true
	}
	parsed, err := url.Parse(value)
	if err != nil {
		return "", false
	}
	switch strings.ToLower(parsed.Scheme) {
	case "http", "https":
		return value, true
	case "mailto":
		if allowMailto {
			return value, true
		}
	}
	return "", false
}

func clip(value string, max int) string {
	value = strings.ReplaceAll(value, "\x00", "")
	runes := []rune(value)
	if len(runes) > max {
		return string(runes[:max])
	}
	return value
}

func dimension(value string) string {
	value = strings.TrimSpace(value)
	if value == "" || len(value) > 6 {
		return ""
	}
	numeric := 0
	for _, r := range value {
		if r >= '0' && r <= '9' {
			numeric++
			continue
		}
		if r != '%' {
			return ""
		}
	}
	if numeric == 0 {
		return ""
	}
	return value
}

func digits(value string, max int) string {
	value = strings.TrimSpace(value)
	if value == "" || len(value) > max {
		return ""
	}
	for _, r := range value {
		if r < '0' || r > '9' {
			return ""
		}
	}
	return value
}

func signedDigits(value string) string {
	value = strings.TrimSpace(value)
	if value == "" || len(value) > 8 {
		return ""
	}
	if value[0] == '-' {
		value = value[1:]
	}
	if value == "" {
		return ""
	}
	for _, r := range value {
		if r < '0' || r > '9' {
			return ""
		}
	}
	return value
}

func alignment(value string, vertical bool) string {
	v := strings.ToLower(strings.TrimSpace(value))
	if vertical {
		switch v {
		case "top", "middle", "bottom", "baseline":
			return v
		}
		return ""
	}
	switch v {
	case "left", "right", "center", "justify":
		return v
	}
	return ""
}

func colorValue(value string) string {
	v := strings.TrimSpace(value)
	if v == "" || len(v) > 24 {
		return ""
	}
	v = strings.TrimPrefix(v, "#")
	if v == "" {
		return ""
	}
	for _, r := range v {
		if (r >= '0' && r <= '9') || (r >= 'a' && r <= 'f') || (r >= 'A' && r <= 'F') {
			continue
		}
		return ""
	}
	if len(v) != 3 && len(v) != 6 && len(v) != 8 {
		return ""
	}
	return "#" + v
}

func langValue(value string) string {
	v := strings.ToLower(strings.TrimSpace(value))
	if v == "" || len(v) > 32 {
		return ""
	}
	for _, r := range v {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
			continue
		}
		return ""
	}
	return v
}

func classValue(value string) string {
	fields := strings.Fields(value)
	out := make([]string, 0, len(fields))
	for _, field := range fields {
		if len(field) > 64 {
			continue
		}
		ok := true
		for _, r := range field {
			if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' {
				continue
			}
			ok = false
			break
		}
		if ok {
			out = append(out, field)
		}
	}
	result := strings.Join(out, " ")
	if len(result) > 200 {
		result = result[:200]
	}
	return result
}
