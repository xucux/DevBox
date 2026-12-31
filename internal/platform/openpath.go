package platform

// OpenPath 用系统默认程序打开本地文件或 URL（ShellExecute / open / xdg-open 语义）。
//
// 只在后台 goroutine 里调用：Windows 的 ShellExecuteW 可能泵消息，在绘制帧/窗口线程里同步
// 调用有重入窗口过程的风险（fixdoc/2026-12-30-打开链接偶发主程序退出.md）。
func OpenPath(path string) error { return openPath(path) }
