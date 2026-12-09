//go:build visual

// 环境变量页的目检截图：JDK 候选、Path 条目（失效高亮）与备份列表的排布靠肉眼确认。
//
//	go test -tags visual -count=1 ./internal/feature/env -run TestRender -v
package env

import (
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/headless"
	"github.com/vivaui/viva/ui"

	"github.com/xucux/devbox/internal/kit"
	"github.com/xucux/devbox/internal/platform"
)

// TestRenderEnvPage 把环境变量页的 JDK / Path / 备份三个 tab 渲染成截图。
func TestRenderEnvPage(t *testing.T) {
	i18n, err := kit.NewI18n(kit.LangZH)
	if err != nil {
		t.Fatal(err)
	}
	home := t.TempDir()
	current := makeJDK(t, filepath.Join(home, ".jdks"), "jdk-17", "17.0.10")
	active := makeJDK(t, filepath.Join(home, ".jdks"), "jdk-21", "21.0.2")

	npmrc := "; user config\nprefix=C:\\Users\\dev\\AppData\\Roaming\\npm\ncache=C:\\Users\\dev\\AppData\\Local\\npm-cache\n"
	if err := os.WriteFile(filepath.Join(home, ".npmrc"), []byte(npmrc), 0o600); err != nil {
		t.Fatal(err)
	}

	store := newFakeStore()
	store.sep = ";"
	store.mustSet(platform.EnvUser, "JAVA_HOME", current, false)
	store.mustSet(platform.EnvUser, "Path", current+`\bin;C:\Tools;C:\gone`, true)
	store.mustSet(platform.EnvUser, "PNPM_HOME", `C:\Users\dev\AppData\Local\pnpm`, false)

	backups := OpenBackups(filepath.Join(home, "backups"))
	if _, err := backups.Save(Snapshot{
		Scope: "user", Variable: "Path",
		OldValue: current + `\bin;C:\Tools`, NewValue: current + `\bin;C:\Tools;C:\gone`,
		Note: "edit path",
	}); err != nil {
		t.Fatal(err)
	}

	feature := New(Deps{
		I18n:       i18n,
		Store:      store,
		Backups:    backups,
		HomeDir:    home,
		Invalidate: func() {},
	})
	// 只扫描测试目录，避免把开发机上的真实 JDK 混进截图。
	feature.jdkRoots = []jdkRoot{{Path: filepath.Join(home, ".jdks"), Source: "jdks"}}
	feature.loadNow()
	if len(feature.jdks) != 2 {
		t.Fatalf("jdks = %d, want 2", len(feature.jdks))
	}
	// 真实安装会执行 `java -version`；测试用一段典型输出验证展示与换行。
	feature.jdks[0].VersionOutput = "openjdk version \"17.0.10\" 2024-01-16\n" +
		"OpenJDK Runtime Environment (build 17.0.10+7)\n" +
		"OpenJDK 64-Bit Server VM (build 17.0.10+7, mixed mode)"
	// Hosts 用固定内容，避免把开发机真实 hosts 带进截图。
	feature.hostsPath = `C:\Windows\System32\drivers\etc\hosts`
	feature.hostsText = "127.0.0.1 localhost\r\n::1 localhost\r\n10.0.0.8 dev.local"
	feature.hostsOriginal = feature.hostsText
	feature.hostsWritable = true
	feature.hostsLoaded = true
	// 固定「系统当前 java」指向 jdk-21，截图里同时出现「当前」与「JAVA_HOME」两种徽标。
	feature.activeJDK = active
	feature.activeJDKFrom = "path"

	theme := kit.Build(kit.ThemeDeepSeek, true)
	cases := []struct {
		name string
		tab  int
		file string
		text string
	}{
		{"jdk", tabJDK, "env.png", "切换"},
		{"runtimes", tabRuntimes, "env-runtimes.png", "Maven"},
		{"path", tabPath, "env-path.png", "保存"},
		{"hosts", tabHosts, "env-hosts.png", "保存"},
		{"backups", tabBackups, "env-backups.png", "回滚"},
	}
	for _, tc := range cases {
		feature.tab = tc.tab
		page := ui.NewPage(ui.PageConfig{
			View:  func(c ui.C) { ui.Column(c).Width(1020).FillHeight().Children(func() { feature.View(c) }) },
			Theme: &theme,
		})
		cfg := ui.Configure(page, app.Config{Title: "env", Width: 1020, Height: 640})
		session, err := headless.Open(cfg, nil, headless.Options{Scale: 1})
		if err != nil {
			t.Fatalf("%s: 无头会话打开失败: %v", tc.name, err)
		}
		if err := session.Wait(300 * time.Millisecond); err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		if !session.HasText(tc.text) {
			t.Errorf("%s: 页面上看不到 %q", tc.name, tc.text)
		}

		dir := filepath.Join("..", "..", "..", "build")
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		img, err := session.Image()
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		path := filepath.Join(dir, tc.file)
		file, err := os.Create(path)
		if err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		if err := png.Encode(file, img); err != nil {
			file.Close()
			t.Fatalf("%s: %v", tc.name, err)
		}
		file.Close()
		session.Close()
		t.Logf("%s 截图已写入 %s", tc.name, path)
	}
}
