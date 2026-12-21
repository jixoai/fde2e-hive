package webmail

import (
	"strings"

	"golang.org/x/net/html"
)

// allowedSVGTags is the presentation-only SVG subset allowed inside email
// bodies. Scripts, external resources, animation and <foreignObject> are not
// in this set; they are dropped as whole subtrees.
var allowedSVGTags = map[string]bool{
	"svg": true, "g": true, "path": true, "circle": true, "ellipse": true,
	"rect": true, "line": true, "polyline": true, "polygon": true,
	"defs": true, "lineargradient": true, "radialgradient": true, "stop": true,
	"clippath": true, "mask": true, "symbol": true,
	"title": true, "desc": true, "text": true, "tspan": true,
}

// svgDropSubtree are SVG elements removed together with their content.
var svgDropSubtree = map[string]bool{
	"script": true, "style": true, "foreignobject": true, "image": true,
	"use": true, "a": true, "animate": true, "animatemotion": true,
	"animatetransform": true, "set": true, "filter": true, "pattern": true,
	"switch": true, "marker": true, "iframe": true, "video": true,
	"audio": true, "canvas": true, "embed": true, "object": true,
}

// svgVoidTags are the self-closing SVG elements (HTML serialization).
var svgVoidTags = map[string]bool{
	"path": true, "circle": true, "ellipse": true, "rect": true,
	"line": true, "polyline": true, "polygon": true, "stop": true,
}

var allowedSVGAttrs = map[string]bool{
	"width": true, "height": true, "viewbox": true, "xmlns": true,
	"preserveaspectratio": true, "fill": true, "fill-rule": true,
	"fill-opacity": true, "clip-rule": true, "clip-path": true,
	"stroke": true, "stroke-width": true, "stroke-linecap": true,
	"stroke-linejoin": true, "stroke-opacity": true, "stroke-dasharray": true,
	"stroke-dashoffset": true, "stroke-miterlimit": true,
	"transform": true, "opacity": true, "display": true, "visibility": true,
	"d": true, "cx": true, "cy": true, "r": true, "rx": true, "ry": true,
	"x": true, "y": true, "x1": true, "y1": true, "x2": true, "y2": true,
	"points": true, "offset": true, "stop-color": true, "stop-opacity": true,
	"gradientunits": true, "gradienttransform": true, "spreadmethod": true,
	"fx": true, "fy": true, "fr": true, "id": true, "role": true,
	"aria-label": true, "aria-hidden": true, "focusable": true,
	"clipunits": true, "maskunits": true, "maskcontentunits": true,
	"text-anchor": true, "dominant-baseline": true, "font-size": true,
	"font-weight": true, "font-family": true, "letter-spacing": true,
	"style": true,
}

// svgURLRefOnly matches the only allowed url() form in SVG attributes: a local
// fragment reference such as url(#clip0). Anything that could load an external
// resource is rejected.
func svgURIValueSafe(value string, allowURLRef bool) bool {
	lower := strings.ToLower(strings.TrimSpace(value))
	if lower == "" {
		return false
	}
	for _, r := range value {
		if r < 0x20 || r == 0x7f || r == '<' || r == '>' || r == '\\' || r == '"' || r == '\'' {
			return false
		}
	}
	for _, banned := range []string{"javascript:", "data:", "http:", "https:", "//"} {
		if strings.Contains(lower, banned) {
			return false
		}
	}
	if strings.Contains(lower, "url(") {
		if !allowURLRef {
			return false
		}
		// Only url(#fragment) is accepted; converted back to lowercase check.
		idx := strings.Index(lower, "url(")
		rest := lower[idx+4:]
		if !strings.HasPrefix(rest, "#") {
			return false
		}
		closeIdx := strings.Index(rest, ")")
		if closeIdx <= 1 {
			return false
		}
		fragment := rest[1:closeIdx]
		for _, r := range fragment {
			if !((r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' || r == '_' || r == ':') {
				return false
			}
		}
		// Reject any second url() in the same value.
		if strings.Contains(rest[closeIdx:], "url(") {
			return false
		}
		return true
	}
	return true
}

func (s *sanitizer) walkSVG(out *strings.Builder, n *html.Node) {
	if n.Type != html.ElementNode {
		return
	}
	rawTag := n.Data
	tag := strings.ToLower(rawTag)
	if svgDropSubtree[tag] || !allowedSVGTags[tag] {
		return
	}
	// Reject any element carrying event-handler attributes; SVG is rendered in
	// the sandboxed iframe, but a script attribute has no legitimate place here.
	for _, attr := range n.Attr {
		key := strings.ToLower(attr.Key)
		if strings.HasPrefix(key, "on") {
			return
		}
	}
	out.WriteString("<")
	out.WriteString(rawTag)
	for _, attr := range n.Attr {
		key := strings.ToLower(attr.Key)
		if strings.HasPrefix(key, "on") || !allowedSVGAttrs[key] {
			continue
		}
		value := attr.Val
		if key == "style" {
			if cleaned := sanitizeInlineStyle(value); cleaned != "" {
				writeAttr(out, attr.Key, cleaned)
			}
			continue
		}
		// Every other attribute is a presentation/geometry value; url() may only
		// reference a local definition id.
		if !svgURIValueSafe(value, key == "fill" || key == "stroke" || key == "clip-path") {
			continue
		}
		if len(value) > 4000 {
			continue
		}
		writeAttr(out, attr.Key, value)
	}
	if svgVoidTags[tag] {
		out.WriteString("/>")
		return
	}
	out.WriteString(">")
	for child := n.FirstChild; child != nil; child = child.NextSibling {
		switch child.Type {
		case html.TextNode:
			// SVG <text>/<title> content is escaped text only.
			if tag == "text" || tag == "tspan" || tag == "title" || tag == "desc" {
				out.WriteString(html.EscapeString(child.Data))
			}
		case html.ElementNode:
			s.walkSVG(out, child)
		}
	}
	out.WriteString("</")
	out.WriteString(rawTag)
	out.WriteString(">")
}
