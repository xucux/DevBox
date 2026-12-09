package platform

// MachineID 返回本机的稳定标识，用于派生局域网聊天节点 ID。
//
// 取不到时返回空串：调用方（feature/lanchat）会生成一个随机兜底值并持久化，
// 保证同一个数据目录下身份稳定。这里不做兜底，是因为「随机值存哪里」属于
// 业务数据目录的决策，不该由平台层决定。
func MachineID() string { return machineID() }
