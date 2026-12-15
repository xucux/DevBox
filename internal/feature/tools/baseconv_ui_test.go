package tools

import (
	"strings"
	"testing"
	"time"

	"github.com/vivaui/viva/app"
	"github.com/vivaui/viva/headless"

	"github.com/xucux/devbox/internal/kit"
)

// clickBaseAccess 点击页面上第 nth（0 起）个无障碍名恰为 label 的节点：
// 结果行里的「复制」「设为源」同名，用坐标区分行。
func clickBaseAccess(t *testing.T, s *headless.Session, label string, nth int) {
	t.Helper()
	var matches []app.AccessNode
	for _, node := range s.Access() {
		if node.Label == label {
			matches = append(matches, node)
		}
	}
	if len(matches) <= nth {
		t.Fatalf("无障碍节点里第 %d 个 %q 不存在（共 %d 个）", nth+1, label, len(matches))
	}
	b := matches[nth].Bounds
	if err := s.Click(b.X+b.Width/2, b.Y+b.Height/2); err != nil {
		t.Fatal(err)
	}
	if err := s.Wait(80 * time.Millisecond); err != nil {
		t.Fatal(err)
	}
}

// TestBaseConvertInputStates 覆盖空态、胶囊切换、其他浮层、实时换算、清空与错误保留上次结果。
func TestBaseConvertInputStates(t *testing.T) {
	f := newTestFeature(t)
	f.active = toolBase
	s := openToolPage(t, f, kit.ThemeMint, false, 1040, 900)
	i18n := f.deps.I18n

	if !s.HasText(i18n.T("tools.base.emptyTitle")) {
		t.Fatal("未输入时应显示空态占位与引导")
	}

	// 常用档胶囊：空态下 "16" 只对应胶囊。
	if err := s.ClickLabel("16"); err != nil {
		t.Fatalf("点 16 胶囊失败: %v", err)
	}
	if err := s.Wait(80 * time.Millisecond); err != nil {
		t.Fatal(err)
	}
	if f.base.from != 16 {
		t.Fatalf("点 16 胶囊后 from = %d，想要 16", f.base.from)
	}

	// 输入即换算：FF(16) → 十进 255。
	if err := s.ClickLabel(i18n.T("tools.base.fieldLabel")); err != nil {
		t.Fatalf("点输入框失败: %v", err)
	}
	if err := s.Type("FF"); err != nil {
		t.Fatal(err)
	}
	if err := s.Wait(80 * time.Millisecond); err != nil {
		t.Fatal(err)
	}
	if len(f.base.results) != 5 {
		t.Fatalf("FF 换算结果条数 = %d，想要 5", len(f.base.results))
	}
	if got := f.base.results[2]; got.Base != 10 || got.Value != "255" || got.Display != "255" {
		t.Fatalf("FF 的十进制结果 = %+v", got)
	}
	for _, want := range []string{"255", "= 3×8² + 7×8¹ + 7×8⁰"} {
		if !s.HasText(want) {
			t.Errorf("结果区缺少 %q", want)
		}
	}

	// 清空输入 → 回到空态。
	if err := s.ClickLabel(i18n.T("tools.base.clear")); err != nil {
		t.Fatalf("点清空失败: %v", err)
	}
	if err := s.Wait(80 * time.Millisecond); err != nil {
		t.Fatal(err)
	}
	if f.base.input != "" || len(f.base.results) != 0 || !s.HasText(i18n.T("tools.base.emptyTitle")) {
		t.Fatalf("清空后 input=%q results=%d 空态=%v", f.base.input, len(f.base.results), s.HasText(i18n.T("tools.base.emptyTitle")))
	}

	// 「其他 3–36」浮层选 12。
	if err := s.ClickLabel(i18n.T("tools.base.other")); err != nil {
		t.Fatalf("点其他失败: %v", err)
	}
	if err := s.Wait(80 * time.Millisecond); err != nil {
		t.Fatal(err)
	}
	if !f.base.otherOpen || !s.HasText(i18n.T("tools.base.otherTitle")) {
		t.Fatal("点「其他 3–36」后浮层应打开")
	}
	if err := s.ClickLabel("12"); err != nil {
		t.Fatalf("浮层里点 12 失败: %v", err)
	}
	if err := s.Wait(80 * time.Millisecond); err != nil {
		t.Fatal(err)
	}
	if f.base.from != 12 || f.base.otherOpen {
		t.Fatalf("选 12 后 from=%d otherOpen=%v", f.base.from, f.base.otherOpen)
	}
	if want := i18n.Tf("tools.base.otherActive", "base", "12"); !s.HasText(want) {
		t.Errorf("自定义进制下按钮应显示 %q", want)
	}

	// 切回 10 进制并输入非法字符 1G：就近报错，结果区为空。
	if err := s.ClickLabel("10"); err != nil {
		t.Fatalf("点 10 胶囊失败: %v", err)
	}
	if err := s.Wait(80 * time.Millisecond); err != nil {
		t.Fatal(err)
	}
	if f.base.from != 10 {
		t.Fatalf("点 10 胶囊后 from = %d", f.base.from)
	}
	if err := s.ClickLabel(i18n.T("tools.base.fieldLabel")); err != nil {
		t.Fatal(err)
	}
	if err := s.Type("1G"); err != nil {
		t.Fatal(err)
	}
	if err := s.Wait(80 * time.Millisecond); err != nil {
		t.Fatal(err)
	}
	if f.base.err == "" || !strings.Contains(f.base.err, "G") || len(f.base.results) != 0 {
		t.Fatalf("1G 应报错且无结果：err=%q results=%d", f.base.err, len(f.base.results))
	}
	if !s.HasText(f.base.err) {
		t.Errorf("输入框下方应显示错误 %q", f.base.err)
	}
	if !s.HasText(i18n.T("tools.base.fixInput")) {
		t.Error("无有效结果时结果区应提示修正输入")
	}

	// 清空后输入 255，再追加 G：保留上次有效结果并标「保留上次有效结果」。
	if err := s.ClickLabel(i18n.T("tools.base.clear")); err != nil {
		t.Fatal(err)
	}
	if err := s.Wait(80 * time.Millisecond); err != nil {
		t.Fatal(err)
	}
	if err := s.ClickLabel(i18n.T("tools.base.fieldLabel")); err != nil {
		t.Fatal(err)
	}
	if err := s.Type("255"); err != nil {
		t.Fatal(err)
	}
	if err := s.Wait(80 * time.Millisecond); err != nil {
		t.Fatal(err)
	}
	if len(f.base.results) != 5 {
		t.Fatalf("255 换算结果条数 = %d", len(f.base.results))
	}
	if err := s.Type("G"); err != nil {
		t.Fatal(err)
	}
	if err := s.Wait(80 * time.Millisecond); err != nil {
		t.Fatal(err)
	}
	if f.base.err == "" || len(f.base.results) != 5 {
		t.Fatalf("非法输入应报错并保留上次结果：err=%q results=%d", f.base.err, len(f.base.results))
	}
	if got := f.base.results[2]; got.Value != "255" {
		t.Fatalf("保留的十进制结果 = %q，想要 255", got.Value)
	}
	if !s.HasText(i18n.T("tools.base.stale")) {
		t.Error("错误态结果标题应标明保留上次有效结果")
	}
}

// TestBaseConvertCopyAndSetSource 覆盖行内复制、复制全部与「设为源」回填反查。
func TestBaseConvertCopyAndSetSource(t *testing.T) {
	f := newTestFeature(t)
	f.active = toolBase

	origCopy := baseCopyText
	var copied []string
	baseCopyText = func(text string) error {
		copied = append(copied, text)
		return nil
	}
	t.Cleanup(func() { baseCopyText = origCopy })

	s := openToolPage(t, f, kit.ThemeMint, false, 1040, 900)
	i18n := f.deps.I18n

	if err := s.ClickLabel(i18n.T("tools.base.fieldLabel")); err != nil {
		t.Fatal(err)
	}
	if err := s.Type("48879"); err != nil {
		t.Fatal(err)
	}
	if err := s.Wait(80 * time.Millisecond); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"1011 1110 1110 1111",
		"= 1×8⁵ + 3×8⁴ + 7×8³ + 3×8² + 5×8¹ + 7×8⁰",
		"= 4×10⁴ + 8×10³ + 8×10² + 7×10¹ + 9×10⁰",
		"= 11×16³ + 14×16² + 14×16¹ + 15×16⁰",
	} {
		if !s.HasText(want) {
			t.Errorf("结果区缺少 %q", want)
		}
	}

	// 行顺序 BIN/OCT/DEC/HEX/BASE36：第 4 个「复制」是十六进制行。
	clickBaseAccess(t, s, i18n.T("tools.copy"), 3)
	if len(copied) != 1 || copied[0] != "BEEF" {
		t.Fatalf("单行复制内容 = %v，想要 [BEEF]", copied)
	}
	if f.base.copiedBase != 16 {
		t.Fatalf("复制后行内反馈应在 16 进制行，实际 %d", f.base.copiedBase)
	}
	if !s.HasText(i18n.T("tools.base.copied")) {
		t.Error("复制后该行按钮应显示「已复制」")
	}

	// 复制全部：五行 `进制  原始值`（原始值不带分组空格）。
	if err := s.ClickLabel(i18n.T("tools.copyAll")); err != nil {
		t.Fatalf("点复制全部失败: %v", err)
	}
	if err := s.Wait(80 * time.Millisecond); err != nil {
		t.Fatal(err)
	}
	wantAll := "2  1011111011101111\n8  137357\n10  48879\n16  BEEF\n36  11PR"
	if len(copied) != 2 || copied[1] != wantAll {
		t.Fatalf("复制全部内容 = %v，想要 %q", copied, wantAll)
	}

	// 设为源：把十六进制行回填为输入值，源进制切到 16，数值保持 48879。
	clickBaseAccess(t, s, i18n.T("tools.base.setSource"), 3)
	if f.base.from != 16 || f.base.input != "BEEF" {
		t.Fatalf("设为源后 from=%d input=%q，想要 16 / BEEF", f.base.from, f.base.input)
	}
	if len(f.base.results) != 5 {
		t.Fatalf("设为源后结果条数 = %d", len(f.base.results))
	}
	if got := f.base.results[2]; got.Base != 10 || got.Value != "48879" {
		t.Fatalf("设为源后十进制结果 = %+v，想要 48879", got)
	}
	if !s.HasText(i18n.Tf("tools.base.sourceValue", "value", "BEEF", "bits", "16")) {
		t.Error("设为源后标题应显示源值 BEEF 与 16 位二进制")
	}
}
