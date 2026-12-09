package lanchat

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base32"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/xucux/devbox/internal/core"
	"github.com/xucux/devbox/internal/platform"
)

// Identity 是本机在局域网里的稳定身份。
//
// NodeID 由机器码派生：IP、主机名、网卡变化都不换号；机器码取不到时生成
// 随机兜底值并写回 identity.json，下次启动继续用。
type Identity struct {
	NodeID        string    `json:"nodeId"`
	MachineID     string    `json:"machineId"`
	MachineSource string    `json:"machineSource"` // os | generated
	CreatedAt     time.Time `json:"createdAt"`
}

// Profile 是广播给其他节点的资料；UpdatedAt 只在本机资料真的变化时刷新。
type Profile struct {
	NodeID     string    `json:"nodeId"`
	Nick       string    `json:"nick"`
	Visibility string    `json:"visibility"`
	AvatarVer  int       `json:"avatarVer"`
	UpdatedAt  time.Time `json:"updatedAt"`
}

// loadIdentity 读取或创建本机身份。
//
// DEVBOX_LANCHAT_NODE_SUFFIX 只用于同机多开联调：拼进机器码让每个进程
// 拿到不同的 nodeId，正常使用不要设置。
func loadIdentity(root string) (Identity, error) {
	machine := platform.MachineID()
	if suffix := strings.TrimSpace(os.Getenv("DEVBOX_LANCHAT_NODE_SUFFIX")); suffix != "" {
		if machine == "" {
			machine = "suffix-" + suffix
		} else {
			machine += "|suffix:" + suffix
		}
	}
	return ensureIdentity(root, machine)
}

// ensureIdentity 是可注入机器码的实现，测试用它避开真实机器码。
func ensureIdentity(root, machine string) (Identity, error) {
	path := filepath.Join(Dir(root), "identity.json")

	var saved Identity
	raw, err := os.ReadFile(path)
	switch {
	case err == nil:
		if unmarshalErr := json.Unmarshal(raw, &saved); unmarshalErr != nil {
			saved = Identity{}
		}
	case errors.Is(err, os.ErrNotExist):
		// 首次启动。
	default:
		return Identity{}, fmt.Errorf("读取局域网聊天身份失败: %w", err)
	}

	machine = strings.TrimSpace(machine)
	source := "os"
	if machine == "" {
		source = "generated"
		machine = strings.TrimSpace(saved.MachineID)
		if machine == "" {
			random, randomErr := randomHex()
			if randomErr != nil {
				return Identity{}, randomErr
			}
			machine = random
		}
	}

	nodeID := nodeIDFromMachine(machine)
	if saved.NodeID == nodeID && saved.MachineID == machine && saved.MachineSource == source && !saved.CreatedAt.IsZero() {
		return saved, nil
	}
	if saved.CreatedAt.IsZero() {
		saved.CreatedAt = time.Now()
	}
	saved.NodeID = nodeID
	saved.MachineID = machine
	saved.MachineSource = source
	if err := writeJSON(path, saved, 0o600); err != nil {
		return Identity{}, err
	}
	return saved, nil
}

// nodeIDFromMachine 把机器码收敛成 16 位、大小写稳定的节点 ID。
func nodeIDFromMachine(machine string) string {
	sum := sha256.Sum256([]byte("devbox-lan:" + strings.ToLower(strings.TrimSpace(machine))))
	encoded := base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(sum[:])
	return encoded[:16]
}

// defaultNickname 生成「主机名-节点尾号」的默认昵称。
func defaultNickname(nodeID string) string {
	host, _ := os.Hostname()
	host = strings.TrimSpace(host)
	if host == "" {
		host = "DevBox"
	}
	suffix := nodeID
	if len(suffix) > 4 {
		suffix = suffix[len(suffix)-4:]
	}
	if suffix == "" {
		return host
	}
	return host + "-" + suffix
}

// loadProfile 读取资料；不存在时返回空结构，由调用方补默认值后落盘。
func loadProfile(root string) (Profile, error) {
	path := filepath.Join(Dir(root), "profile.json")
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return Profile{}, nil
	}
	if err != nil {
		return Profile{}, fmt.Errorf("读取局域网聊天资料失败: %w", err)
	}
	var p Profile
	if err := json.Unmarshal(raw, &p); err != nil {
		return Profile{}, fmt.Errorf("局域网聊天资料损坏: %w", err)
	}
	p.Visibility = NormalizeVisibility(p.Visibility)
	return p, nil
}

// saveProfile 写资料文件。
func saveProfile(root string, p Profile) error {
	return writeJSON(filepath.Join(Dir(root), "profile.json"), p, 0o644)
}

// writeJSON 序列化并原子写文件。
func writeJSON(path string, value any, perm os.FileMode) error {
	raw, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return fmt.Errorf("序列化 %s 失败: %w", filepath.Base(path), err)
	}
	return core.WriteFileAtomic(path, append(raw, '\n'), perm)
}

func randomHex() (string, error) {
	buf := make([]byte, 16)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("生成机器码兜底值失败: %w", err)
	}
	return hex.EncodeToString(buf), nil
}
