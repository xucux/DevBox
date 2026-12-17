package lanchat

import (
	"strconv"
	"strings"
)

// versionLabel 把对端应用版本格式化进私聊头部副标题。
//
// 旧客户端不上报版本时明确显示「旧版本」，而不是悄悄省略这一项——
// 否则用户只会看到「对方好像少了点什么」。
func (f *Feature) versionLabel(version string) string {
	version = strings.TrimSpace(version)
	version = strings.TrimPrefix(strings.TrimPrefix(version, "v"), "V")
	if version == "" {
		return f.deps.I18n.T("lanchat.versionLegacy")
	}
	return f.deps.I18n.Tf("lanchat.version", "version", version)
}

// botGroupMinVersion 是「群资料里带机器人、且认识 inviteBot/updateBot/kickBot」的最低版本。
//
// 机器人成员是 P5 加的：旧版本主节点（< 0.1.17）处理这些 op 会直接 return Group{}，
// 且它把 Group 重新序列化时会丢掉 bots 字段。所以邀请前必须先确认主节点版本，
// 否则用户看到的是「点了邀请，什么都没发生」——最难排查的那类故障（计划 §8 风险 4）。
const botGroupMinVersion = "0.1.17"

// groupTransferMinVersion 是「认识群主转让 op」的最低版本。
//
// 旧版本主节点不认识 transfer，会把这次操作当未知 op 拒绝；所以发起前先
// 确认主节点版本（见 view.go transferGroupGate），避免「点了转让却没生效」。
// 与机器人 op 不同，转让的发起方是群主本人，只看主节点版本即可。
const groupTransferMinVersion = "0.2.2"

// groupTransferSupported 报告某个节点的版本能否处理群主转让群操作。
func groupTransferSupported(appVersion string) bool {
	if strings.TrimSpace(appVersion) == "" {
		return false
	}
	return compareAppVersion(appVersion, groupTransferMinVersion) >= 0
}

// parseAppVersion 把 "0.1.17" / "v0.1.17" / "0.1.17-beta.1" 解析成三段数字。
//
// 解析失败返回 nil：调用方一律按「版本太旧」处理（宁可多提示一次，也别静默失败）。
func parseAppVersion(raw string) []int {
	raw = strings.TrimSpace(raw)
	raw = strings.TrimPrefix(raw, "v")
	if raw == "" {
		return nil
	}
	// 去掉预发布后缀（-beta.1）与构建元数据（+abc）：比较只看主版本。
	if i := strings.IndexAny(raw, "-+"); i >= 0 {
		raw = raw[:i]
	}
	parts := strings.Split(raw, ".")
	if len(parts) == 0 || len(parts) > 3 {
		return nil
	}
	out := make([]int, 0, 3)
	for _, part := range parts {
		part = strings.TrimSpace(part)
		if part == "" {
			return nil
		}
		value, err := strconv.Atoi(part)
		if err != nil || value < 0 {
			return nil
		}
		out = append(out, value)
	}
	return out
}

// compareAppVersion 比较两个版本号：a<b 返回 -1，相等 0，a>b 返回 1。
//
// 解析不出任何一段时按 0 处理（缺段补 0），这样 "0.1" 与 "0.1.0" 等价。
func compareAppVersion(a, b string) int {
	left, right := parseAppVersion(a), parseAppVersion(b)
	for i := 0; i < 3; i++ {
		var x, y int
		if i < len(left) {
			x = left[i]
		}
		if i < len(right) {
			y = right[i]
		}
		if x != y {
			if x < y {
				return -1
			}
			return 1
		}
	}
	return 0
}

// botGroupSupported 报告某个节点的版本能否安全地处理机器人成员群操作。
//
// 空版本（旧版本客户端、或对端还没连上）一律视为不支持：这条判定要拦住
// 「邀请进一个不认机器人的主节点」这种不可恢复的状态。
func botGroupSupported(appVersion string) bool {
	if strings.TrimSpace(appVersion) == "" {
		return false
	}
	return compareAppVersion(appVersion, botGroupMinVersion) >= 0
}
