package proxy

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/vivaui/viva/ui"
)

func TestProxySearchShortcutAndDeleteKey(t *testing.T) {
	env := newTestFeature(t)
	f := env.f
	s := openProxyPage(t, f, true, 1120, 760)

	if err := s.ClickLabel("开始抓包"); err != nil {
		t.Fatal(err)
	}
	_ = s.Frame()
	f.store.Add(sampleFlow())
	second := sampleFlow()
	second.Path = "/v1/other"
	second.URL = "http://api.example.com/v1/other"
	second.Query = ""
	f.store.Add(second)
	_ = s.Frame()

	// Ctrl/⌘+F 聚焦搜索框，之后输入直接进入搜索词并触发过滤。
	if handled, err := s.Driver().ShortcutChord(ui.Primary, 'f'); err != nil || !handled {
		t.Fatalf("搜索快捷键未处理: handled=%v err=%v", handled, err)
	}
	if err := s.Type("nomatch"); err != nil {
		t.Fatal(err)
	}
	_ = s.Frame()
	if f.search != "nomatch" || !s.HasText("没有匹配的请求") {
		t.Fatalf("Ctrl+F 后输入应进入搜索框: search=%q", f.search)
	}
	f.search = ""
	_ = s.Frame()

	// 选中一行后按 Delete：只移除选中的那一条。
	if err := s.ClickLabel("GET http://api.example.com/v1/other"); err != nil {
		t.Fatalf("点击请求行失败: %v", err)
	}
	_ = s.Frame()
	if f.selectedID == 0 {
		t.Fatal("应选中一行")
	}
	if err := s.Keys("delete"); err != nil {
		t.Fatal(err)
	}
	_ = s.Frame()
	if f.store.Count() != 1 || f.selectedID != 0 {
		t.Fatalf("Delete 应移除选中记录: count=%d selected=%d", f.store.Count(), f.selectedID)
	}
	if !s.HasText("api.example.com/v1/users") {
		t.Fatal("未选中的记录应保留")
	}
}

func TestProxyMoreMenuAndExportHAR(t *testing.T) {
	env := newTestFeature(t)
	f := env.f
	s := openProxyPage(t, f, true, 1120, 760)
	_ = s.Frame()
	f.store.Add(sampleFlow())
	f.store.Add(sampleFlow())
	_ = s.Frame()
	// 选中一行，让「复制 URL」菜单项可用（禁用项不产生可点击节点）。
	if err := s.ClickLabel("GET http://api.example.com/v1/users?page=2"); err != nil {
		t.Fatalf("点击请求行失败: %v", err)
	}
	_ = s.Frame()

	if err := s.ClickLabel("更多操作"); err != nil {
		t.Fatalf("找不到更多操作按钮: %v", err)
	}
	_ = s.Frame()
	for _, want := range []string{"复制 URL", "导出 HAR…", "清空"} {
		if _, ok := s.Hit(want); !ok {
			t.Errorf("更多菜单缺少 %q", want)
		}
	}
	_ = s.Keys("escape")
	_ = s.Frame()

	path := filepath.Join(t.TempDir(), "out.har")
	if err := f.exportHARTo(path); err != nil {
		t.Fatalf("导出 HAR 失败: %v", err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var decoded struct {
		Log struct {
			Version string `json:"version"`
			Entries []struct {
				Request struct {
					Method string `json:"method"`
					URL    string `json:"url"`
				} `json:"request"`
			} `json:"entries"`
		} `json:"log"`
	}
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatalf("导出的 HAR 不是合法 JSON: %v", err)
	}
	if decoded.Log.Version != "1.2" || len(decoded.Log.Entries) != 2 {
		t.Fatalf("HAR 内容不对: version=%q entries=%d", decoded.Log.Version, len(decoded.Log.Entries))
	}
	if decoded.Log.Entries[0].Request.Method != "GET" ||
		decoded.Log.Entries[0].Request.URL != "http://api.example.com/v1/users?page=2" {
		t.Fatalf("HAR entry 不对: %+v", decoded.Log.Entries[0].Request)
	}
}

func TestProxyHostContextMenuOnlyHost(t *testing.T) {
	env := newTestFeature(t)
	f := env.f
	s := openProxyPage(t, f, true, 1120, 760)

	if err := s.ClickLabel("开始抓包"); err != nil {
		t.Fatal(err)
	}
	_ = s.Frame()
	f.store.Add(sampleFlow())
	other := sampleFlow()
	other.Host = "cdn.example.com"
	other.Path = "/a.js"
	other.URL = "http://cdn.example.com/a.js"
	other.Query = ""
	f.store.Add(other)
	_ = s.Frame()

	if err := s.ClickLabel("域名列表"); err != nil {
		t.Fatal(err)
	}
	_ = s.Frame()
	if f.listTab != listTabHosts {
		t.Fatal("应切到域名列表 tab")
	}
	if err := s.RightClickLabel("api.example.com"); err != nil {
		t.Fatalf("右键域名失败: %v", err)
	}
	_ = s.Frame()
	if _, ok := s.Hit("只看此域名"); !ok {
		t.Fatal("域名右键菜单缺少「只看此域名」")
	}
	if err := s.ClickLabel("只看此域名"); err != nil {
		t.Fatal(err)
	}
	_ = s.Frame()
	if f.listTab != listTabAll || f.hostFilter != "api.example.com" {
		t.Fatalf("只看此域名未生效: tab=%d host=%q", f.listTab, f.hostFilter)
	}
	if !s.HasText("域名：api.example.com") {
		t.Fatal("应显示域名筛选条")
	}
}

func TestProxyStrictUpstreamSetting(t *testing.T) {
	env := newTestFeature(t)
	f := env.f
	s := openProxyPage(t, f, true, 1120, 760)

	if err := s.ClickLabel("设置"); err != nil {
		t.Fatal(err)
	}
	_ = s.Frame()
	if !s.HasText("严格校验上游证书") {
		t.Fatal("设置弹窗缺少严格校验上游证书开关")
	}
	f.formStrict = true
	f.saveSettings()
	_ = s.Frame()
	if !f.deps.Cfg.Proxy.StrictUpstream {
		t.Fatal("严格校验开关未写入配置")
	}
	f.openSettings()
	_ = s.Frame()
	if !f.formStrict {
		t.Fatal("重新打开设置应回填严格校验状态")
	}
	if !s.HasText("严格校验上游证书") {
		t.Fatal("重新打开设置弹窗未渲染")
	}
}
