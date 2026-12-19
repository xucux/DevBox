// Package lanchat 是局域网聊天：身份、配置与聊天数据独立于主配置和 data.db。
//
// 隔离原因（D-24）：聊天配置与聊天库明确不参与 WebDAV 备份；放进 config.json
// 或 data.db 后，备份要么整包带走、要么得做字段级剔除，都容易漏。
package lanchat

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/xucux/devbox/internal/core"
)

const (
	// ConfigVersion 是 lanchat/config.json 的结构版本。
	ConfigVersion = 1

	dirName = "lanchat"

	// 默认端口；TCP 与 H5 允许改用系统分配，UDP 发现必须固定。
	DefaultUDPPort = 38471
	DefaultTCPPort = 38472
	DefaultH5Port  = 38473
)

// 可见性模式；语义见计划 §4.3。
const (
	VisibilityNormal    = "normal"
	VisibilityAnonymous = "anonymous"
	VisibilityInvisible = "invisible"
)

// H5Config 是设备互联（手机 H5）的设置。
type H5Config struct {
	Enabled bool   `json:"enabled"`
	IP      string `json:"ip"`
	Port    int    `json:"port"`
}

// Config 是 lanchat/config.json 的根结构。
type Config struct {
	Version    int    `json:"version"`
	Enabled    bool   `json:"enabled"`
	Nickname   string `json:"nickname"`
	Visibility string `json:"visibility"`
	// Signature 是个性签名：必须以标准 emoji 开头（校验见 signature.go），
	// 随 discovery/hello/heartbeat 同步给好友；空表示没写。
	Signature    string `json:"signature,omitempty"`
	AvatarFile   string `json:"avatarFile,omitempty"`
	TCPPort      int    `json:"tcpPort"`
	UDPPort      int    `json:"udpPort"`
	AutoAcceptMB int    `json:"autoAcceptMB"`
	// ImagesManual 为真时图片也要手动接收；默认为假（≤ AutoAcceptImageMB 的图片自动拉取）。
	//
	// 反向命名（Manual 而不是 Auto）：旧配置没有这个字段，零值必须落在「自动接收」——
	// 用户要的就是「图片不用点下载」。想全手动时打这个开关。
	ImagesManual bool `json:"imagesManual"`
	// AutoAcceptImageMB 是图片自动接收的体积上限（MB）；缺省 2，范围 1–64。
	// 缺省即 2 是本次需求，不能写成「缺省 0」——0 会被当成关闭。
	AutoAcceptImageMB int      `json:"autoAcceptImageMB"`
	DownloadDir       string   `json:"downloadDir"`
	H5                H5Config `json:"h5"`
	Notify            bool     `json:"notify"`
	// SoundAlert 控制收到消息时是否播放提示音；默认关闭。
	SoundAlert bool `json:"soundAlert"`
	// SoundName 控制提示音种类（didi / keke）；缺省 didi。
	SoundName string `json:"soundName,omitempty"`
	// SystemNotify 控制窗口不在前台时是否弹系统通知；默认关闭。
	SystemNotify bool `json:"systemNotify"`
	// MuteAll 是全局消息免打扰：所有会话都不弹通知、不响提示音，未读照常累计。
	MuteAll bool `json:"muteAll,omitempty"`
	// MutePeers / MuteGroups 是免打扰的指定人（NodeID）与指定群（群 ID），只影响本机提醒。
	MutePeers  []string `json:"mutePeers,omitempty"`
	MuteGroups []string `json:"muteGroups,omitempty"`
	// Aliases 是本地备注名：NodeID → 自定义昵称，只影响本机显示。
	Aliases map[string]string `json:"aliases,omitempty"`
	// ManualPeers 是手动添加的节点地址（IP 或 IP:端口），用于跨网段/广播被拦时兜底。
	ManualPeers []string `json:"manualPeers,omitempty"`
	// RecentEmoji / RecentSticker 是表情面板的「最近使用」，只存标记名与表情包 ID。
	RecentEmoji   []string `json:"recentEmoji,omitempty"`
	RecentSticker []string `json:"recentSticker,omitempty"`
}

// 最近使用的条目上限。
const (
	recentEmojiLimit   = 24
	recentStickerLimit = 12
)

// Dir 返回聊天数据目录（配置、身份、数据库、头像都在这里）。
func Dir(root string) string { return filepath.Join(root, dirName) }

// DefaultConfig 返回默认配置：默认启用、正常可见、全部手动接收。
//
// 默认启用（D-27）：局域网聊天是「装上就能连」的功能，要求用户先去设置页翻开关
// 才可用，实际表现就是「没有这个功能」。旧配置只要落过盘就带 enabled 字段，
// 不受这里影响。
func DefaultConfig() Config {
	return Config{
		Version:           ConfigVersion,
		Enabled:           true,
		Visibility:        VisibilityNormal,
		TCPPort:           DefaultTCPPort,
		UDPPort:           DefaultUDPPort,
		AutoAcceptImageMB: DefaultAutoAcceptImageMB,
		DownloadDir:       defaultDownloadDir(),
		H5:                H5Config{Port: DefaultH5Port},
		Notify:            true,
		SoundName:         AlertSoundDidi,
	}
}

// DefaultAutoAcceptImageMB 是图片自动接收的默认上限：2MB 的原图在聊天里
// 已经足够清楚，又不会让「有人发大图」变成磁盘写入风险。
const DefaultAutoAcceptImageMB = 2

// WithDefaults 归一化可见性、端口与下载目录。
func (c Config) WithDefaults() Config {
	if c.Version <= 0 {
		c.Version = ConfigVersion
	}
	c.Nickname = strings.TrimSpace(c.Nickname)
	// 签名可能来自手改的 config.json：只做规范化（去空白 + 截断），
	// 「必须 emoji 开头」的校验放在保存入口，读旧配置不该直接清空用户内容。
	c.Signature = normalizeSignature(c.Signature)
	c.Visibility = NormalizeVisibility(c.Visibility)
	if c.TCPPort <= 0 || c.TCPPort > 65535 {
		c.TCPPort = DefaultTCPPort
	}
	if c.UDPPort <= 0 || c.UDPPort > 65535 {
		c.UDPPort = DefaultUDPPort
	}
	if c.H5.Port <= 0 || c.H5.Port > 65535 {
		c.H5.Port = DefaultH5Port
	}
	if c.AutoAcceptMB < 0 {
		c.AutoAcceptMB = 0
	}
	if c.AutoAcceptMB > 4096 {
		c.AutoAcceptMB = 4096
	}
	// 图片上限缺省 2MB；显式填了更大的值就夹到 64MB，避免配置里塞进离谱数。
	if c.AutoAcceptImageMB <= 0 {
		c.AutoAcceptImageMB = DefaultAutoAcceptImageMB
	}
	if c.AutoAcceptImageMB > 64 {
		c.AutoAcceptImageMB = 64
	}
	if strings.TrimSpace(c.DownloadDir) == "" {
		c.DownloadDir = defaultDownloadDir()
	}
	c.ManualPeers = normalizeManualPeers(c.ManualPeers)
	c.Aliases = normalizeAliases(c.Aliases)
	c.SoundName = normalizeAlertSound(c.SoundName)
	c.RecentEmoji = normalizeRecent(c.RecentEmoji, recentEmojiLimit)
	c.RecentSticker = normalizeRecent(c.RecentSticker, recentStickerLimit)
	c.MutePeers = normalizeMuteIDs(c.MutePeers)
	c.MuteGroups = normalizeMuteIDs(c.MuteGroups)
	return c
}

// normalizeMuteIDs 去空白、去重并限制免打扰条目数；空表归一为 nil。
func normalizeMuteIDs(in []string) []string {
	out := make([]string, 0, len(in))
	seen := make(map[string]bool, len(in))
	for _, raw := range in {
		id := strings.TrimSpace(raw)
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		out = append(out, id)
		if len(out) == 200 {
			break
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// normalizeAliases 去掉空白键值，空表归一为 nil。
func normalizeAliases(in map[string]string) map[string]string {
	if len(in) == 0 {
		return nil
	}
	out := make(map[string]string, len(in))
	for nodeID, name := range in {
		nodeID = strings.TrimSpace(nodeID)
		name = strings.TrimSpace(name)
		if nodeID == "" || name == "" {
			continue
		}
		out[nodeID] = name
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// normalizeRecent 去空白、去重并限制「最近使用」的条目数（最近的排在最前）。
func normalizeRecent(list []string, limit int) []string {
	out := make([]string, 0, len(list))
	seen := make(map[string]bool, len(list))
	for _, raw := range list {
		item := strings.TrimSpace(raw)
		if item == "" || seen[item] {
			continue
		}
		seen[item] = true
		out = append(out, item)
		if len(out) == limit {
			break
		}
	}
	return out
}

// pushRecent 把一项提到「最近使用」最前面（调用方负责落盘）。
func pushRecent(list []string, item string, limit int) []string {
	item = strings.TrimSpace(item)
	if item == "" {
		return list
	}
	next := make([]string, 0, limit)
	next = append(next, item)
	for _, existing := range list {
		if existing == item || len(next) == limit {
			continue
		}
		next = append(next, existing)
	}
	return next
}

// normalizeManualPeers 去空白、去重并限制条目数。
func normalizeManualPeers(list []string) []string {
	out := make([]string, 0, len(list))
	seen := make(map[string]bool, len(list))
	for _, raw := range list {
		addr := strings.TrimSpace(raw)
		if addr == "" || seen[addr] {
			continue
		}
		seen[addr] = true
		out = append(out, addr)
		if len(out) == 50 {
			break
		}
	}
	return out
}

// NormalizeVisibility 把外部值收敛到三种模式之一。
func NormalizeVisibility(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case VisibilityAnonymous:
		return VisibilityAnonymous
	case VisibilityInvisible:
		return VisibilityInvisible
	}
	return VisibilityNormal
}

// LoadConfig 读取配置；不存在时返回默认值，损坏时备份原文件并回落默认值。
func LoadConfig(root string) (Config, error) {
	path := filepath.Join(Dir(root), "config.json")
	raw, err := os.ReadFile(path)
	if os.IsNotExist(err) {
		return DefaultConfig(), nil
	}
	if err != nil {
		return DefaultConfig(), fmt.Errorf("读取局域网聊天配置失败: %w", err)
	}

	var cfg Config
	if err := json.Unmarshal(raw, &cfg); err != nil {
		broken := path + ".broken"
		_ = os.WriteFile(broken, raw, 0o600)
		return DefaultConfig(), fmt.Errorf("局域网聊天配置损坏（已备份到 %s）: %w", broken, err)
	}
	return cfg.WithDefaults(), nil
}

// SaveConfig 原子写配置。
func SaveConfig(root string, cfg Config) error {
	cfg = cfg.WithDefaults()
	raw, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return fmt.Errorf("序列化局域网聊天配置失败: %w", err)
	}
	return core.WriteFileAtomic(filepath.Join(Dir(root), "config.json"), append(raw, '\n'), 0o644)
}

func defaultDownloadDir() string {
	home, err := os.UserHomeDir()
	if err != nil || strings.TrimSpace(home) == "" {
		return ""
	}
	return filepath.Join(home, "Downloads", "DevBox-LanChat")
}
