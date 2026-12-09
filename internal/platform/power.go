package platform

// 定时关机的跨平台声明。
//
// 平台实现只负责拼系统命令并返回原始错误；倒计时与提示由界面维护。

// ScheduleShutdown 安排 seconds 秒后关机。
//
// Windows 精确到秒；Linux 的 shutdown 以分钟为单位，实现里向上取整。
func ScheduleShutdown(seconds int) error { return scheduleShutdown(seconds) }

// CancelShutdown 取消尚未执行的关机计划。
func CancelShutdown() error { return cancelShutdown() }
