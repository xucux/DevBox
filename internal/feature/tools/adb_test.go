package tools

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestParseADBDevices(t *testing.T) {
	out := "List of devices attached\n" +
		"R58M123ABC\tdevice product:rubens model:Redmi_13C device:rubens transport_id:1\n" +
		"XYZ999\tunauthorized usb:1-1\n" +
		"* daemon started successfully\n"

	devices := parseADBDevices(out)
	if len(devices) != 2 {
		t.Fatalf("devices = %d, want 2: %+v", len(devices), devices)
	}
	if devices[0].Serial != "R58M123ABC" || devices[0].State != "device" {
		t.Fatalf("first device = %+v", devices[0])
	}
	if devices[0].Model != "Redmi 13C" {
		t.Fatalf("model = %q, want Redmi 13C", devices[0].Model)
	}
	if devices[1].State != "unauthorized" {
		t.Fatalf("second device = %+v", devices[1])
	}
}

func TestParsePackageList(t *testing.T) {
	out := "package:com.android.settings\r\npackage:com.miui.dmregservice\npackage:\n"
	set := parsePackageList(out)
	if !set["com.android.settings"] || !set["com.miui.dmregservice"] {
		t.Fatalf("parsePackageList = %+v", set)
	}
	if set[""] {
		t.Fatal("empty package name should be ignored")
	}
}

func TestBuildCheckRowsStates(t *testing.T) {
	installed := map[string]bool{
		"com.mobiletools.systemhelper": true,
		"com.miui.dmregservice":        true,
	}
	disabled := map[string]bool{"com.miui.dmregservice": true}
	all := map[string]bool{
		"com.mobiletools.systemhelper": true,
		"com.miui.dmregservice":        true,
		"com.xiaomi.registration":      true,
	}

	rows := buildCheckRows("Xiaomi", installed, disabled, all)
	byPkg := map[string]adbCheckRow{}
	for _, row := range rows {
		byPkg[row.pkg] = row
	}

	if got := byPkg["com.mobiletools.systemhelper"]; got.state != adbStateActive || got.action != adbActionUninstall {
		t.Fatalf("systemhelper = %+v", got)
	}
	if got := byPkg["com.miui.dmregservice"]; got.state != adbStateDisabled || got.action != adbActionEnable {
		t.Fatalf("dmregservice = %+v", got)
	}
	if got := byPkg["com.xiaomi.registration"]; got.state != adbStateUninstalled || got.action != adbActionInstall {
		t.Fatalf("xiaomi registration = %+v", got)
	}
	if got := byPkg["com.vivo.devicereg"]; got.state != adbStateMissing || got.action != adbActionNone {
		t.Fatalf("vivo = %+v", got)
	}
}

func TestPreferredActionByBrand(t *testing.T) {
	oppo := adbCheckPackage{pkg: "com.coloros.regservice", defaultAction: adbActionDisable}
	if got := preferredAction("OPPO", oppo); got != adbActionDisable {
		t.Fatalf("OPPO = %q, want disable", got)
	}
	if got := preferredAction("Xiaomi", oppo); got != adbActionUninstall {
		t.Fatalf("Xiaomi = %q, want uninstall", got)
	}
	if got := preferredAction("HUAWEI", oppo); got != adbActionDisable {
		t.Fatalf("Huawei = %q, want disable", got)
	}

	vivo := adbCheckPackage{pkg: "com.vivo.devicereg", defaultAction: adbActionNone}
	if got := preferredAction("Xiaomi", vivo); got != adbActionNone {
		t.Fatalf("vivo on Xiaomi = %q, want none", got)
	}
}

func TestADBCheckActionArgsOnlyCatalogPackages(t *testing.T) {
	args, ok := adbCheckActionArgs("com.mobiletools.systemhelper", adbActionUninstall)
	if !ok {
		t.Fatal("uninstall action rejected")
	}
	want := []string{"shell", "pm", "uninstall", "-k", "--user", "0", "com.mobiletools.systemhelper"}
	if !reflect.DeepEqual(args, want) {
		t.Fatalf("args = %v, want %v", args, want)
	}

	enable, ok := adbCheckActionArgs("com.miui.dmregservice", adbActionEnable)
	if !ok || !reflect.DeepEqual(enable, []string{"shell", "pm", "enable", "com.miui.dmregservice"}) {
		t.Fatalf("enable args = %v, ok = %v", enable, ok)
	}

	if _, ok := adbCheckActionArgs("com.example.unknown", adbActionUninstall); ok {
		t.Fatal("unknown package must be rejected")
	}
	if _, ok := adbCheckActionArgs("com.mobiletools.systemhelper", "shell"); ok {
		t.Fatal("unknown action must be rejected")
	}
}

func TestPickADBDevice(t *testing.T) {
	devices := []adbDevice{
		{Serial: "offline-1", State: "offline"},
		{Serial: "ready-1", State: "device"},
	}
	if got := pickADBDevice(devices, ""); got != "ready-1" {
		t.Fatalf("pick = %q, want ready-1", got)
	}
	if got := pickADBDevice(devices, "offline-1"); got != "offline-1" {
		t.Fatalf("keep selection = %q", got)
	}
	if got := pickADBDevice(nil, "old"); got != "" {
		t.Fatalf("empty devices = %q", got)
	}
}

func TestResolveADBFromAndroidHome(t *testing.T) {
	root := t.TempDir()
	platformTools := filepath.Join(root, "platform-tools")
	if err := os.MkdirAll(platformTools, 0o755); err != nil {
		t.Fatal(err)
	}
	binary := filepath.Join(platformTools, adbBinary())
	if err := os.WriteFile(binary, []byte("fake"), 0o755); err != nil {
		t.Fatal(err)
	}

	t.Setenv("PATH", filepath.Join(root, "empty-path"))
	t.Setenv("ANDROID_HOME", root)
	t.Setenv("ANDROID_SDK_ROOT", "")

	got, err := resolveADB()
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Clean(got) != filepath.Clean(binary) {
		t.Fatalf("resolveADB = %q, want %q", got, binary)
	}
}

func TestResolveADBMissing(t *testing.T) {
	root := t.TempDir()
	t.Setenv("PATH", filepath.Join(root, "empty-path"))
	t.Setenv("ANDROID_HOME", "")
	t.Setenv("ANDROID_SDK_ROOT", "")
	// 屏蔽常见 SDK 回退目录，避免开发机上的真实安装影响结果。
	t.Setenv("LOCALAPPDATA", root)
	t.Setenv("HOME", root)
	t.Setenv("USERPROFILE", root)

	if _, err := resolveADB(); err == nil {
		t.Fatal("expected an error when adb is unavailable")
	}
}
