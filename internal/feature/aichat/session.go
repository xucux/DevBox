package aichat

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/xucux/devbox/internal/core"
)

// 会话记录的落盘位置。放在数据根目录的 aichat/ 下：
// 备份清单是白名单（config/notes/manual/backups/推荐缓存），这个目录天然不进备份。
const (
	sessionDirName  = "aichat"
	sessionFileName = "sessions.jsonl"
)

// ChatSession 是一段独立的聊天记录；一行 JSON 就是一个会话。
type ChatSession struct {
	ID        string    `json:"id"`
	Title     string    `json:"title"`
	UpdatedAt time.Time `json:"updatedAt"`
	Messages  []Message `json:"messages,omitempty"`
}

// sessionPath 返回会话记录文件；没有数据目录（测试/未初始化）时返回空串。
func sessionPath(paths core.Paths) string {
	root := strings.TrimSpace(paths.Root)
	if root == "" {
		return ""
	}
	return filepath.Join(root, sessionDirName, sessionFileName)
}

// loadSessions 读 JSONL。
//
// 坏行只跳过，不让整份记录打不开：手改配置、写到一半断电都会留下半行，
// 为此把用户所有会话都判死是不可接受的。
func loadSessions(paths core.Paths) []*ChatSession {
	path := sessionPath(paths)
	if path == "" {
		return nil
	}
	file, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer file.Close()

	var out []*ChatSession
	scanner := bufio.NewScanner(file)
	scanner.Buffer(make([]byte, 64<<10), 8<<20)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		var session ChatSession
		if err := json.Unmarshal([]byte(line), &session); err != nil {
			continue
		}
		if strings.TrimSpace(session.ID) == "" {
			session.ID = newID("sess")
		}
		out = append(out, &session)
	}
	sortSessions(out)
	return out
}

// saveSessions 原子重写整个 JSONL：先写 .tmp，再改名覆盖。
//
// 整体重写而不是追加：删除会话、改标题都要改已有行，追加会把同一条写多份。
func saveSessions(paths core.Paths, sessions []*ChatSession) error {
	path := sessionPath(paths)
	if path == "" {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("创建会话目录失败: %w", err)
	}
	tmp := path + ".tmp"
	file, err := os.Create(tmp)
	if err != nil {
		return fmt.Errorf("写入会话记录失败: %w", err)
	}
	writer := bufio.NewWriter(file)
	encoder := json.NewEncoder(writer)
	for _, session := range sessions {
		if session == nil {
			continue
		}
		if err := encoder.Encode(session); err != nil {
			_ = file.Close()
			_ = os.Remove(tmp)
			return fmt.Errorf("序列化会话失败: %w", err)
		}
	}
	if err := writer.Flush(); err != nil {
		_ = file.Close()
		_ = os.Remove(tmp)
		return fmt.Errorf("写入会话记录失败: %w", err)
	}
	if err := file.Close(); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("写入会话记录失败: %w", err)
	}
	if err := os.Rename(tmp, path); err != nil {
		_ = os.Remove(tmp)
		return fmt.Errorf("保存会话记录失败: %w", err)
	}
	return nil
}

// sortSessions 按最近更新倒序；时间相同用 ID 兜底，保证顺序稳定。
func sortSessions(sessions []*ChatSession) {
	sort.SliceStable(sessions, func(i, j int) bool {
		if sessions[i].UpdatedAt.Equal(sessions[j].UpdatedAt) {
			return sessions[i].ID < sessions[j].ID
		}
		return sessions[i].UpdatedAt.After(sessions[j].UpdatedAt)
	})
}

// sessionTitleOf 用首条用户消息生成标题（截断 24 字，换行压成空格）。
func sessionTitleOf(text string) string {
	text = strings.TrimSpace(strings.ReplaceAll(text, "\n", " "))
	runes := []rune(text)
	if len(runes) > 24 {
		return string(runes[:24]) + "…"
	}
	return string(runes)
}
