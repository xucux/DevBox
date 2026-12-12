// Package elevate 封装「以管理员身份重启自身」。
//
// 单独成包的原因与 platform/caps 相同：internal/platform 只准依赖
// golang.org/x/sys 与标准库（AGENTS §3），而这里要用 viva/app 的系统提权入口。
// 因此本包只依赖 viva/app，不反过来 import internal/platform——
// 否则测试二进制会同时链进 viva/app 与 x/sys/windows，
// 在 Go 1.27 的 PIE 构建下 init 阶段直接以 0xffffffff 退出
// （fixdoc/2026-12-06-平台包测试二进制异常退出.md）。
package elevate

import vivaapp "github.com/vivaui/viva/app"

// Supported 报告当前平台能否弹系统提权确认（目前只有 Windows 有）。
func Supported() bool { return vivaapp.Supports(vivaapp.CapabilityElevatedLaunch) }

// Running 报告当前进程是否已经拥有管理员权限。
//
// 只有 Supported 为真的平台才有意义：Linux/macOS 没有「给当前用户自己的
// 进程提权」的确认框，程序本来就该由 sudo 启动。
func Running() bool { return vivaapp.Elevated() }

// Restart 弹出系统提权确认，同意后启动一份自己的副本并返回。
//
// 它不会提升当前进程的权限：提权副本是另一个进程。调用方要在它启动成功后
// 结束自己，否则两个实例会同时写配置与数据库。
// 用户拒绝时返回 vivaapp.ErrElevationDeclined——那是选择，不是失败。
func Restart(args ...string) error { return vivaapp.StartElevated(args...) }
