package manual

import "strings"

// matchItem 判断条目是否命中搜索词：标题、命令、描述、标签。
func matchItem(item Item, query string) bool {
	q := strings.ToLower(strings.TrimSpace(query))
	if q == "" {
		return true
	}
	hay := strings.ToLower(item.Title + "\n" + item.Cmd + "\n" + item.Desc + "\n" + strings.Join(item.Tags, " "))
	return strings.Contains(hay, q)
}

// filterItems 拼出当前分类要展示的行：分组标题 + 条目。
func filterItems(cat Category, query string, onlyFav bool, favorites map[string]bool) []row {
	rows := make([]row, 0, 32)
	for _, group := range cat.Groups {
		items := make([]Item, 0, len(group.Items))
		for _, item := range group.Items {
			if onlyFav && !favorites[item.ID] {
				continue
			}
			if !matchItem(item, query) {
				continue
			}
			items = append(items, item)
		}
		if len(items) == 0 {
			continue
		}
		rows = append(rows, row{header: group.Name})
		for _, item := range items {
			rows = append(rows, row{item: item})
		}
	}
	return rows
}
