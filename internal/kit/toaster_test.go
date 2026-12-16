package kit

import (
	"testing"

	"github.com/vivaui/viva/ui"
)

func TestDrainErrorToastClearsAndShowsOnce(t *testing.T) {
	var toaster ui.Toaster
	text := "保存失败"
	DrainErrorToast(&toaster, &text, ui.ToastError)
	if text != "" {
		t.Fatalf("错误字段未清空: %q", text)
	}
	if toaster.Len() == 0 {
		t.Fatal("没有弹出 toast")
	}
	// 空字段再调用不应增加或报错。
	DrainErrorToast(&toaster, &text, ui.ToastError)
	if toaster.Len() != 1 {
		t.Fatalf("空字段不该重复弹: %d", toaster.Len())
	}
}

func TestToasterOnceDedupsUntilCleared(t *testing.T) {
	var toaster ui.Toaster
	var once ToasterOnce
	var errText string
	if once.Show(&toaster, &errText, errText, ui.ToastError) {
		t.Fatal("空文本不该弹 toast")
	}
	errText = "命令失败"
	if !once.Show(&toaster, &errText, errText, ui.ToastError) {
		t.Fatal("首次错误应弹 toast")
	}
	if once.Show(&toaster, &errText, errText, ui.ToastError) {
		t.Fatal("同一错误持续存在时不应每帧重复弹")
	}
	// 文本清空复位记录：同一错误再次出现要重新提示。
	once.Show(&toaster, &errText, "", ui.ToastError)
	if !once.Show(&toaster, &errText, errText, ui.ToastError) {
		t.Fatal("清空后同一错误再次出现应重新弹 toast")
	}
}
