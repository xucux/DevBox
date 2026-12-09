package manual

import (
	"os"
	"path/filepath"
	"testing"
)

func TestEmbeddedCategoriesMeetMinimum(t *testing.T) {
	result := loadAll("")
	if result.Warning != "" {
		t.Fatalf("unexpected warning: %s / %s", result.Warning, result.Detail)
	}
	if len(result.Categories) != 4 {
		t.Fatalf("categories = %d, want 4", len(result.Categories))
	}
	ids := map[string]bool{}
	for _, cat := range result.Categories {
		if cat.totalItems() < 30 {
			t.Fatalf("category %s has %d items, want >= 30", cat.ID, cat.totalItems())
		}
		for _, group := range cat.Groups {
			for _, item := range group.Items {
				if item.ID == "" || item.Title == "" || item.Cmd == "" {
					t.Fatalf("invalid item in %s: %+v", cat.ID, item)
				}
				if ids[item.ID] {
					t.Fatalf("duplicate item id %q", item.ID)
				}
				ids[item.ID] = true
			}
		}
	}
}

func TestDataDirOverride(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "manual")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	override := `{"category":"git","version":1,"groups":[{"name":"自定义","items":[
		{"id":"custom-1","title":"自定义命令","cmd":"echo hi","desc":"","tags":["demo"]}
	]}]}`
	if err := os.WriteFile(filepath.Join(dir, "git.json"), []byte(override), 0o644); err != nil {
		t.Fatal(err)
	}

	result := loadAll(root)
	for _, cat := range result.Categories {
		if cat.ID != "git" {
			continue
		}
		if cat.Source != "data" {
			t.Fatalf("source = %q, want data", cat.Source)
		}
		if cat.totalItems() != 1 {
			t.Fatalf("items = %d, want 1", cat.totalItems())
		}
		return
	}
	t.Fatal("git category not found")
}

func TestBrokenOverrideFallsBack(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "manual")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "linux.json"), []byte("{broken"), 0o644); err != nil {
		t.Fatal(err)
	}
	result := loadAll(root)
	if result.Warning == "" || result.Detail == "" {
		t.Fatal("expected a warning for the broken override")
	}
	for _, cat := range result.Categories {
		if cat.ID == "linux" {
			if cat.Source != "embedded" {
				t.Fatalf("linux source = %q, want embedded", cat.Source)
			}
			if cat.totalItems() < 30 {
				t.Fatalf("fallback lost items: %d", cat.totalItems())
			}
			return
		}
	}
	t.Fatal("linux category not found")
}

func TestMatchItem(t *testing.T) {
	item := Item{Title: "查看状态", Cmd: "git status -sb", Desc: "简洁输出", Tags: []string{"status", "状态"}}
	for _, query := range []string{"查看", "status", "简洁", "状态"} {
		if !matchItem(item, query) {
			t.Fatalf("query %q should match", query)
		}
	}
	if matchItem(item, "不存在的词") {
		t.Fatal("unexpected match")
	}
}

func TestFilterItemsOnlyFavorites(t *testing.T) {
	cat := Category{ID: "x", Groups: []Group{{Name: "g", Items: []Item{
		{ID: "a", Title: "A", Cmd: "a"},
		{ID: "b", Title: "B", Cmd: "b"},
	}}}}
	rows := filterItems(cat, "", true, map[string]bool{"a": true})
	if len(rows) != 2 { // header + one item
		t.Fatalf("rows = %d, want 2: %+v", len(rows), rows)
	}
	if rows[1].item.ID != "a" {
		t.Fatalf("favorite item = %q", rows[1].item.ID)
	}
}
