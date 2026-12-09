package tools

import (
	"crypto/rand"
	"fmt"

	"github.com/vivaui/viva/ui"
)

// uuidState 是 UUID 生成器的状态。
type uuidState struct {
	items []string
	err   string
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
		f.uuid.items = append(f.uuid.items, id)
	}
	if len(f.uuid.items) > 50 {
		f.uuid.items = f.uuid.items[len(f.uuid.items)-50:]
	}
	f.uuid.err = ""
	f.invalidate()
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

// newUUIDv4 生成 RFC 4122 v4 UUID。
func newUUIDv4() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	b[6] = (b[6] & 0x0f) | 0x40 // version 4
	b[8] = (b[8] & 0x3f) | 0x80 // variant 10
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16]), nil
}
