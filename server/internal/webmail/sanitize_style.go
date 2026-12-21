package webmail

import (
	"strings"
	"unicode"
)

// maxInlineStyleLen bounds one sanitized style attribute. Legitimate inline
// styles in transactional email are a few hundred bytes; 4000 leaves room for
// long font stacks without letting a body bloat the response.
const maxInlineStyleLen = 4000

// allowedStyleProps is the CSS property allowlist for inline email styles.
// Values are additionally checked by safeStyleValue: anything that can load a
// resource (url/import/var/attr), execute script (expression/javascript) or
// escape (backslash) is rejected before it reaches the sandboxed iframe.
var allowedStyleProps = map[string]bool{
	"color": true, "background": true, "background-color": true,
	"border": true, "border-top": true, "border-right": true,
	"border-bottom": true, "border-left": true,
	"border-color": true, "border-style": true, "border-width": true,
	"border-top-color": true, "border-right-color": true,
	"border-bottom-color": true, "border-left-color": true,
	"border-top-style": true, "border-right-style": true,
	"border-bottom-style": true, "border-left-style": true,
	"border-top-width": true, "border-right-width": true,
	"border-bottom-width": true, "border-left-width": true,
	"border-radius": true, "border-collapse": true, "border-spacing": true,
	"margin": true, "margin-top": true, "margin-right": true,
	"margin-bottom": true, "margin-left": true,
	"padding": true, "padding-top": true, "padding-right": true,
	"padding-bottom": true, "padding-left": true,
	"width": true, "height": true, "min-width": true, "min-height": true,
	"max-width": true, "max-height": true,
	"font": true, "font-family": true, "font-size": true, "font-weight": true,
	"font-style": true, "line-height": true, "letter-spacing": true,
	"text-align": true, "text-decoration": true, "text-transform": true,
	"text-indent": true, "white-space": true, "word-break": true,
	"word-wrap": true, "overflow-wrap": true, "overflow": true,
	"vertical-align": true, "display": true, "position": true,
	"top": true, "right": true, "bottom": true, "left": true,
	"float": true, "clear": true, "table-layout": true,
	"list-style": true, "list-style-type": true,
	"opacity": true, "box-shadow": true, "visibility": true,
	"outline": true, "outline-width": true, "outline-style": true,
	"outline-color": true, "cursor": true,
	// SVG presentation properties that appear in inline style attributes.
	"fill": true, "fill-opacity": true, "fill-rule": true,
	"stroke": true, "stroke-width": true, "stroke-opacity": true,
	"stroke-linecap": true, "stroke-linejoin": true,
	"stroke-dasharray": true, "stroke-dashoffset": true,
	"stop-color": true, "stop-opacity": true, "clip-rule": true,
	// Email-client hints that are harmless when present.
	"-webkit-text-size-adjust": true, "-ms-text-size-adjust": true,
	"mso-hide": true, "mso-line-height-rule": true,
}

var styleEnumValues = map[string]map[string]bool{
	"display": {
		"none": true, "block": true, "inline": true, "inline-block": true,
		"table": true, "table-row": true, "table-cell": true,
		"table-column": true, "table-column-group": true, "table-row-group": true,
		"table-header-group": true, "table-footer-group": true,
		"table-caption": true, "list-item": true, "flex": true, "inline-flex": true,
		"grid": true, "inline-grid": true, "contents": true,
	},
	"position":     {"static": true, "relative": true},
	"visibility":   {"visible": true, "hidden": true, "collapse": true},
	"float":        {"left": true, "right": true, "none": true},
	"clear":        {"left": true, "right": true, "both": true, "none": true},
	"table-layout": {"auto": true, "fixed": true},
	"text-align":   {"left": true, "right": true, "center": true, "justify": true, "start": true, "end": true},
}

// sanitizeInlineStyle keeps allowlisted declarations whose values are safe.
// Style blocks (<style>) are still dropped; only inline declarations survive.
func sanitizeInlineStyle(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" || len(raw) > maxInlineStyleLen {
		return ""
	}
	declarations := splitStyleDeclarations(raw)
	out := make([]string, 0, len(declarations))
	for _, declaration := range declarations {
		declaration = strings.TrimSpace(declaration)
		if declaration == "" {
			continue
		}
		colon := strings.Index(declaration, ":")
		if colon <= 0 {
			continue
		}
		prop := strings.ToLower(strings.TrimSpace(declaration[:colon]))
		value := strings.TrimSpace(declaration[colon+1:])
		if !allowedStyleProps[prop] {
			continue
		}
		important := false
		if lower := strings.ToLower(value); strings.HasSuffix(lower, "!important") {
			important = true
			value = strings.TrimSpace(value[:len(value)-len("!important")])
		}
		if !safeStyleValue(prop, value) {
			continue
		}
		if len(value) > 300 {
			continue
		}
		cleaned := prop + ": " + value
		if important {
			cleaned += " !important"
		}
		out = append(out, cleaned)
		if len(out) > 120 {
			break
		}
	}
	result := strings.Join(out, "; ")
	if len(result) > maxInlineStyleLen {
		return ""
	}
	return result
}

// splitStyleDeclarations splits on ';' while respecting quotes and parentheses
// so a font stack or rgba() value is not broken apart.
func splitStyleDeclarations(raw string) []string {
	var parts []string
	start := 0
	quote := rune(0)
	depth := 0
	for i, r := range raw {
		switch {
		case quote != 0:
			if r == quote {
				quote = 0
			}
		case r == '"' || r == '\'':
			quote = r
		case r == '(':
			depth++
		case r == ')':
			if depth > 0 {
				depth--
			}
		case r == ';' && depth == 0:
			parts = append(parts, raw[start:i])
			start = i + 1
		}
	}
	parts = append(parts, raw[start:])
	return parts
}

func safeStyleValue(prop, value string) bool {
	if value == "" {
		return false
	}
	for _, r := range value {
		if r < 0x20 || r == 0x7f {
			return false
		}
		if r == '<' || r == '>' || r == '\\' || r == '{' || r == '}' {
			return false
		}
	}
	lower := strings.ToLower(value)
	for _, banned := range []string{
		"url(", "expression", "javascript:", "@import", "var(", "attr(",
		"behavior", "-moz-binding", "data:", "/*", "*/", "</",
	} {
		if strings.Contains(lower, banned) {
			return false
		}
	}
	// Balanced quotes only (font-family uses them); an odd quote would let the
	// declaration bleed into the next attribute.
	if strings.Count(value, `"`)%2 != 0 || strings.Count(value, `'`)%2 != 0 {
		return false
	}
	if allowed, ok := styleEnumValues[prop]; ok {
		return allowed[lower]
	}
	// Custom properties and vendor-prefixed unknowns are never needed here.
	for _, r := range prop {
		if !unicode.IsLetter(r) && r != '-' {
			return false
		}
	}
	if strings.HasPrefix(prop, "--") {
		return false
	}
	return true
}
