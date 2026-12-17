package notes

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDeletionRatio(t *testing.T) {
	cases := []struct {
		name  string
		old   string
		draft string
		want  float64
	}{
		{"空基线不告警", "", "任意", 0},
		{"纯追加不告警", "abcdef", "abcdefgh", 0},
		{"纯删除一半", "abcdefgh", "abcd", 0.5},
		{"删除三成", strings.Repeat("a", 100), strings.Repeat("a", 70), 0.3},
		{"中间替换按旧内容计", "abcdefghij", "abcXYfghij", 0.2},
		{"恰好四成", strings.Repeat("a", 100), strings.Repeat("a", 60), 0.4},
		{"清空为 1", "abc", "", 1},
		{"中文按字符计", "一二三四五六七八九十", "一二三四五", 0.5},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := deletionRatio(tc.old, tc.draft)
			if diff := got - tc.want; diff > 1e-9 || diff < -1e-9 {
				t.Fatalf("deletionRatio = %v, want %v", got, tc.want)
			}
		})
	}
	if got := deletionRatio(strings.Repeat("a", 100), strings.Repeat("a", 60)); got > deleteWarnRatio {
		t.Fatalf("恰好 40%% 不应超过阈值: %v", got)
	}
	if got := deletionRatio(strings.Repeat("a", 100), strings.Repeat("a", 59)); got <= deleteWarnRatio {
		t.Fatalf("删除 41%% 应超过阈值: %v", got)
	}
}

func TestSnapshotsDedupeAndLimit(t *testing.T) {
	s, _ := newStore(t)
	const rel = "草案.md"
	for i := 0; i < MaxSnapshots+4; i++ {
		if err := s.AddSnapshot(rel, "版本"+string(rune('A'+i))); err != nil {
			t.Fatal(err)
		}
	}
	list := s.Snapshots(rel)
	if len(list) != MaxSnapshots {
		t.Fatalf("快照应裁剪到 %d 个，得到 %d", MaxSnapshots, len(list))
	}
	// 最新的是最后一个写入的（第 14 个），旧的被裁掉。
	if latest, ok := s.LatestSnapshot(rel); !ok || !strings.HasPrefix(latest.Content, "版本") {
		t.Fatalf("最新快照内容不对: %+v ok=%v", latest, ok)
	}
	for _, snap := range list {
		if snap.Content == "版本A" {
			t.Fatalf("最旧的快照应被裁剪: %+v", snap)
		}
	}

	// 与最新快照相同的内容不重复记录。
	before := len(list)
	if err := s.AddSnapshot(rel, list[0].Content); err != nil {
		t.Fatal(err)
	}
	if got := len(s.Snapshots(rel)); got != before {
		t.Fatalf("相同内容不应新增快照，%d → %d", before, got)
	}
	latest, ok := s.LatestSnapshot(rel)
	if !ok || latest.Content != list[0].Content {
		t.Fatalf("LatestSnapshot 应返回最新一份: %+v ok=%v", latest, ok)
	}
}

func TestSnapshotsFollowRenameMoveDelete(t *testing.T) {
	s, root := newStore(t)
	if err := s.Write("work/a.md", "# A\n"); err != nil {
		t.Fatal(err)
	}
	if err := s.AddSnapshot("work/a.md", "# A\n旧版\n"); err != nil {
		t.Fatal(err)
	}
	if err := s.AddSnapshot("work/a.md", "# A\n"); err != nil {
		t.Fatal(err)
	}

	renamed, err := s.Rename("work/a.md", "b.md")
	if err != nil {
		t.Fatal(err)
	}
	if got := len(s.Snapshots(renamed.Rel)); got != 2 {
		t.Fatalf("改名后快照应跟随，得到 %d", got)
	}
	if got := len(s.Snapshots("work/a.md")); got != 0 {
		t.Fatalf("旧路径不应还留着快照，得到 %d", got)
	}

	moved, err := s.MoveNote(renamed.Rel, "archive")
	if err != nil {
		t.Fatal(err)
	}
	if got := len(s.Snapshots(moved.Rel)); got != 2 {
		t.Fatalf("移动后快照应跟随，得到 %d", got)
	}

	// 目录改名：整棵快照子树一起迁移。
	if _, err := s.RenameGroup("archive", "归档"); err != nil {
		t.Fatal(err)
	}
	if got := len(s.Snapshots("归档/b.md")); got != 2 {
		t.Fatalf("目录改名后快照应跟随，得到 %d", got)
	}

	// 删除笔记后快照目录清理干净，且不污染笔记列表/目录列表。
	if err := s.Delete("归档/b.md", ""); err != nil {
		t.Fatal(err)
	}
	if got := len(s.Snapshots("归档/b.md")); got != 0 {
		t.Fatalf("删除后快照应清空，得到 %d", got)
	}
	if _, err := os.Stat(filepath.Join(root, ".history")); err != nil {
		// 允许只剩空目录结构，但不应报非隐藏文件进入列表。
		if !os.IsNotExist(err) {
			t.Fatal(err)
		}
	}
	notes, err := s.List()
	if err != nil || len(notes) != 0 {
		t.Fatalf("快照目录不应被当成笔记: notes=%v err=%v", notes, err)
	}
	groups := s.Groups()
	for _, g := range groups {
		if strings.HasPrefix(g, ".history") || strings.Contains(g, ".history") {
			t.Fatalf("快照目录不应被当成分组: %v", groups)
		}
	}
}
