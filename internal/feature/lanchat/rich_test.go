package lanchat

import (
	"testing"

	"github.com/xucux/devbox/internal/kit"
)

func TestParseSegments(t *testing.T) {
	cases := []struct {
		name string
		text string
		want []segment
	}{
		{"纯文本", "你好啊", []segment{{Kind: segText, Text: "你好啊"}}},
		{"单个 emoji", "[微笑]", []segment{{Kind: segEmoji, Name: "微笑"}}},
		{"emoji 夹在文字中间", "你好[微笑]呀", []segment{
			{Kind: segText, Text: "你好"},
			{Kind: segEmoji, Name: "微笑"},
			{Kind: segText, Text: "呀"},
		}},
		{"连续 emoji", "[微笑][呲牙]", []segment{
			{Kind: segEmoji, Name: "微笑"},
			{Kind: segEmoji, Name: "呲牙"},
		}},
		{"未知标记原样保留", "这个 [并不存在] 标记", []segment{{Kind: segText, Text: "这个 [并不存在] 标记"}}},
		{"表情包", "[贴图:p01-03]", []segment{{Kind: segSticker, ID: "p01-03"}}},
		{"表情包夹在文字中间", "看这个[贴图:p01-03]哈哈", []segment{
			{Kind: segText, Text: "看这个"},
			{Kind: segSticker, ID: "p01-03"},
			{Kind: segText, Text: "哈哈"},
		}},
		{"未知表情包 ID", "[贴图:p99-99]", []segment{{Kind: segText, Text: "[贴图:p99-99]"}}},
		{"未闭合的方括号", "未闭合[微笑", []segment{{Kind: segText, Text: "未闭合[微笑"}}},
		{"只有一个方括号", "[", []segment{{Kind: segText, Text: "["}}},
		{"空文本", "", []segment{{Kind: segText, Text: ""}}},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := parseSegments(tc.text)
			if len(got) != len(tc.want) {
				t.Fatalf("parseSegments(%q) = %+v, want %+v", tc.text, got, tc.want)
			}
			for i := range got {
				if got[i] != tc.want[i] {
					t.Fatalf("第 %d 段 = %+v, want %+v", i, got[i], tc.want[i])
				}
			}
		})
	}
}

func TestTokenHelpers(t *testing.T) {
	if got := emojiToken("微笑"); got != "[微笑]" {
		t.Fatalf("emojiToken = %q", got)
	}
	if got := stickerToken("p01-03"); got != "[贴图:p01-03]" {
		t.Fatalf("stickerToken = %q", got)
	}
	if !hasStickerToken("看[贴图:p01-03]") {
		t.Fatal("hasStickerToken 应为真")
	}
	if hasStickerToken("看[微笑]") {
		t.Fatal("emoji 标记不应被当成表情包")
	}
}

func TestCatalogLoads(t *testing.T) {
	if got := len(emojiCatalog()); got != 109 {
		t.Fatalf("emoji 数量 = %d, want 109", got)
	}
	if got := len(emojiCategories()); got != 5 {
		t.Fatalf("emoji 分类数 = %d, want 5", got)
	}
	if got := len(stickerCatalog()); got != 216 {
		t.Fatalf("表情包数量 = %d, want 216", got)
	}
	if got := len(stickerPackIDs()); got != 9 {
		t.Fatalf("表情包分包数 = %d, want 9", got)
	}
	if !hasEmoji("微笑") || hasEmoji("并不存在") {
		t.Fatal("emoji 命中判断不对")
	}
	if !hasSticker("p01-01") || hasSticker("p99-01") {
		t.Fatal("表情包命中判断不对")
	}
	if got := len(stickersOfPack("p01")); got != 24 {
		t.Fatalf("p01 张数 = %d, want 24", got)
	}
}

func TestEmojiAndStickerBitmaps(t *testing.T) {
	i18n, err := kit.NewI18n(kit.LangZH)
	if err != nil {
		t.Fatal(err)
	}
	feature := New(Deps{I18n: i18n})

	emoji := feature.emojiBitmap("微笑", emojiDisplaySize)
	if emoji == nil {
		t.Fatal("emoji 位图为空")
	}
	if emoji.Width > emojiDisplaySize || emoji.Height > emojiDisplaySize {
		t.Fatalf("emoji 位图过大: %dx%d", emoji.Width, emoji.Height)
	}
	if emoji.Width != emojiDisplaySize || emoji.Height != emojiDisplaySize {
		t.Fatalf("emoji 位图应保持正方形: %dx%d", emoji.Width, emoji.Height)
	}

	sticker := feature.stickerBitmap("p01-01", stickerDisplaySize)
	if sticker == nil {
		t.Fatal("表情包位图为空")
	}
	if sticker.Width > stickerDisplaySize || sticker.Height > stickerDisplaySize {
		t.Fatalf("表情包位图过大: %dx%d", sticker.Width, sticker.Height)
	}
	if sticker.Width == 0 || sticker.Height == 0 {
		t.Fatal("表情包位图尺寸为 0")
	}

	if feature.emojiBitmap("并不存在", emojiDisplaySize) != nil {
		t.Fatal("未知 emoji 应返回 nil")
	}
	if feature.stickerBitmap("p99-01", stickerDisplaySize) != nil {
		t.Fatal("未知表情包应返回 nil")
	}
}

func TestPushRecentKeepsNewestFirst(t *testing.T) {
	list := []string{"a", "b", "c"}
	list = pushRecent(list, "b", 3)
	if len(list) != 3 || list[0] != "b" || list[1] != "a" || list[2] != "c" {
		t.Fatalf("pushRecent = %v", list)
	}
	list = pushRecent(list, "d", 3)
	if len(list) != 3 || list[0] != "d" || list[1] != "b" || list[2] != "a" {
		t.Fatalf("pushRecent 超限后 = %v", list)
	}
	if got := pushRecent(list, "  ", 3); len(got) != 3 {
		t.Fatalf("空项不应改变列表: %v", got)
	}
}
