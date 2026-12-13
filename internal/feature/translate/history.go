package translate

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Entry 是一条翻译历史。
//
// 只存展示需要的字段：原文可能含公司代码/文档，不额外写日志。
type Entry struct {
	At     time.Time `json:"at"`
	Engine string    `json:"engine"`
	Source string    `json:"source"`
	Target string    `json:"target"`
	Text   string    `json:"text"`
	Out    string    `json:"out"`
	MS     int64     `json:"ms"`
}

// historyDoc 是 history.json 的根结构。
type historyDoc struct {
	Version int     `json:"version"`
	Entries []Entry `json:"entries"`
}

const historyVersion = 1

// History 是翻译历史。
//
// 不加锁：只在窗口线程读写（页面与后续的迷你面板都由同一条 UI 线程驱动）。
type History struct {
	path    string
	entries []Entry
}

// OpenHistory 读取历史；文件不存在返回空历史。
//
// 文件损坏时**保留文件**、返回空历史与错误：让调用方记日志，交给人处理，
// 而不是在启动时把用户数据悄悄删掉（与 sticky 的处理同一口径）。
func OpenHistory(path string) (*History, error) {
	h := &History{path: path}
	if strings.TrimSpace(path) == "" {
		return h, nil
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return h, nil
		}
		return h, err
	}
	var doc historyDoc
	if err := json.Unmarshal(raw, &doc); err != nil {
		return h, err
	}
	h.entries = doc.Entries
	return h, nil
}

// Entries 返回历史，按时间升序（最早的在前）；界面展示时自己倒序。
func (h *History) Entries() []Entry { return h.entries }

// Add 追加一条记录。
//
// 连续相同的翻译只更新时间与耗时：反复点「翻译」不该把历史刷成一堵墙。
func (h *History) Add(e Entry, max int) error {
	if strings.TrimSpace(e.Text) == "" || strings.TrimSpace(e.Out) == "" {
		return nil
	}
	if max <= 0 {
		max = 200
	}
	if n := len(h.entries); n > 0 {
		last := h.entries[n-1]
		if last.Text == e.Text && last.Out == e.Out && last.Engine == e.Engine &&
			last.Source == e.Source && last.Target == e.Target {
			h.entries[n-1].At = e.At
			h.entries[n-1].MS = e.MS
			return h.save()
		}
	}
	h.entries = append(h.entries, e)
	if len(h.entries) > max {
		h.entries = append([]Entry(nil), h.entries[len(h.entries)-max:]...)
	}
	return h.save()
}

// Clear 清空历史并落盘。
func (h *History) Clear() error {
	h.entries = nil
	return h.save()
}

// save 原子写：临时文件 + rename，避免断电留下半截 JSON。
func (h *History) save() error {
	if strings.TrimSpace(h.path) == "" {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(h.path), 0o755); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(historyDoc{Version: historyVersion, Entries: h.entries}, "", "  ")
	if err != nil {
		return err
	}
	tmp := h.path + ".tmp"
	if err := os.WriteFile(tmp, append(raw, '\n'), 0o644); err != nil {
		return err
	}
	if err := os.Rename(tmp, h.path); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}
