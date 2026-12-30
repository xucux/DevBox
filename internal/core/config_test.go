package core

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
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
	if !cfg.Update.LANShare {
		t.Fatal("旧配置缺少 lanShare 时应保持默认开启")
	}
}

// 旧配置文件显式关闭 lanShare 时必须保留 false，不能被默认值翻转。
func TestLANShareOffSurvivesReload(t *testing.T) {
	p := testPaths(t)
	if err := os.WriteFile(p.ConfigPath(), []byte(`{"version":1,"update":{"lanShare":false}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(p)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Update.LANShare {
		t.Fatal("用户关闭的 lanShare 不应被默认值覆盖")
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
	mirror, err = NormalizeUpdateMirror("https://gh-proxy.org")
	if err != nil || mirror != "https://gh-proxy.org/" {
		t.Fatalf("镜像结尾应补斜杠：%q / %v", mirror, err)
	}
	// 已下线的 ghfast.top 旧配置自动迁移到默认镜像，避免升级后还指着打不开的地址。
	for _, legacy := range []string{"https://ghfast.top/", "https://ghfast.top", "https://GHFAST.TOP/"} {
		if got, err := NormalizeUpdateMirror(legacy); err != nil || got != DefaultUpdateMirror {
			t.Fatalf("旧镜像 %q 应迁移为默认镜像：%q / %v", legacy, got, err)
		}
	}
	if len(UpdateMirrorPresets) == 0 || UpdateMirrorPresets[0].URL != DefaultUpdateMirror {
		t.Fatal("默认镜像必须是下拉预设的第一项")
	}
	for _, preset := range UpdateMirrorPresets {
		if preset.Label == "ghfast.top" || strings.Contains(preset.URL, "ghfast.top") {
			t.Fatal("ghfast.top 已不可访问，不应再出现在镜像预设里")
		}
	}
	for _, bad := range []string{"http://gh-proxy.org/", "gh-proxy.org", "ftp://gh-proxy.org/"} {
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

// 翻译偏好的默认值：热键开启、面板尺寸与两条布尔开关「缺省即开启」。
func TestTranslateDefaults(t *testing.T) {
	def := Default().Translate
	if def.Engine != TranslateEngineAliyun || def.SourceLang != "auto" || def.TargetLang != "zh" {
		t.Fatalf("翻译默认值不对: %+v", def)
	}
	if def.HistoryMax != 200 || def.Hotkey != DefaultTranslateHotkey || !def.HotkeyEnabled {
		t.Fatalf("历史/热键默认值不对: %+v", def)
	}
	if def.Panel.Width != 420 || def.Panel.Height != 250 || def.Panel.Opacity != 0.96 {
		t.Fatalf("面板尺寸/透明度默认值不对: %+v", def.Panel)
	}
	if !def.Panel.AlwaysOnTop || !def.Panel.PasteClipboard {
		t.Fatalf("面板开关应为缺省即开启: %+v", def.Panel)
	}
}

// 旧配置文件没有 translate 段时，连布尔开关一起取默认。
func TestApplyDefaultsFillsTranslateForOldConfig(t *testing.T) {
	cfg := &Config{}
	applyDefaults(cfg)
	if cfg.Translate.Hotkey != DefaultTranslateHotkey || !cfg.Translate.HotkeyEnabled {
		t.Fatalf("旧配置未补默认热键: %+v", cfg.Translate)
	}
	if !cfg.Translate.Panel.AlwaysOnTop || !cfg.Translate.Panel.PasteClipboard {
		t.Fatalf("旧配置未补默认面板开关: %+v", cfg.Translate.Panel)
	}

	// 用户显式关掉热键与置顶后，再次 applyDefaults 不能被悄悄打开。
	cfg2 := &Config{Translate: TranslateConfig{
		Engine:        TranslateEngineAliyun,
		Hotkey:        DefaultTranslateHotkey,
		HotkeyEnabled: false,
		Panel:         TranslatePanelCfg{Width: 420, Height: 250, Opacity: 0.96},
	}}
	applyDefaults(cfg2)
	if cfg2.Translate.HotkeyEnabled {
		t.Fatal("用户关掉的热键被重新打开了")
	}
	if cfg2.Translate.Panel.AlwaysOnTop {
		t.Fatal("用户关掉的置顶被重新打开了")
	}
}

// 引擎条目归一化：未知 ID 丢弃、重复去重、地域/套餐夹到合法值。
func TestTranslateConfigNormalize(t *testing.T) {
	in := TranslateConfig{
		Engine:     "DEEPL",
		SourceLang: " JP ",
		TargetLang: "zh-TW",
		HistoryMax: 2,
		Hotkey:     " Ctrl+Alt+T ",
		Engines: []TranslateEngine{
			{ID: "aliyun"},
			{ID: "ALIYUN"},                        // 重复（大小写不同）
			{ID: "tencent", Region: "ap-nowhere"}, // 地域非法
			{ID: "deepl", Plan: "enterprise"},     // 套餐非法
			{ID: "baidu"},                         // 未知引擎
		},
	}
	got := in.WithDefaults()
	if got.Engine != TranslateEngineDeepL {
		t.Fatalf("引擎标识未小写归一化: %q", got.Engine)
	}
	if got.SourceLang != "jp" || got.TargetLang != "zh-tw" {
		t.Fatalf("语向应去空白并小写，但不校验取值（交给 langmap）: %+v", got)
	}
	if got.HistoryMax != 200 {
		t.Fatalf("越界历史上限未夹住: %d", got.HistoryMax)
	}
	if got.Hotkey != DefaultTranslateHotkey {
		t.Fatalf("热键未归一化: %q", got.Hotkey)
	}
	if len(got.Engines) != 3 {
		t.Fatalf("引擎条目数 %d，期望 3（去重 + 丢未知）: %+v", len(got.Engines), got.Engines)
	}
	for _, e := range got.Engines {
		if e.KeyRef != e.ID {
			t.Fatalf("KeyRef 应默认等于 ID: %+v", e)
		}
		if e.ID == TranslateEngineTencent && e.Region != TranslateRegionGuangzhou {
			t.Fatalf("非法地域未回落广州: %q", e.Region)
		}
		if e.ID == TranslateEngineDeepL && e.Plan != "" {
			t.Fatalf("非法套餐应清空（按 :fx 自动判定）: %q", e.Plan)
		}
		if e.ID == TranslateEngineAliyun && (e.Region != "" || e.Plan != "") {
			t.Fatalf("阿里云不该带地域/套餐: %+v", e)
		}
	}
}

// 选中的引擎被删掉后回落到第一个已启用的条目。
func TestTranslateConfigFallsBackToEnabledEngine(t *testing.T) {
	in := TranslateConfig{
		Engine: TranslateEngineDeepL,
		Engines: []TranslateEngine{
			{ID: "aliyun", Enabled: false},
			{ID: "tencent", Enabled: true},
		},
	}
	got := in.WithDefaults()
	if got.Engine != TranslateEngineTencent {
		t.Fatalf("未回落到已启用引擎: %q", got.Engine)
	}
}

// 翻译偏好要能往返；密钥不落进 JSON（这里用 KeyRef 断言）。
func TestTranslateSurvivesReload(t *testing.T) {
	p := testPaths(t)
	cfg := Default()
	cfg.Translate.Engine = TranslateEngineTencent
	cfg.Translate.TargetLang = "en"
	cfg.Translate.Engines = []TranslateEngine{
		{ID: "aliyun", Enabled: true, KeyRef: "aliyun"},
		{ID: "tencent", Enabled: true, KeyRef: "tencent", Region: TranslateRegionShanghai},
	}
	cfg.Translate.Panel.HasPos = true
	cfg.Translate.Panel.X = 800
	cfg.Translate.Panel.Y = 120
	if err := Save(p, cfg); err != nil {
		t.Fatal(err)
	}

	loaded, err := Load(p)
	if err != nil {
		t.Fatal(err)
	}
	got := loaded.Translate
	if got.Engine != TranslateEngineTencent || got.TargetLang != "en" {
		t.Fatalf("翻译偏好未往返: %+v", got)
	}
	if len(got.Engines) != 2 || got.Engines[1].Region != TranslateRegionShanghai {
		t.Fatalf("引擎条目未往返: %+v", got.Engines)
	}
	if !got.Panel.HasPos || got.Panel.X != 800 || got.Panel.Y != 120 {
		t.Fatalf("面板位置未往返: %+v", got.Panel)
	}
	if !got.HotkeyEnabled || got.Hotkey != DefaultTranslateHotkey {
		t.Fatalf("热键默认值未保留: %+v", got)
	}
}

func TestMCPEntriesMigrateToServers(t *testing.T) {
	raw := `{"version":1,"mcp":{"entries":[
		{"url":"http://127.0.0.1:8931/mcp","transport":"auto","timeoutS":30,"detected":"handshake","server":"demo"},
		{"url":"https://example.com/sse","transport":"sse"},
		{"url":"http://127.0.0.1:8931/mcp","transport":"auto"}
	],"timeoutS":20}}`
	p := testPaths(t)
	if err := os.WriteFile(p.ConfigPath(), []byte(raw), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(p)
	if err != nil {
		t.Fatal(err)
	}
	if len(cfg.MCP.Entries) != 0 {
		t.Fatalf("迁移后 entries 应清空，实际 %d 条", len(cfg.MCP.Entries))
	}
	if len(cfg.MCP.Servers) != 2 {
		t.Fatalf("相同 URL 应合并成一个服务器，实际 %d 条：%+v", len(cfg.MCP.Servers), cfg.MCP.Servers)
	}
	for _, s := range cfg.MCP.Servers {
		if s.ID == "" || !s.Enabled || s.Name == "" {
			t.Fatalf("迁移结果缺少标识/启用位/名称：%+v", s)
		}
	}
	first := cfg.MCP.Servers[0]
	if first.Detected != "handshake" || first.ServerName != "demo" {
		t.Fatalf("迁移丢了上次检测结论：%+v", first)
	}

	// 再归一化一次不能重复叠加（每次加载都会跑 WithDefaults）。
	again := cfg.MCP.WithDefaults()
	if len(again.Servers) != len(cfg.MCP.Servers) {
		t.Fatalf("重复归一化产生了新条目：%d → %d", len(cfg.MCP.Servers), len(again.Servers))
	}
	for i := range again.Servers {
		if again.Servers[i].ID != cfg.MCP.Servers[i].ID {
			t.Fatalf("重复归一化换了标识：%q → %q", cfg.MCP.Servers[i].ID, again.Servers[i].ID)
		}
	}
}

func TestAIBotDefaultsAndTriggers(t *testing.T) {
	cfg := AIChatConfig{Bots: []AIBot{
		{Name: "小盒"},
		{ID: "bot_x", Name: "翻译官", Triggers: []string{"keyword", "bogus", "mention", "keyword"}, Keywords: []string{" 报错 ", "", "报错"}},
		{ID: "bot_x", Name: "重复 ID"},
	}}.WithDefaults()

	if len(cfg.Bots) != 2 {
		t.Fatalf("重复 ID 应被丢弃，实际 %d 个", len(cfg.Bots))
	}
	first := cfg.Bots[0]
	if first.ID == "" || first.Name != "小盒" {
		t.Fatalf("空标识应自动补全：%+v", first)
	}
	if len(first.Triggers) != 1 || first.Triggers[0] != BotTriggerMention {
		t.Fatalf("未设置触发方式应回落 mention：%v", first.Triggers)
	}
	// 冷却 0 是「不限」这一合法值，不能被当成未设置而回落到默认秒数。
	if first.ContextTurns != 12 || first.CooldownS != 0 || first.PerMinute != 6 {
		t.Fatalf("数值默认值不对：%+v", first)
	}
	second := cfg.Bots[1]
	if len(second.Triggers) != 2 || second.Triggers[0] != BotTriggerMention || second.Triggers[1] != BotTriggerKeyword {
		t.Fatalf("触发方式应去非法、去重、按固定顺序：%v", second.Triggers)
	}
	if len(second.Keywords) != 1 || second.Keywords[0] != "报错" {
		t.Fatalf("关键词应去空白去重：%v", second.Keywords)
	}
}

// 冷却 0（不限）、上下文 500、角色性格都要原样保留：这三项都曾被归一化吃掉。
func TestAIBotPolicyValuesSurviveNormalize(t *testing.T) {
	cfg := AIChatConfig{Bots: []AIBot{
		{ID: "b1", Name: "小盒", CooldownS: 0, ContextTurns: 500, Persona: "  gentle  "},
		{ID: "b2", Name: "小暖", CooldownS: 900, ContextTurns: 1000},
	}}.WithDefaults()

	first := cfg.Bots[0]
	if first.CooldownS != 0 {
		t.Fatalf("冷却 0 = 不限，不该被改成 %d", first.CooldownS)
	}
	if first.ContextTurns != 500 {
		t.Fatalf("上下文上限应是 500，实际 %d", first.ContextTurns)
	}
	if first.Persona != "gentle" {
		t.Fatalf("角色性格应去空白保留，实际 %q", first.Persona)
	}

	second := cfg.Bots[1]
	if second.CooldownS != 120 {
		t.Fatalf("冷却上限应是 120 秒，实际 %d", second.CooldownS)
	}
	if second.ContextTurns != 500 {
		t.Fatalf("上下文超过 500 应夹到 500，实际 %d", second.ContextTurns)
	}
}

// 标题栏固定工具有序去重、去空白；空结果写成 nil，JSON 不输出空数组。
func TestNormalizeTitlebarTools(t *testing.T) {
	got := NormalizeTitlebarTools([]string{" json ", "", "  ", "json", "calc", "calc", "portcheck"})
	want := []string{"json", "calc", "portcheck"}
	if len(got) != len(want) {
		t.Fatalf("归一化结果 = %v，想要 %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("第 %d 项 = %q，想要 %q", i, got[i], want[i])
		}
	}
	if NormalizeTitlebarTools([]string{"", "  "}) != nil {
		t.Fatal("空清单应归一化为 nil")
	}
	cfg := Default()
	cfg.UI.TitlebarTools = []string{"json", " json ", "calc"}
	applyDefaults(cfg)
	if len(cfg.UI.TitlebarTools) != 2 || cfg.UI.TitlebarTools[0] != "json" || cfg.UI.TitlebarTools[1] != "calc" {
		t.Fatalf("applyDefaults 未归一化标题栏工具：%v", cfg.UI.TitlebarTools)
	}
}

// 全局热键写法：别名/顺序/大小写都归一，裸按键与残缺写法判非法。
func TestNormalizeHotkey(t *testing.T) {
	for input, want := range map[string]string{
		" Ctrl + Alt + N ": "ctrl+alt+n",
		"alt+control+n":    "ctrl+alt+n",
		"shift+meta+f12":   "shift+meta+f12",
		"cmd+option+space": "alt+meta+space",
		"ctrl+shift+p":     "ctrl+shift+p",
	} {
		if got := NormalizeHotkey(input); got != want {
			t.Fatalf("NormalizeHotkey(%q) = %q，想要 %q", input, got, want)
		}
	}
	for _, bad := range []string{"", "n", "ctrl", "ctrl+", "ctrl+a+b", "ctrl+f25", "ctrl+中文", "hyper+n"} {
		if got := NormalizeHotkey(bad); got != "" {
			t.Fatalf("NormalizeHotkey(%q) = %q，应为空串", bad, got)
		}
	}
}

// 迷你面板热键的默认值与「用户关掉不复活」语义。
func TestMiniPanelHotkeyDefaults(t *testing.T) {
	def := Default().UI.MiniPanel
	if def.Hotkey != DefaultMiniPanelHotkey || !def.HotkeyEnabled {
		t.Fatalf("迷你面板默认热键不对: %+v", def)
	}
	// 旧配置没有 hotkey 字段：补默认并启用。
	cfg := &Config{}
	applyDefaults(cfg)
	if cfg.UI.MiniPanel.Hotkey != DefaultMiniPanelHotkey || !cfg.UI.MiniPanel.HotkeyEnabled {
		t.Fatalf("旧配置未补迷你面板热键: %+v", cfg.UI.MiniPanel)
	}
	// 显式关掉后再次归一化不能打开。
	cfg2 := &Config{UI: UIConfig{MiniPanel: MiniPanelConfig{
		Width: 340, Height: 460, Opacity: 0.92,
		Hotkey: DefaultMiniPanelHotkey, HotkeyEnabled: false,
	}}}
	applyDefaults(cfg2)
	if cfg2.UI.MiniPanel.HotkeyEnabled {
		t.Fatal("用户关掉的迷你面板热键被重新打开了")
	}
	// 手改配置写成非法组合：回落默认键。
	cfg3 := &Config{UI: UIConfig{MiniPanel: MiniPanelConfig{
		Width: 340, Height: 460, Opacity: 0.92,
		Hotkey: "ctrl+中文", HotkeyEnabled: true,
	}}}
	applyDefaults(cfg3)
	if cfg3.UI.MiniPanel.Hotkey != DefaultMiniPanelHotkey {
		t.Fatalf("非法热键未回落默认：%q", cfg3.UI.MiniPanel.Hotkey)
	}
}

func TestProxyConfigDefaults(t *testing.T) {
	c := ProxyConfig{}.WithDefaults()
	if c.Port != DefaultProxyPort || c.MaxRecords != DefaultProxyMaxRecords || c.BodyLimitKB != DefaultProxyBodyLimitKB {
		t.Fatalf("抓包默认值不对: %+v", c)
	}
	c = ProxyConfig{
		Port: 80, MaxRecords: 1, BodyLimitKB: 9999,
		Passthrough: []string{" a.com ", "", "a.com"},
	}.WithDefaults()
	if c.Port != 1024 || c.MaxRecords != 100 || c.BodyLimitKB != 1024 {
		t.Fatalf("越界值未夹取: %+v", c)
	}
	if len(c.Passthrough) != 1 || c.Passthrough[0] != "a.com" {
		t.Fatalf("透传域名未去空去重: %+v", c.Passthrough)
	}
	// 旧配置缺 proxy 段：回填默认值。
	cfg := &Config{}
	applyDefaults(cfg)
	if cfg.Proxy.Port != DefaultProxyPort || cfg.Proxy.MaxRecords != DefaultProxyMaxRecords {
		t.Fatalf("旧配置未回填抓包默认值: %+v", cfg.Proxy)
	}
	// 显式关闭 HTTPS 解密：不会被默认值翻回去。
	cfg = &Config{Proxy: ProxyConfig{DisableHTTPS: true}}
	applyDefaults(cfg)
	if !cfg.Proxy.DisableHTTPS {
		t.Fatal("显式 disableHttps 应保留")
	}
	if cfg.Proxy.Port != DefaultProxyPort {
		t.Fatalf("端口零值应回落默认: %d", cfg.Proxy.Port)
	}
}
