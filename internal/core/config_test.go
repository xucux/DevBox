package core

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func testPaths(t *testing.T) Paths {
	t.Helper()
	root := t.TempDir()
	p := Paths{
		Root:    root,
		Logs:    filepath.Join(root, "logs"),
		Cache:   filepath.Join(root, "cache"),
		Notes:   filepath.Join(root, "notes"),
		Backups: filepath.Join(root, "backups"),
	}
	for _, dir := range []string{p.Logs, p.Cache, p.Notes, p.Backups} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	return p
}

func TestLoadCreatesDefaultConfig(t *testing.T) {
	p := testPaths(t)
	cfg, err := Load(p)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Version != ConfigVersion || cfg.UI.Theme != "mono" || cfg.UI.Mode != "dark" {
		t.Fatalf("默认配置不符合预期: %+v", cfg)
	}
	if _, err := os.Stat(p.ConfigPath()); err != nil {
		t.Fatalf("默认配置未落盘: %v", err)
	}
}

func TestSaveThenLoad(t *testing.T) {
	p := testPaths(t)
	cfg := Default()
	cfg.UI.Lang = "en-US"
	cfg.UI.Theme = "claude"
	cfg.UI.Mode = "light"
	if err := Save(p, cfg); err != nil {
		t.Fatal(err)
	}

	got, err := Load(p)
	if err != nil {
		t.Fatal(err)
	}
	if got.UI.Lang != "en-US" || got.UI.Theme != "claude" || got.UI.Mode != "light" {
		t.Fatalf("回读不一致: %+v", got.UI)
	}
}

func TestBrokenConfigFallsBackAndKeepsCopy(t *testing.T) {
	p := testPaths(t)
	if err := os.WriteFile(p.ConfigPath(), []byte("{ 这不是 json"), 0o644); err != nil {
		t.Fatal(err)
	}

	cfg, err := Load(p)
	if err == nil {
		t.Fatal("损坏的配置应当报错")
	}
	if cfg.UI.Theme != "mono" {
		t.Fatalf("应回落到默认值，得到 %+v", cfg.UI)
	}
	if _, statErr := os.Stat(p.ConfigPath() + ".broken"); statErr != nil {
		t.Fatalf("损坏配置未备份: %v", statErr)
	}
}

func TestApplyDefaultsFillsEmptyFields(t *testing.T) {
	p := testPaths(t)
	if err := os.WriteFile(p.ConfigPath(), []byte(`{"version":1,"ui":{"lang":"en-US"}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(p)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.UI.Theme != "mono" || cfg.UI.Mode != "dark" || cfg.Log.Level != "info" {
		t.Fatalf("空字段未补默认值: %+v", cfg)
	}
	if cfg.UI.Lang != "en-US" {
		t.Fatalf("已有字段被覆盖: %q", cfg.UI.Lang)
	}
}

func TestClipboardDefaultsAreRecording(t *testing.T) {
	cfg := Default()
	if cfg.Clipboard.Paused {
		t.Fatal("出厂配置不应是「暂停记录」（缺字段时零值必须是正在记录）")
	}
	if cfg.Clipboard.MaxEntries != 2000 || cfg.Clipboard.MaxTextKB != 1024 {
		t.Fatalf("剪贴板默认值不对: %+v", cfg.Clipboard)
	}
	if cfg.Clipboard.SkipSecrets {
		t.Fatal("敏感过滤默认应关闭")
	}
}

func TestClipboardIgnoreAppsNormalize(t *testing.T) {
	cfg := ClipboardConfig{IgnoreApps: []string{
		" Keepass.exe ", "keepass.EXE", "", "   ", "1password.exe",
	}}.WithDefaults()

	want := []string{"Keepass.exe", "1password.exe"}
	if len(cfg.IgnoreApps) != len(want) {
		t.Fatalf("归一化结果 = %v，想要 %v", cfg.IgnoreApps, want)
	}
	for idx := range want {
		if cfg.IgnoreApps[idx] != want[idx] {
			t.Fatalf("归一化结果 = %v，想要 %v", cfg.IgnoreApps, want)
		}
	}
}

func TestClipboardConfigSurvivesReload(t *testing.T) {
	p := testPaths(t)
	cfg := Default()
	cfg.Clipboard = ClipboardConfig{
		MaxEntries:  300,
		MaxTextKB:   512,
		Paused:      true,
		IgnoreApps:  []string{"keepass.exe"},
		SkipSecrets: true,
	}
	if err := Save(p, cfg); err != nil {
		t.Fatal(err)
	}

	loaded, err := Load(p)
	if err != nil {
		t.Fatal(err)
	}
	got := loaded.Clipboard
	if !got.Paused || !got.SkipSecrets || got.MaxEntries != 300 || got.MaxTextKB != 512 {
		t.Fatalf("剪贴板配置未正确往返: %+v", got)
	}
	if len(got.IgnoreApps) != 1 || got.IgnoreApps[0] != "keepass.exe" {
		t.Fatalf("忽略应用未正确往返: %+v", got.IgnoreApps)
	}
}

func TestAIChatDefaults(t *testing.T) {
	cfg := Default()
	if cfg.AIChat.Mode != AIChatModeSSE || cfg.AIChat.Temperature != 0.7 {
		t.Fatalf("AIChat 默认值不对: %+v", cfg.AIChat)
	}
	if cfg.AIChat.TranslatePrompt != DefaultTranslatePrompt || cfg.AIChat.TranslateTarget == "" {
		t.Fatalf("翻译默认值不对: %+v", cfg.AIChat)
	}
}

func TestAIChatProviderNormalize(t *testing.T) {
	cfg := AIChatConfig{
		Providers: []AIProvider{
			{ID: "b", Slug: "same", Name: "", Type: "unknown", SortOrder: 2,
				Models: []AIModel{{ID: " m1 "}, {ID: "m1"}, {ID: ""}}},
			{ID: "a", Slug: "same", Name: "A", Type: "anthropic", SortOrder: 1},
		},
	}.WithDefaults()

	if len(cfg.Providers) != 2 {
		t.Fatalf("供应商数量不对: %+v", cfg.Providers)
	}
	if cfg.Providers[0].ID != "a" || cfg.Providers[1].ID != "b" {
		t.Fatalf("应按 SortOrder 排序: %+v", cfg.Providers)
	}
	if cfg.Providers[0].Slug != "same" || cfg.Providers[1].Slug != "same-2" {
		t.Fatalf("冲突 slug 未去重: %+v", cfg.Providers)
	}
	if cfg.Providers[1].KeyRef != "same-2" {
		t.Fatalf("KeyRef 应跟随重命名: %+v", cfg.Providers[1])
	}
	if cfg.Providers[1].Type != AIProtocolCustom || cfg.Providers[0].Type != AIProtocolAnthropic {
		t.Fatalf("协议归一化不对: %+v", cfg.Providers)
	}
	if len(cfg.Providers[1].Models) != 1 || cfg.Providers[1].Models[0].ID != "m1" {
		t.Fatalf("模型去重不对: %+v", cfg.Providers[1].Models)
	}
}

func TestAIChatSurvivesReload(t *testing.T) {
	p := testPaths(t)
	cfg := Default()
	raw, _ := json.Marshal(map[string]any{"version": "1.1"})
	cfg.AIChat.Providers = []AIProvider{{
		ID:       "p1",
		Slug:     "deepseek",
		Name:     "DeepSeek",
		Type:     AIProtocolOpenAI,
		BaseURL:  "https://api.deepseek.com",
		KeyRef:   "deepseek",
		Enabled:  true,
		Models:   []AIModel{{ID: "deepseek-chat", Name: "DeepSeek Chat", Stream: true}},
		ICodeRaw: raw,
	}}
	cfg.AIChat.LastProviderID = "p1"
	cfg.AIChat.LastModelID = "deepseek-chat"
	if err := Save(p, cfg); err != nil {
		t.Fatal(err)
	}

	loaded, err := Load(p)
	if err != nil {
		t.Fatal(err)
	}
	got := loaded.AIChat
	if len(got.Providers) != 1 || got.Providers[0].Slug != "deepseek" {
		t.Fatalf("供应商未正确往返: %+v", got.Providers)
	}
	if got.LastModelID != "deepseek-chat" || len(got.Providers[0].Models) != 1 {
		t.Fatalf("模型/上次选择未正确往返: %+v", got)
	}
	if len(got.Providers[0].ICodeRaw) == 0 {
		t.Fatal("ICodeRaw 未保留")
	}
}

// 更新源与镜像前缀：未知源回落 GitHub，镜像地址必须 https 且统一补斜杠。
func TestNormalizeUpdateSourceAndMirror(t *testing.T) {
	if got := NormalizeUpdateSource(""); got != UpdateSourceGitHub {
		t.Fatalf("空更新源 = %q", got)
	}
	if got := NormalizeUpdateSource("MIRROR"); got != UpdateSourceMirror {
		t.Fatalf("mirror 应归一化为镜像源，得到 %q", got)
	}

	mirror, err := NormalizeUpdateMirror("")
	if err != nil || mirror != DefaultUpdateMirror {
		t.Fatalf("空镜像应回落默认：%q / %v", mirror, err)
	}
	mirror, err = NormalizeUpdateMirror("https://ghfast.top")
	if err != nil || mirror != "https://ghfast.top/" {
		t.Fatalf("镜像结尾应补斜杠：%q / %v", mirror, err)
	}
	for _, bad := range []string{"http://ghfast.top/", "ghfast.top", "ftp://ghfast.top/"} {
		if _, err := NormalizeUpdateMirror(bad); err == nil {
			t.Fatalf("非法镜像 %q 应当报错", bad)
		}
	}
}

// 更新代理：三种取值语义必须归一化得能直接落盘，非法输入不能被当成合法。
func TestNormalizeUpdateProxy(t *testing.T) {
	ok := []struct{ in, want string }{
		{"", UpdateProxySystem},
		{"   ", UpdateProxySystem},
		{"system", UpdateProxySystem},
		{"NONE", UpdateProxyNone},
		{"http://127.0.0.1:7890", "http://127.0.0.1:7890"},
		{"socks5://127.0.0.1:1080", "socks5://127.0.0.1:1080"},
		{"socks5h://user:pass@10.0.0.1:1080", "socks5://user:pass@10.0.0.1:1080"},
	}
	for _, tc := range ok {
		got, err := NormalizeUpdateProxy(tc.in)
		if err != nil {
			t.Fatalf("%q 应当合法: %v", tc.in, err)
		}
		if got != tc.want {
			t.Fatalf("%q → %q，期望 %q", tc.in, got, tc.want)
		}
	}

	bad := []string{
		"ftp://127.0.0.1:21",
		"http://127.0.0.1", // 缺端口
		"127.0.0.1:7890",   // 缺 scheme
		"http://",
	}
	for _, in := range bad {
		if _, err := NormalizeUpdateProxy(in); err == nil {
			t.Fatalf("%q 应当被拒绝", in)
		}
	}
}
