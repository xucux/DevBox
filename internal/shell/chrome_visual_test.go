//go:build visual

package shell_test

import (
	"fmt"
	"path/filepath"
	"testing"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/headless"
	"github.com/vivaui/viva/ui"
)

func TestRenderChromeVariants(t *testing.T) {
	cases := []struct {
		name     string
		mode     app.WindowMode
		titlebar float32
		controls func() app.WindowControlsStyle
	}{
		{"default28", app.WindowCustomTitlebar, 0, nil},
		{"strip1", app.WindowCustomTitlebar, 1, func() app.WindowControlsStyle {
			ink := gfx.RGBA(0, 0, 0, 0.001)
			return app.WindowControlsStyle{Foreground: ink, Hover: ink, Pressed: ink, Close: ink, CloseForeground: ink}
		}},
		{"frameless", app.WindowFrameless, 0, nil},
	}
	for _, c := range cases {
		page := ui.NewPage(ui.PageConfig{View: func(c ui.C) { ui.Text(c, "panel").Pad(10) }})
		cfg := ui.Configure(page, app.Config{
			Title:          "chrome",
			Width:          340,
			Height:         200,
			WindowMode:     c.mode,
			TitlebarHeight: c.titlebar,
			WindowControls: c.controls,
		})
		session, err := headless.Open(cfg, nil, headless.Options{Scale: 1})
		if err != nil {
			t.Fatal(err)
		}
		writeShot(t, session, filepath.Join(buildDir(t), fmt.Sprintf("chrome-%s.png", c.name)))
		session.Close()
	}
}
