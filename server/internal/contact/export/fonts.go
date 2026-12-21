package export

import (
	"embed"
	"fmt"
	"sync"

	"github.com/tdewolff/canvas"
)

// Fonts are embedded so PDF/PNG rendering never depends on host fonts.
// NotoSansSC Regular/Bold are a GB2312+ subset (SIL OFL 1.1, see assets/OFL.txt).
//
//go:embed assets/NotoSansSC-Regular.ttf assets/NotoSansSC-Bold.ttf
var fontFS embed.FS

var (
	fontOnce sync.Once
	fontFam  *canvas.FontFamily
	fontErr  error
)

func loadFontFamily() (*canvas.FontFamily, error) {
	fontOnce.Do(func() {
		regular, err := fontFS.ReadFile("assets/NotoSansSC-Regular.ttf")
		if err != nil {
			fontErr = fmt.Errorf("export: read regular font: %w", err)
			return
		}
		bold, err := fontFS.ReadFile("assets/NotoSansSC-Bold.ttf")
		if err != nil {
			fontErr = fmt.Errorf("export: read bold font: %w", err)
			return
		}
		family := canvas.NewFontFamily("Noto Sans SC")
		if err := family.LoadFont(regular, 0, canvas.FontRegular); err != nil {
			fontErr = fmt.Errorf("export: parse regular font: %w", err)
			return
		}
		if err := family.LoadFont(bold, 0, canvas.FontBold); err != nil {
			fontErr = fmt.Errorf("export: parse bold font: %w", err)
			return
		}
		fontFam = family
	})
	return fontFam, fontErr
}
