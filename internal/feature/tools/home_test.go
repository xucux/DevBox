package tools

import (
	"slices"
	"testing"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/headless"
	"github.com/vivaui/viva/ui"

	"github.com/xucux/devbox/internal/core/handoff"
	"github.com/xucux/devbox/internal/kit"
)

func TestToolSearch(t *testing.T) {
	f := newTestFeature(t)
	for _, tc := range []struct {
		lang  kit.Lang
		query string
		want  []toolID
	}{
		{kit.LangZH, "  BaSe64  ", []toolID{toolEncoding, toolImage}},
		{kit.LangZH, "regex", []toolID{toolRegex}},
		{kit.LangZH, "捕获组", []toolID{toolRegex}},
		{kit.LangEN, "NETWORK TOOLS", []toolID{toolCurl, toolPort, toolSubnet}},
		{kit.LangEN, "qr code", []toolID{toolQR}},
		{kit.LangEN, "not-a-tool", nil},
	} {
		f.deps.I18n.SetLang(tc.lang)
		f.query = tc.query
		groups, count := f.matchingTools()
		var got []toolID
		for group, indices := range groups {
			for _, idx := range indices {
				if toolCatalog[idx].group != group {
					t.Fatalf("工具 %s 分组错位", toolCatalog[idx].id)
				}
				got = append(got, toolCatalog[idx].id)
			}
		}
		if count != len(tc.want) || !slices.Equal(got, tc.want) {
			t.Errorf("搜索 %q 得到 %v（%d 项），想要 %v", tc.query, got, count, tc.want)
		}
	}
	f.query = "  "
	if _, count := f.matchingTools(); count != len(toolCatalog) {
		t.Fatal("空白查询应展示完整目录")
	}
}

// 工具页的真实背景由外壳提供，独立测试也分开页面与卡片的底色。
func openToolPage(t *testing.T, f *Feature, themeID kit.ThemeID, dark bool, width, height int) *headless.Session {
	t.Helper()
	theme := kit.Build(themeID, dark)
	page := ui.NewPage(ui.PageConfig{Theme: &theme, View: func(c ui.C) {
		ui.Column(c).Fill().Background(kit.PageSurface(themeID, dark)).Children(func() { f.View(c) })
	}})
	cfg := ui.Configure(page, app.Config{Title: "tools", Width: width, Height: height})
	s, err := headless.Open(cfg, nil, headless.Options{Scale: 1})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(s.Close)
	return s
}

func TestToolHomeNavigation(t *testing.T) {
	f := newTestFeature(t)
	s := openToolPage(t, f, kit.ThemeDeepSeek, false, 690, 520)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(s.Scroll(gfx.ScrollEvent{X: 150, Y: 300, DeltaY: 2000, Precise: true}))
	if _, ok := s.Hit("颜色工具"); !ok {
		t.Fatal("小窗口滚动到底部后应能访问最后一个工具")
	}
	must(s.ClickLabel("搜索工具名称或说明"))
	must(s.Type("生成"))
	must(s.Keys("enter")) // 多个匹配项，应留在首页让用户选择。
	must(s.ClickLabel("雪花 ID"))
	if f.active != toolSnow {
		t.Fatal("筛选后打开了错误的工具")
	}
	must(s.ClickLabel("← 返回"))
	if f.active != toolHome || f.query != "生成" || s.HasText("网络工具") {
		t.Fatal("返回时应保留搜索词并隐藏无匹配分组")
	}
	must(s.ClickLabel("清空搜索"))
	if _, ok := s.Hit("JSON 查看/编辑"); !ok || f.query != "" {
		t.Fatal("清空后应恢复全部工具并回到顶部")
	}
	must(s.Type("not-a-tool"))
	if !s.HasText("没有找到匹配的工具") {
		t.Fatal("无结果时应提供反馈")
	}
	must(s.ClickLabel("显示全部工具"))
	if handled, err := s.Driver().ShortcutChord(ui.Primary, 'f'); err != nil || !handled {
		t.Fatalf("找不到搜索快捷键 %v", err)
	}
	must(s.Type("password"))
	must(s.Keys("enter"))
	if _, ok := s.Hit("← 返回"); !ok || f.active != toolPassword {
		t.Fatal("回车应打开唯一匹配的工具")
	}
	must(f.Receive(handoff.Payload{Text: "hello"}))
	if f.active != toolEncoding || f.enc.tab != encTabBase64 || f.enc.output != "aGVsbG8=" {
		t.Fatal("工具筛选不应影响剪贴板带入")
	}
}

// TestToolGrid 验证跨列布局在窄、常规和宽窗口都保留完整且可点击的工具入口。
func TestToolGrid(t *testing.T) {
	f := newTestFeature(t)
	f.deps.I18n.SetLang(kit.LangEN)
	s := openToolPage(t, f, kit.ThemeMint, false, 690, 1300)
	for _, width := range []int{690, 980, 1280} {
		if err := s.Resize(width, 1300); err != nil {
			t.Fatal(err)
		}
		for _, tool := range toolCatalog {
			label := f.deps.I18n.T(tool.titleKey)
			hit, ok := s.Hit(label)
			if !ok || hit.Label != label || hit.Bounds.X < 0 || hit.Bounds.X+hit.Bounds.Width > float32(width) {
				t.Errorf("宽度 %d 下工具 %s 被遮挡或越界", width, label)
			}
		}
	}
}
