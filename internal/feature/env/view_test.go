package env

import (
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/xucux/devbox/internal/core"
	"github.com/xucux/devbox/internal/kit"
	"github.com/xucux/devbox/internal/platform"
)

func testFeature(t *testing.T, store Store, backups *BackupStore) *Feature {
	t.Helper()
	i18n, err := kit.NewI18n(kit.LangZH)
	if err != nil {
		t.Fatal(err)
	}
	return New(Deps{I18n: i18n, Store: store, Backups: backups, HomeDir: t.TempDir()})
}

// TestApplySwitchJDKWritesUserEnvAndSnapshots 切换 JDK 时 JAVA_HOME 与 Path 必须落盘，
// 且先存快照（两条）。
//
// 🔴 这里**不能写死 "Path" 与 `C:\oldjdk`**：Path 的变量名、bin 条目的写法都按平台走
// （Windows：`Path` + `%JAVA_HOME%\bin`，只改 JAVA_HOME 就够；Linux：`PATH` + 绝对路径
// `$JDK/bin`）。写死字符串只能在本机 Windows 通过 —— Linux 门禁上代码写的是 `PATH`，
// 断言却读 `Path`，拿到的永远是旧值（2026-12-09 的 CI 就挂在这里）。
func TestApplySwitchJDKWritesUserEnvAndSnapshots(t *testing.T) {
	root := t.TempDir()
	oldHome := filepath.Join(root, "oldjdk")
	newHome := filepath.Join(root, "newjdk")
	oldBin := filepath.Join(oldHome, "bin")
	tools := filepath.Join(root, "Tools")
	oldPath := strings.Join([]string{oldBin, tools}, ";")
	pathName := pathVariableName()

	store := newFakeStore()
	store.sep = ";"
	store.mustSet(platform.EnvUser, "JAVA_HOME", oldHome, false)
	store.mustSet(platform.EnvUser, pathName, oldPath, true)

	backups := OpenBackups(t.TempDir())
	f := testFeature(t, store, backups)
	f.javaHome = platform.EnvVar{Name: "JAVA_HOME", Value: oldHome}
	f.pathUser = platform.EnvVar{Name: pathName, Value: oldPath, Expandable: true}
	f.vars = map[string]string{"JAVA_HOME": oldHome}
	f.switchJDK = JDK{Home: newHome, Version: "21.0.2"}

	f.applySwitchJDK()
	if f.err != "" {
		t.Fatalf("applySwitchJDK failed: %s", f.err)
	}

	javaHome, _ := store.Read(platform.EnvUser, "JAVA_HOME")
	if javaHome.Value != newHome {
		t.Fatalf("JAVA_HOME = %q, want %q", javaHome.Value, newHome)
	}
	path, _ := store.Read(platform.EnvUser, pathName)
	wantPath := strings.Join([]string{javaBinEntry(newHome), tools}, ";")
	if path.Value != wantPath {
		t.Fatalf("Path = %q, want %q", path.Value, wantPath)
	}
	if strings.Contains(strings.ToLower(path.Value), strings.ToLower(oldBin)) {
		t.Fatalf("old JDK bin entry was not removed: %q", path.Value)
	}

	list, err := backups.List()
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 2 {
		t.Fatalf("snapshots = %d, want 2", len(list))
	}
	var pathSnap *Snapshot
	for i := range list {
		if list[i].Variable == pathName {
			pathSnap = &list[i]
		}
	}
	if pathSnap == nil {
		t.Fatalf("no Path snapshot in %+v", list)
	}

	// 回滚 Path 快照应恢复旧值。
	if err := ApplySnapshot(*pathSnap, store); err != nil {
		t.Fatal(err)
	}
	restored, _ := store.Read(platform.EnvUser, pathName)
	if restored.Value != oldPath {
		t.Fatalf("restored Path = %q, want %q", restored.Value, oldPath)
	}
}

func TestNextPathWithPnpm(t *testing.T) {
	f := testFeature(t, newFakeStore(), OpenBackups(t.TempDir()))
	f.pathUser = platform.EnvVar{Name: "Path", Missing: true}

	raw, changed, _ := f.nextPathWithPnpm("/pnpm")
	if !changed {
		t.Fatal("expected a changed Path")
	}
	if raw != pnpmPathEntry() {
		t.Fatalf("raw = %q, want %q", raw, pnpmPathEntry())
	}

	f.pathUser = platform.EnvVar{Name: "Path", Value: raw}
	if _, changed, _ = f.nextPathWithPnpm("/pnpm"); changed {
		t.Fatal("Path already contains PNPM_HOME, should not change")
	}
}

func TestApplyPathSystemWithoutElevationIsRefused(t *testing.T) {
	store := newFakeStore()
	f := testFeature(t, store, OpenBackups(t.TempDir()))
	f.pathScope = platform.EnvSystem
	f.elevated = false
	f.pathEntries = []string{`C:\Added`}
	f.pathOriginal = nil
	f.pathSaveOpen = true

	f.applyPath()
	if f.err == "" {
		t.Fatal("expected an error for system Path without elevation")
	}
	if len(store.writes) != 0 {
		t.Fatalf("store was written despite read-only: %v", store.writes)
	}
}

func TestScanIncludesManualJDK(t *testing.T) {
	root := t.TempDir()
	home := makeJDK(t, root, "manual-jdk", "11.0.22")
	found := scanJDKsWithRoots(runtime.GOOS, "", []string{home}, nil)
	for _, jdk := range found {
		if normalizePathKey(jdk.Home, runtime.GOOS) == normalizePathKey(home, runtime.GOOS) && jdk.Source == "manual" {
			return
		}
	}
	t.Fatalf("manual JDK not found: %+v", found)
}

func TestAddJDKPersistsToConfig(t *testing.T) {
	root := t.TempDir()
	home := makeJDK(t, root, "manual-jdk", "11.0.22")
	cfg := core.Default()
	saved := false

	i18n, err := kit.NewI18n(kit.LangZH)
	if err != nil {
		t.Fatal(err)
	}
	f := New(Deps{
		I18n: i18n, Store: newFakeStore(), Backups: OpenBackups(t.TempDir()),
		HomeDir: t.TempDir(), Cfg: cfg,
		SaveConfig: func() error { saved = true; return nil },
	})
	f.addJDKText = home
	f.addJDK()

	if len(f.jdks) != 1 {
		t.Fatalf("jdks = %+v", f.jdks)
	}
	if !saved {
		t.Fatal("config was not saved")
	}
	if len(cfg.Env.ManualJDKs) != 1 {
		t.Fatalf("ManualJDKs = %+v", cfg.Env.ManualJDKs)
	}
}

func TestAddPathEntryRejectsDuplicate(t *testing.T) {
	f := testFeature(t, newFakeStore(), OpenBackups(t.TempDir()))
	f.pathEntries = []string{`C:\Tools`}
	f.newEntry = `C:\Tools`
	f.addPathEntry()
	if len(f.pathEntries) != 1 {
		t.Fatalf("duplicate was added: %+v", f.pathEntries)
	}
	if f.newEntry == "" {
		t.Fatal("duplicate input should stay for the user to fix")
	}
}
