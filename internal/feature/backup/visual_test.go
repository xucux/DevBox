//go:build visual

package backup

import (
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/headless"
	"github.com/vivaui/viva/ui"

	"github.com/xucux/devbox/internal/core"
	"github.com/xucux/devbox/internal/kit"
)

func TestRenderBackupPage(t *testing.T) {
	i18n, err := kit.NewI18n(kit.LangZH)
	if err != nil {
		t.Fatal(err)
	}
	cfg := core.Default()
	cfg.Backup.WebDAV = core.WebDAVConfig{URL: "https://dav.example.com/remote.php/dav/files/dev", Username: "dev", RemoteDir: "/DevBox"}
	paths := testPaths(t)
	feature := New(Deps{I18n: i18n, Paths: paths, Cfg: cfg, SaveConfig: func() error { return nil }})
	feature.loaded = true
	feature.load()

	theme := kit.Build(kit.ThemeDeepSeek, true)
	cases := []struct {
		name  string
		file  string
		setup func()
		text  string
	}{
		{"upload", "backup.png", func() { feature.tab = tabUpload }, "WebDAV 设置"},
		{"restore", "backup-restore.png", func() {
			feature.tab = tabRestore
			feature.remotes = []RemoteFile{{Name: "devbox-20261206-101500.zip", Size: 1024 * 96, ModTime: time.Now()}}
		}, "预览恢复"},
		{"preview", "backup-preview.png", func() {
			feature.tab = tabRestore
			feature.previewOpen = true
			feature.preview = []Preview{
				{ManifestFile: ManifestFile{Path: "notes/a.md", Size: 120, MTime: time.Now()}, LocalExists: true, LocalNewer: true},
				{ManifestFile: ManifestFile{Path: "notes/b.md", Size: 80, MTime: time.Now()}},
				{ManifestFile: ManifestFile{Path: "config.json", Size: 400, MTime: time.Now()}, LocalExists: true},
			}
		}, "本地较新"},
	}
	for _, tc := range cases {
		feature.previewOpen = false
		tc.setup()
		page := ui.NewPage(ui.PageConfig{
			View:  func(c ui.C) { ui.Column(c).Width(1040).FillHeight().Children(func() { feature.View(c) }) },
			Theme: &theme,
		})
		cfgUI := ui.Configure(page, app.Config{Title: "backup", Width: 1040, Height: 700})
		session, err := headless.Open(cfgUI, nil, headless.Options{Scale: 1})
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		if err := session.Wait(300 * time.Millisecond); err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		if !session.HasText(tc.text) {
			t.Errorf("%s: page does not show %q", tc.name, tc.text)
		}
		dir := filepath.Join("..", "..", "..", "build")
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		img, err := session.Image()
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		out, err := os.Create(filepath.Join(dir, tc.file))
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		if err := png.Encode(out, img); err != nil {
			out.Close()
			t.Fatalf("%s: %v", tc.name, err)
		}
		out.Close()
		session.Close()
	}
}
