package aiagent

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/xucux/devbox/internal/core"
	"github.com/xucux/devbox/internal/mcpkit"
)

// Catalog 是 MCP 服务器的工具目录：连一次、记下工具清单，供界面搜索与聊天侧组请求。
//
// 为什么不放 config.json：一个 server 动辄 50+ 工具、每个描述几百字，塞进配置会让
// 每次保存都写几十 KB，而配置还要进 WebDAV 备份（计划 §4.2）。这里单独落
// <数据目录>/mcp/catalog.json，删掉只是重连一次。
//
// 并发：界面（窗口线程）与机器人（网络 goroutine）都会读，内部用互斥锁；
// 网络请求不在锁内做（Refresh 只在最后写结果时加锁）。
type Catalog struct {
	mu      sync.Mutex
	path    string
	entries map[string]CatalogEntry
}

// CatalogEntry 是一台服务器的工具快照。
type CatalogEntry struct {
	FetchedAt  time.Time     `json:"fetchedAt"`
	ServerName string        `json:"serverName,omitempty"`
	Protocol   string        `json:"protocol,omitempty"`
	Error      string        `json:"error,omitempty"`
	Tools      []mcpkit.Tool `json:"tools,omitempty"`
}

// OpenCatalog 读取工具目录；文件不存在或损坏都按空目录处理（目录是缓存，不是真相）。
func OpenCatalog(path string) *Catalog {
	c := &Catalog{path: strings.TrimSpace(path), entries: map[string]CatalogEntry{}}
	if c.path == "" {
		return c
	}
	raw, err := os.ReadFile(c.path)
	if err != nil {
		return c
	}
	var file struct {
		Version int                     `json:"version"`
		Servers map[string]CatalogEntry `json:"servers"`
	}
	if err := json.Unmarshal(raw, &file); err != nil {
		return c
	}
	for id, entry := range file.Servers {
		if strings.TrimSpace(id) == "" {
			continue
		}
		c.entries[id] = entry
	}
	return c
}

// Entry 返回某台服务器的工具快照。
func (c *Catalog) Entry(serverID string) (CatalogEntry, bool) {
	if c == nil {
		return CatalogEntry{}, false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	entry, ok := c.entries[serverID]
	if !ok {
		return CatalogEntry{}, false
	}
	entry.Tools = append([]mcpkit.Tool(nil), entry.Tools...)
	return entry, true
}

// Tools 返回某台服务器的工具（副本）。
func (c *Catalog) Tools(serverID string) []mcpkit.Tool {
	entry, _ := c.Entry(serverID)
	return entry.Tools
}

// Count 返回工具数量；没拉取过时是 0。
func (c *Catalog) Count(serverID string) int {
	entry, _ := c.Entry(serverID)
	return len(entry.Tools)
}

// Forget 清掉一台服务器的快照（删除服务器时调用）。
func (c *Catalog) Forget(serverID string) {
	if c == nil || serverID == "" {
		return
	}
	c.mu.Lock()
	delete(c.entries, serverID)
	c.mu.Unlock()
	c.save()
}

// Refresh 连一次服务器、拉全工具清单并落盘。
//
// 失败也要记下来：界面要显示「连接失败：…」，而且下一次不用重试才知道它坏了。
func (c *Catalog) Refresh(ctx context.Context, server core.MCPServer, headers []core.MCPHeader, appVersion string) (CatalogEntry, error) {
	cfg := mcpkit.Config{
		URL:       strings.TrimSpace(server.URL),
		Transport: transportKind(server.Transport),
		Headers:   toMCPHeaders(headers),
		Timeout:   server.TimeoutS,
	}
	client := mcpkit.NewClient(cfg, appVersion, nil)
	defer client.Close()

	entry := CatalogEntry{FetchedAt: time.Now()}
	sess, err := client.Connect(ctx)
	if err != nil {
		entry.Error = err.Error()
		c.store(server.ID, entry)
		return entry, err
	}
	entry.ServerName = sess.ServerName
	entry.Protocol = string(sess.Era)
	tools, err := client.Tools(ctx)
	if err != nil {
		// -32601 表示这个 server 没有 tools：不是错误，是空列表。
		if !mcpkit.IsMethodMissing(err) {
			entry.Error = err.Error()
			c.store(server.ID, entry)
			return entry, err
		}
		tools = nil
	}
	sort.SliceStable(tools, func(i, j int) bool { return tools[i].Name < tools[j].Name })
	entry.Tools = tools
	c.store(server.ID, entry)
	return entry, nil
}

// store 写入内存并尝试落盘；落盘失败不影响本次结果（缓存丢了下次再拉）。
func (c *Catalog) store(serverID string, entry CatalogEntry) {
	if c == nil || strings.TrimSpace(serverID) == "" {
		return
	}
	c.mu.Lock()
	if c.entries == nil {
		c.entries = map[string]CatalogEntry{}
	}
	c.entries[serverID] = entry
	c.mu.Unlock()
	c.save()
}

// save 原子写目录文件：先写同目录临时文件再 rename。
func (c *Catalog) save() {
	if c == nil || c.path == "" {
		return
	}
	c.mu.Lock()
	payload := struct {
		Version int                     `json:"version"`
		Servers map[string]CatalogEntry `json:"servers"`
	}{Version: 1, Servers: make(map[string]CatalogEntry, len(c.entries))}
	for id, entry := range c.entries {
		payload.Servers[id] = entry
	}
	raw, err := json.MarshalIndent(payload, "", "  ")
	c.mu.Unlock()
	if err != nil {
		return
	}
	if err := os.MkdirAll(filepath.Dir(c.path), 0o755); err != nil {
		return
	}
	tmp := c.path + ".tmp"
	if err := os.WriteFile(tmp, append(raw, '\n'), 0o600); err != nil {
		return
	}
	if err := os.Rename(tmp, c.path); err != nil {
		_ = os.Remove(tmp)
	}
}

// transportKind 把配置里的传输名转成协议层枚举。
func transportKind(raw string) mcpkit.TransportKind {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "stream":
		return mcpkit.TransportStream
	case "sse":
		return mcpkit.TransportSSE
	default:
		return mcpkit.TransportAuto
	}
}

// toMCPHeaders 把配置里的头转成协议层的头。
func toMCPHeaders(list []core.MCPHeader) []mcpkit.Header {
	if len(list) == 0 {
		return nil
	}
	out := make([]mcpkit.Header, 0, len(list))
	for _, h := range list {
		name := strings.TrimSpace(h.Name)
		if name == "" {
			continue
		}
		out = append(out, mcpkit.Header{Name: name, Value: h.Value})
	}
	return out
}
