// Package export renders contact submissions into human-facing formats
// (xlsx / html / pdf / png) and the subscription-mail HTML template.
//
// Visual language: the product-wide solid-glass theme. Values below are the
// composited sRGB equivalents of apps/web/vendor/solid-glass.css (the "daylight"
// panes; dark equivalents exist for the email client / printable docs are
// daylight-first). Keep this table in sync with the vendor snapshot — do not
// invent new colors outside it.
package export

import (
	"image/color"

	"github.com/tdewolff/canvas"
)

// Hex renders a color as #rrggbb for HTML, XLSX and canvas call sites.
func Hex(c color.RGBA) string { return hexString(c) }

// Theme holds one solid-glass palette (daylight or dark).
type Theme struct {
	Name string

	Bg        color.RGBA // page background
	Panel     color.RGBA // outer panel / sidebar
	Card      color.RGBA // glass card face (composited solid)
	Popover   color.RGBA // brightest pane (code / quote blocks)
	Muted     color.RGBA // muted fill (chips / wells)
	Ink       color.RGBA // primary text
	Secondary color.RGBA // secondary text
	Subtle    color.RGBA // tertiary text

	Rim        color.RGBA // top inner highlight
	Inner      color.RGBA // faint second highlight
	Edge       color.RGBA // hairline around panes
	EdgeStrong color.RGBA // stronger hairline
	Shade      color.RGBA // shadow underneath panes

	Brand       color.RGBA // brand teal accent
	BrandStrong color.RGBA // readable brand text on daylight
	BrandSoft   color.RGBA // brand-tinted chip background
	BrandInk    color.RGBA // text on brand fill

	Warning     color.RGBA
	WarningSoft color.RGBA
	WarningLine color.RGBA
	Success     color.RGBA
	SuccessSoft color.RGBA
	SuccessLine color.RGBA
	Info        color.RGBA
	InfoSoft    color.RGBA
	InfoLine    color.RGBA
	Danger      color.RGBA
	Neutral     color.RGBA
	NeutralSoft color.RGBA
	NeutralLine color.RGBA
}

func rgb(r, g, b uint8) color.RGBA { return color.RGBA{R: r, G: g, B: b, A: 0xff} }

// Light is the daylight variant (used for standalone documents, print, PDF, PNG
// and the default HTML export / mail HTML).
var Light = Theme{
	Name: "solid-glass-light",

	Bg:        rgb(228, 230, 235),
	Panel:     rgb(235, 237, 242),
	Card:      rgb(239, 241, 245),
	Popover:   rgb(249, 250, 252),
	Muted:     rgb(225, 227, 232),
	Ink:       rgb(13, 13, 13),
	Secondary: rgb(91, 91, 91),
	Subtle:    rgb(134, 134, 134),

	Rim:        rgb(253, 254, 254),
	Inner:      rgb(245, 246, 248),
	Edge:       rgb(195, 198, 203),
	EdgeStrong: rgb(163, 167, 175),
	Shade:      rgb(213, 216, 220),

	Brand:       rgb(46, 177, 132),
	BrandStrong: rgb(30, 126, 94),
	BrandSoft:   rgb(216, 233, 231),
	BrandInk:    rgb(255, 255, 255),

	Warning:     rgb(132, 76, 0),
	WarningSoft: rgb(255, 234, 196),
	WarningLine: rgb(167, 108, 18),
	Success:     rgb(25, 112, 55),
	SuccessSoft: rgb(215, 244, 220),
	SuccessLine: rgb(74, 146, 92),
	Info:        rgb(0, 87, 183),
	InfoSoft:    rgb(218, 237, 255),
	InfoLine:    rgb(67, 132, 213),
	Danger:      rgb(190, 34, 42),
	Neutral:     rgb(91, 91, 91),
	NeutralSoft: rgb(225, 227, 232),
	NeutralLine: rgb(154, 154, 154),
}

// Dark mirrors solid-glass's dark panes; exposed for tests/contrast checks and
// future dark-document rendering. The dark palette is the material's native
// appearance in the console.
var Dark = Theme{
	Name: "solid-glass-dark",

	Bg:        rgb(13, 13, 13),
	Panel:     rgb(24, 24, 24),
	Card:      rgb(29, 29, 29),
	Popover:   rgb(26, 26, 26),
	Muted:     rgb(45, 45, 45),
	Ink:       rgb(250, 250, 250),
	Secondary: rgb(164, 164, 164),
	Subtle:    rgb(122, 122, 122),

	Rim:        rgb(65, 65, 65),
	Inner:      rgb(38, 38, 38),
	Edge:       rgb(54, 54, 54),
	EdgeStrong: rgb(70, 70, 70),
	Shade:      rgb(0, 0, 0),

	Brand:       rgb(84, 210, 164),
	BrandStrong: rgb(84, 210, 164),
	BrandSoft:   rgb(37, 56, 49),
	BrandInk:    rgb(15, 48, 36),

	Warning:     rgb(255, 198, 103),
	WarningSoft: rgb(62, 41, 9),
	WarningLine: rgb(157, 113, 45),
	Success:     rgb(131, 228, 153),
	SuccessSoft: rgb(23, 50, 30),
	SuccessLine: rgb(65, 137, 84),
	Info:        rgb(146, 201, 255),
	InfoSoft:    rgb(26, 47, 73),
	InfoLine:    rgb(80, 124, 181),
	Danger:      rgb(255, 145, 142),
	Neutral:     rgb(164, 164, 164),
	NeutralSoft: rgb(45, 45, 45),
	NeutralLine: rgb(101, 101, 101),
}

// CSS returns the #rrggbb form used by HTML and mail templates.
func (t Theme) CSS(c color.RGBA) string {
	return hexString(c)
}

func (t Theme) canvasColor(c color.RGBA) color.RGBA {
	return canvas.RGBA(float64(c.R)/255.0, float64(c.G)/255.0, float64(c.B)/255.0, float64(c.A)/255.0)
}

func hexString(c color.RGBA) string {
	const digits = "0123456789abcdef"
	buf := [7]byte{'#'}
	vals := [3]uint8{c.R, c.G, c.B}
	for i, v := range vals {
		buf[1+i*2] = digits[v>>4]
		buf[2+i*2] = digits[v&0x0f]
	}
	return string(buf[:])
}
