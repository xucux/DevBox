package env

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/headless"
	"github.com/vivaui/viva/ui"

	"github.com/xucux/devbox/internal/kit"
)

func TestSaveHostsWritesSnapshotAndFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "hosts")
	old := "127.0.0.1 localhost\n"
	if err := os.WriteFile(path, []byte(old), 0o644); err != nil {
		t.Fatal(err)
	}
	backups := OpenBackups(filepath.Join(dir, "backups"))
	f := testFeature(t, newFakeStore(), backups)
	f.hostsPath = path
	f.hostsOriginal = old
	f.hostsText = old + "10.0.0.8 dev.local\n"
	f.hostsWritable = true

	f.saveHosts()
	if f.err != "" {
		t.Fatalf("saveHosts failed: %s", f.err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(raw) != f.hostsText {
		t.Fatalf("file = %q, want %q", raw, f.hostsText)
	}
	if f.hostsOriginal != f.hostsText {
		t.Fatalf("original was not updated: %q", f.hostsOriginal)
	}

	list, err := backups.List()
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 {
		t.Fatalf("snapshots = %d, want 1", len(list))
	}
	if list[0].Scope != "hosts" || list[0].Variable != "hosts" || list[0].FilePath != path {
		t.Fatalf("snapshot = %+v", list[0])
	}
}

func TestSaveHostsRefusesReadOnly(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "hosts")
	old := "127.0.0.1 localhost\n"
	if err := os.WriteFile(path, []byte(old), 0o644); err != nil {
		t.Fatal(err)
	}
	backups := OpenBackups(filepath.Join(dir, "backups"))
	f := testFeature(t, newFakeStore(), backups)
	f.hostsPath = path
	f.hostsOriginal = old
	f.hostsText = old + "10.0.0.8 dev.local\n"
	f.hostsWritable = false

	f.saveHosts()
	if f.err == "" {
		t.Fatal("expected a permission error")
	}
	raw, _ := os.ReadFile(path)
	if string(raw) != old {
		t.Fatalf("file changed despite read-only: %q", raw)
	}
	list, _ := backups.List()
	if len(list) != 0 {
		t.Fatalf("snapshot should not be written: %+v", list)
	}
}

func TestSaveHostsWithoutChangesIsNoop(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "hosts")
	old := "127.0.0.1 localhost\n"
	if err := os.WriteFile(path, []byte(old), 0o644); err != nil {
		t.Fatal(err)
	}
	backups := OpenBackups(filepath.Join(dir, "backups"))
	f := testFeature(t, newFakeStore(), backups)
	f.hostsPath = path
	f.hostsOriginal = old
	f.hostsText = old
	f.hostsWritable = true

	f.saveHosts()
	if f.err != "" {
		t.Fatalf("unexpected error: %s", f.err)
	}
	list, _ := backups.List()
	if len(list) != 0 {
		t.Fatalf("snapshot should not be written: %+v", list)
	}
}

func TestApplySnapshotRestoresHosts(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "hosts")
	if err := os.WriteFile(path, []byte("new content\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	s := Snapshot{
		Scope: "hosts", Variable: "hosts", FilePath: path,
		OldValue: "old content\n", NewValue: "new content\n",
	}
	if err := ApplySnapshot(s, nil); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(raw) != "old content\n" {
		t.Fatalf("restored = %q", raw)
	}
}

func TestHostsFilePath(t *testing.T) {
	path := hostsFilePath()
	if path == "" || !filepath.IsAbs(path) {
		t.Fatalf("hostsFilePath = %q", path)
	}
	if runtime.GOOS == "linux" && path != "/etc/hosts" {
		t.Fatalf("linux hosts path = %q", path)
	}
}

// hostsReadonlyFeature 构造停在 Hosts tab、只有只读权限的环境页（不触发真实平台读取）。
func hostsReadonlyFeature(t *testing.T, relaunch func()) *Feature {
	t.Helper()
	i18n, err := kit.NewI18n(kit.LangZH)
	if err != nil {
		t.Fatal(err)
	}
	f := New(Deps{I18n: i18n, RelaunchElevated: relaunch})
	f.loaded = true
	f.tab = tabHosts
	f.hostsPath = filepath.Join(t.TempDir(), "hosts")
	f.hostsText = "127.0.0.1 localhost\n"
	f.hostsOriginal = f.hostsText
	f.hostsLoaded = true
	f.hostsWritable = false
	return f
}

// openHostsSession 用无头会话渲染 Hosts tab。
func openHostsSession(t *testing.T, f *Feature) *headless.Session {
	t.Helper()
	theme := kit.Build(kit.ThemeDeepSeek, false)
	page := ui.NewPage(ui.PageConfig{
		View:  func(c ui.C) { ui.Column(c).Width(1020).FillHeight().Children(func() { f.View(c) }) },
		Theme: &theme,
	})
	session, err := headless.Open(ui.Configure(page, app.Config{Title: "env-hosts", Width: 1020, Height: 640}), nil, headless.Options{Scale: 1})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(session.Close)
	if err := session.Wait(100 * time.Millisecond); err != nil {
		t.Fatal(err)
	}
	if err := session.Frame(); err != nil {
		t.Fatal(err)
	}
	return session
}

// TestHostsViewRelaunchElevated 验证写不了 hosts 时给出站内提权入口，点击会发起提权重启。
func TestHostsViewRelaunchElevated(t *testing.T) {
	relaunched := 0
	f := hostsReadonlyFeature(t, func() { relaunched++ })
	session := openHostsSession(t, f)

	if !session.HasText("当前进程没有写入权限") {
		t.Fatal("只读状态应显示权限提示")
	}
	if !session.HasText("以管理员身份重启") {
		t.Fatal("平台支持提权时应显示「以管理员身份重启」")
	}
	if err := session.ClickLabel("以管理员身份重启"); err != nil {
		t.Fatal(err)
	}
	if err := session.Frame(); err != nil {
		t.Fatal(err)
	}
	if relaunched != 1 {
		t.Fatalf("点击「以管理员身份重启」应回调一次，得到 %d", relaunched)
	}
}

// TestHostsViewHidesRelaunchWhenUnsupported 验证已提权或非 Windows 平台（未注入提权入口）时
// 只保留提示文案，不出现点不动的按钮。
func TestHostsViewHidesRelaunchWhenUnsupported(t *testing.T) {
	f := hostsReadonlyFeature(t, nil)
	session := openHostsSession(t, f)

	if !session.HasText("当前进程没有写入权限") {
		t.Fatal("只读状态应显示权限提示")
	}
	if session.HasText("以管理员身份重启") {
		t.Fatal("没有提权入口时不应显示「以管理员身份重启」")
	}
}
