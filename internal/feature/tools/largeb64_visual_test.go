//go:build visual

package tools

import (
	"testing"
	"time"

	"github.com/vivaui/viva/gfx"
)

// TestLargeBase64Display 是回归测试：超长 Base64 只能显示截断预览，
// 否则一张照片的几 MB 单行字符串会让界面卡死几十秒。
func TestLargeBase64Display(t *testing.T) {
	feature := New(Deps{I18n: mustI18n(t)})
	feature.active = toolImage
	feature.image.pasted = ""
	feature.setImageResult(make([]byte, 4<<20), "png", &gfx.Bitmap{
		Pix: []byte{0, 0, 0, 255}, Width: 1, Height: 1, Stride: 4,
	})

	if len(feature.image.dataPreview) != imageB64PreviewLimit {
		t.Fatalf("预览长度 = %d，想要 %d", len(feature.image.dataPreview), imageB64PreviewLimit)
	}
	if len(feature.image.dataURI) <= imageB64PreviewLimit {
		t.Fatal("完整 Base64 应保留在状态里供复制")
	}

	start := time.Now()
	session := openToolsSession(t, feature)
	if err := session.Wait(300 * time.Millisecond); err != nil {
		t.Fatal(err)
	}
	if elapsed := time.Since(start); elapsed > 5*time.Second {
		t.Fatalf("截断预览仍然排版了 %v，超过 5 秒", elapsed)
	}
}
