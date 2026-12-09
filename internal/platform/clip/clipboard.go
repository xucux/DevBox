// Package clip 封装系统剪贴板。
//
// 独立成包的原因见 fixdoc/2026-12-06-平台包测试二进制异常退出.md：
// viva/app 与 golang.org/x/sys/windows 同包时，Go 1.27 的 PIE 测试二进制会在
// init 阶段以 0xffffffff 退出。拆开后 internal/platform 只依赖 x/sys。
//
// 业务代码只调本包，不直接引框架的 app 包，也不碰 Win32。
// 文本/图片/文件三条通道都是 Viva 原生能力（capabilities_native 全量声明）；
// 监听在 GTK/Wayland 等环境可能不可用，调用方要按错误降级而不是当致命错误。
package clip

import (
	vivaapp "github.com/vivaui/viva/app"
)

// ClipboardText 读取剪贴板文本；剪贴板没有文本时返回空串与错误。
func ClipboardText() (string, error) { return vivaapp.ClipboardText() }

// SetClipboardText 写入剪贴板文本。
func SetClipboardText(value string) error { return vivaapp.SetClipboardText(value) }

// ClipboardFiles 读取剪贴板里的文件路径（资源管理器「复制」的那批文件）。
func ClipboardFiles() ([]string, error) { return vivaapp.ClipboardFiles() }

// SetClipboardFiles 把一批路径以「文件」形式放到剪贴板，资源管理器可直接粘贴。
func SetClipboardFiles(paths []string) error { return vivaapp.SetClipboardFiles(paths) }

// MaxClipboardFiles 是一次能放到剪贴板的最多路径数。
const MaxClipboardFiles = vivaapp.MaxClipboardFiles

// ClipboardHasImage 报告剪贴板是否持有位图。
func ClipboardHasImage() bool { return vivaapp.HasClipboardImage() }

// ClipboardImagePNG 把剪贴板位图读成 PNG 字节。
func ClipboardImagePNG() ([]byte, error) { return vivaapp.ClipboardImagePNG() }

// MaxClipboardImageBytes 是框架能返回的最大 PNG 字节数（超出的图读不出来）。
const MaxClipboardImageBytes = vivaapp.MaxClipboardImageBytes

// ErrClipboardImageTooLarge 表示剪贴板图片超过 MaxClipboardImageBytes。
var ErrClipboardImageTooLarge = vivaapp.ErrTooLarge

// SetClipboardImagePNG 把 PNG 字节放到剪贴板。
func SetClipboardImagePNG(png []byte) error { return vivaapp.SetClipboardImage(png) }

// WatchClipboard 订阅系统剪贴板变化；回调在未定义的线程上执行，只能转发。
//
// 返回的错误包装 ErrUnsupported 时表示本平台无法监听（例如 GTK on Wayland），
// 剪贴板读写本身仍可用，调用方应降级为「用户操作时读一次」。
func WatchClipboard(notify func()) error { return vivaapp.OnClipboardChange(notify) }
