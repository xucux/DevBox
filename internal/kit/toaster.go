package kit

import (
	"strings"

	"github.com/vivaui/viva/ui"
)

// DrainErrorToast 把状态字段里的错误/提示文本转成一次性自动消失的 toast，并清空该字段。
//
// 在 View 声明期间调用（需在 ui.Toasts(c, &toaster) 之前）：错误只弹一次，不再在页面顶部
// 挂常驻 errorBar；字段清空后同一条错误再次写入会重新提示。字段本身仍可作为
// 操作是否失败的记录（测试/回滚判断可继续读它）。
func DrainErrorToast(toaster *ui.Toaster, text *string, kind ui.ToastKind) {
	if toaster == nil || text == nil {
		return
	}
	msg := strings.TrimSpace(*text)
	if msg == "" {
		return
	}
	*text = ""
	toaster.Show(msg, "", kind)
}

// ToasterOnce 按来源去重地把状态字段里的文本推入 toast，不清空状态字段。
//
// 给「错误既要内联显示、又要弹 toast」的工具页用：同一个来源的同一段错误只弹一次，
// 文本清空后记录会复位，之后同一错误再次出现仍会提示。
type ToasterOnce struct {
	shown map[any]string
}

// Show 在 text 非空且与上次已提示的不同时弹 toast 并返回 true。
func (o *ToasterOnce) Show(toaster *ui.Toaster, key any, text string, kind ui.ToastKind) bool {
	if toaster == nil {
		return false
	}
	msg := strings.TrimSpace(text)
	if msg == "" {
		if o.shown != nil {
			delete(o.shown, key)
		}
		return false
	}
	if o.shown == nil {
		o.shown = map[any]string{}
	}
	if o.shown[key] == msg {
		return false
	}
	o.shown[key] = msg
	toaster.Show(msg, "", kind)
	return true
}
