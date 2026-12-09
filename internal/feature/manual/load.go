// Package manual 是速查手册：内嵌四组常用命令，支持数据目录覆盖、搜索与收藏。
//
// 只提供「复制到剪贴板」，不在页面里执行命令（D-04）。
package manual

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/xucux/devbox/assets"
	"github.com/xucux/devbox/internal/kit"
)

// Item 是一条速查命令。
type Item struct {
	ID       string
	Title    string
	Cmd      string
	Desc     string
	Tags     []string
	Category string
	Group    string
}

// Group 是手册里的分组。
type Group struct {
	Name  string
	Items []Item
}

// Category 是一组手册。
type Category struct {
	ID     string
	Groups []Group
	// Source 是 data / embedded，界面据此提示是否用了数据目录覆盖。
	Source string
}

// categories 是内置分类与顺序。
var categories = []string{"linux", "windows", "docker", "git"}

type rawFile struct {
	Category string     `json:"category"`
	Version  int        `json:"version"`
	Groups   []rawGroup `json:"groups"`
}

type rawGroup struct {
	Name  string    `json:"name"`
	Items []rawItem `json:"items"`
}

type rawItem struct {
	ID    string   `json:"id"`
	Title string   `json:"title"`
	Cmd   string   `json:"cmd"`
	Desc  string   `json:"desc"`
	Tags  []string `json:"tags"`
}

// loadResult 是全部手册的加载结果。
type loadResult struct {
	Categories []Category
	// Warning 是给用户看的一句话；Detail 是可复制的原始错误。
	Warning string
	Detail  string
}

// loadAll 依次加载四组手册：数据目录优先，解析失败回落内嵌并记录警告。
func loadAll(dataDir string) loadResult {
	result := loadResult{}
	var details []string
	for _, id := range categories {
		embedded, err := assets.Manual.ReadFile(filepath.ToSlash(filepath.Join("manual", id+".json")))
		if err != nil {
			details = append(details, fmt.Sprintf("%s: 内嵌数据缺失: %v", id, err))
			continue
		}

		source := "embedded"
		raw := embedded
		if dataDir != "" {
			path := filepath.Join(dataDir, "manual", id+".json")
			if override, err := os.ReadFile(path); err == nil {
				raw = override
				source = "data"
			} else if !os.IsNotExist(err) {
				details = append(details, fmt.Sprintf("%s: 读取 %s 失败: %v", id, path, err))
			}
		}

		cat, err := parseCategory(id, raw)
		if err != nil {
			if source == "data" {
				// 数据目录写坏时回落内嵌版本，不能让整页空掉。
				details = append(details, fmt.Sprintf("%s: 数据目录文件无效，已用内嵌版本: %v", id, err))
				cat, err = parseCategory(id, embedded)
				source = "embedded"
			}
			if err != nil {
				details = append(details, fmt.Sprintf("%s: 内嵌数据无效: %v", id, err))
				continue
			}
		}
		cat.Source = source
		result.Categories = append(result.Categories, cat)
	}
	if len(details) > 0 {
		result.Warning = "部分手册加载失败，已使用可用版本"
		result.Detail = strings.Join(details, "\n")
	}
	return result
}

// parseCategory 解析并校验一组手册。
func parseCategory(id string, raw []byte) (Category, error) {
	var file rawFile
	if err := json.Unmarshal(raw, &file); err != nil {
		return Category{}, fmt.Errorf("JSON 解析失败: %w", err)
	}
	if file.Version <= 0 {
		return Category{}, fmt.Errorf("version 缺失或无效")
	}
	if file.Category != "" && !strings.EqualFold(file.Category, id) {
		return Category{}, fmt.Errorf("category %q 与文件名 %q 不一致", file.Category, id)
	}
	if len(file.Groups) == 0 {
		return Category{}, fmt.Errorf("没有任何分组")
	}

	cat := Category{ID: id}
	seen := make(map[string]bool)
	for _, group := range file.Groups {
		name := strings.TrimSpace(group.Name)
		if name == "" {
			name = "其他"
		}
		items := make([]Item, 0, len(group.Items))
		for _, item := range group.Items {
			itemID := strings.TrimSpace(item.ID)
			title := strings.TrimSpace(item.Title)
			cmd := strings.TrimSpace(item.Cmd)
			if itemID == "" || title == "" || cmd == "" {
				continue
			}
			if seen[itemID] {
				continue
			}
			seen[itemID] = true
			items = append(items, Item{
				ID: itemID, Title: title, Cmd: cmd,
				Desc: strings.TrimSpace(item.Desc), Tags: item.Tags,
				Category: id, Group: name,
			})
		}
		if len(items) > 0 {
			cat.Groups = append(cat.Groups, Group{Name: name, Items: items})
		}
	}
	if len(cat.Groups) == 0 {
		return Category{}, fmt.Errorf("没有有效条目")
	}
	return cat, nil
}

// categoryName 返回分类的界面名称。
func categoryName(i18n *kit.I18n, id string) string {
	return i18n.T("manual.category." + id)
}

// totalItems 返回分类条目数。
func (c Category) totalItems() int {
	n := 0
	for _, group := range c.Groups {
		n += len(group.Items)
	}
	return n
}
