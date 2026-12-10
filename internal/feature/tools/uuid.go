package tools

import (
	"crypto/rand"
	"fmt"
	"strings"

	"github.com/vivaui/viva/ui"
)

// uuidState 是 UUID 生成器的状态。
type uuidState struct {
	items []string
	// noHyphens 控制输出形式：勾上后 32 位小写十六进制，不勾是 8-4-4-4-12。
	noHyphens bool
	err       string
}

// uuidView 是 UUID 生成：一次一条或一批，逐条可复制。
func (f *Feature) uuidView(c ui.C) {
	i18n := f.deps.I18n
	f.errorBar(c, &f.uuid.err)

	ui.Row(c).FillWidth().Gap(8).Items(ui.Center).Children(func() {
		if ui.Button(c, i18n.T("tools.uuid.generate")).Clicked() {
			f.generateUUIDs(1)
		}
		if ui.Button(c, i18n.T("tools.uuid.generate5")).Outline().Clicked() {
			f.generateUUIDs(5)
		}
		if ui.Button(c, i18n.T("tools.uuid.copyAll")).Ghost().Clicked() {
			f.copyText(uuidAll(f.uuid.items), &f.uuid.err)
		}
	})

	ui.Row(c).FillWidth().Gap(10).Items(ui.Center).Children(func() {
		// 铁律 14：绑定值在首次读 Clicked() 时才写回，先存旧值再比对。
		before := f.uuid.noHyphens
		if ui.Checkbox(c, &f.uuid.noHyphens, i18n.T("tools.uuid.noHyphens")).Clicked() &&
			f.uuid.noHyphens != before {
			f.reformatUUIDs()
		}
		ui.Text(c, i18n.T("tools.uuid.noHyphensHint")).FontSize(11).Muted()
	})

	if len(f.uuid.items) == 0 {
		ui.Text(c, i18n.T("tools.uuid.empty")).FontSize(11).Muted()
		return
	}

	ui.Scroll(c).Grow(1).FillWidth().Children(func() {
		for i := range f.uuid.items {
			cc := c.KeyInt(4000 + i)
			id := f.uuid.items[i]
			ui.Row(cc).FillWidth().Gap(8).Items(ui.Center).Children(func() {
				ui.Text(cc, id).Mono().FontSize(12)
				ui.Spacer(cc)
				if ui.Button(cc, i18n.T("tools.copy")).Ghost().Small().Clicked() {
					f.copyText(id, &f.uuid.err)
				}
			})
		}
	})
}

// generateUUIDs 追加 n 条 v4 UUID（最多保留 50 条，避免无限增长）。
func (f *Feature) generateUUIDs(n int) {
	for range n {
		id, err := newUUIDv4()
		if err != nil {
			f.uuid.err = fmt.Sprintf("%s: %v", f.deps.I18n.T("tools.uuid.failed"), err)
			f.invalidate()
			return
		}
		f.uuid.items = append(f.uuid.items, formatUUID(id, !f.uuid.noHyphens))
	}
	if len(f.uuid.items) > 50 {
		f.uuid.items = f.uuid.items[len(f.uuid.items)-50:]
	}
	f.uuid.err = ""
	f.invalidate()
}

// reformatUUIDs 按当前选项把已有条目重排格式：两种形式都是同一串十六进制，往返无损。
func (f *Feature) reformatUUIDs() {
	for i, id := range f.uuid.items {
		f.uuid.items[i] = formatUUID(id, !f.uuid.noHyphens)
	}
	f.invalidate()
}

// formatUUID 把 UUID 统一成带横线或纯十六进制两种形式；长度不是 32 的输入原样返回。
func formatUUID(id string, hyphens bool) string {
	hex := strings.ReplaceAll(id, "-", "")
	if len(hex) != 32 {
		return id
	}
	if !hyphens {
		return hex
	}
	return fmt.Sprintf("%s-%s-%s-%s-%s", hex[0:8], hex[8:12], hex[12:16], hex[16:20], hex[20:32])
}

// uuidAll 把列表拼成每行一条，供「复制全部」。
func uuidAll(items []string) string {
	if len(items) == 0 {
		return ""
	}
	out := items[0]
	for _, id := range items[1:] {
		out += "\n" + id
	}
	return out
}

// newUUIDv4 生成 RFC 4122 v4 UUID（固定带横线的标准形式，输出形式由 formatUUID 决定）。
func newUUIDv4() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	b[6] = (b[6] & 0x0f) | 0x40 // version 4
	b[8] = (b[8] & 0x3f) | 0x80 // variant 10
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16]), nil
}
