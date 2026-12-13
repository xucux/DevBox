package lanchat

import (
	"strings"
	"testing"
)

// 颜文字库：每个分区都要有足够条目，且同一条目只出现在一个分区里。
// 数据来自内嵌的 assets/emoji/kaomoji.json，本用例同时兜住「文件缺失/解析失败」。
func TestCharEmoteGroupsWellFormed(t *testing.T) {
	keys := emoteCategories()
	if len(keys) < 6 {
		t.Fatalf("分区只有 %d 个，至少要有常用/开心/难过/生气/惊讶/无奈等分区", len(keys))
	}
	seen := map[string]string{}
	for _, key := range keys {
		items := emotesOf(key)
		if len(items) < 15 {
			t.Fatalf("分区 %s 只有 %d 条，至少 15 条", key, len(items))
		}
		for _, item := range items {
			if strings.TrimSpace(item) == "" {
				t.Fatalf("分区 %s 里有空条目", key)
			}
			if prev, ok := seen[item]; ok {
				t.Fatalf("条目 %q 同时出现在 %s 与 %s", item, prev, key)
			}
			seen[item] = key
		}
	}
	if len(seen) < 150 {
		t.Fatalf("颜文字共 %d 条，太少（目标 150+）", len(seen))
	}
}

// 未知分区回落到第一个分区，与 emoji/表情包的分区回落一致。
func TestEmotesOfFallsBackToFirstGroup(t *testing.T) {
	first := emoteCategories()[0]
	if got := emotesOf(first); len(got) == 0 {
		t.Fatalf("分区 %s 没有条目", first)
	}
	if got := emotesOf("no-such-group"); len(got) != len(emotesOf(first)) {
		t.Fatalf("未知分区应回落到 %s，实际拿到 %d 条", first, len(got))
	}
}

// 签名 emoji 选择器：每组非空，且每个字形都以标准 emoji 开头（含变体选择符的组合）。
func TestSignatureEmojiGroupsAreStandard(t *testing.T) {
	if len(signatureEmojiGroups) < 8 {
		t.Fatalf("签名 emoji 分组只有 %d 个", len(signatureEmojiGroups))
	}
	total := 0
	for _, group := range signatureEmojiGroups {
		if len(group.Glyph) < 10 {
			t.Fatalf("分组 %s 只有 %d 个 emoji", group.Key, len(group.Glyph))
		}
		for _, glyph := range group.Glyph {
			total++
			if lead := signatureLead(glyph); lead != glyph {
				t.Fatalf("分组 %s 的 %q 不是以单个标准 emoji 开头：lead=%q", group.Key, glyph, lead)
			}
		}
	}
	if total < 250 {
		t.Fatalf("签名 emoji 共 %d 个，太少（目标 250+）", total)
	}
}
