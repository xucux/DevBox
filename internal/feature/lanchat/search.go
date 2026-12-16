package lanchat

import (
	"strconv"
	"time"

	"github.com/vivaui/viva/ui"

	"github.com/xucux/devbox/internal/kit"
)

// 聊天记录检索弹窗：会话内关键字 + 时间范围，底部提供范围清除。
//
// 定位是「快速找到并跳回主列表」：结果行刻意做密（单行、小字号），一个屏
// 尽量多看几条；更早于主列表加载范围（reloadChat 的 300 条）的结果可以看
// 摘要，但点过去定位不了——照实受限，不做按需加载历史的大改。

// searchResultLimit 是单次检索返回的消息条数上限。
const searchResultLimit = 1000

// 时间范围预设下标（searchRange 字段取值）。
const (
	searchRangeAll   = 0
	searchRangeToday = 1
	searchRangeWeek  = 2
	searchRangeMonth = 3
)

// openChatSearch 打开当前会话的检索弹窗并跑一次空条件检索。
func (f *Feature) openChatSearch(convID string) {
	if f.chat == nil || convID == "" {
		return
	}
	f.searchConv = convID
	f.searchQuery = ""
	f.searchSeen = ""
	f.searchRange = searchRangeAll
	f.searchClearArm = false
	f.searchNotice = ""
	// 选区偏移只对上一次的结果集有意义：换会话重新搜就丢掉。
	f.searchSelects = nil
	f.searchOpen = true
	f.runSearch()
	f.invalidate()
}

// searchRangeBounds 返回当前预设的时间范围；零值表示该侧无界。
func (f *Feature) searchRangeBounds() (from, to time.Time) {
	now := time.Now()
	switch f.searchRange {
	case searchRangeToday:
		y, m, d := now.Local().Date()
		return time.Date(y, m, d, 0, 0, 0, 0, now.Local().Location()), time.Time{}
	case searchRangeWeek:
		return now.Add(-7 * 24 * time.Hour), time.Time{}
	case searchRangeMonth:
		return now.Add(-30 * 24 * time.Hour), time.Time{}
	default:
		return time.Time{}, time.Time{}
	}
}

// runSearch 按当前关键字与时间范围查库刷新结果；窗口线程调用。
func (f *Feature) runSearch() {
	if f.chat == nil || f.searchConv == "" {
		f.searchResults = nil
		return
	}
	from, to := f.searchRangeBounds()
	results, err := f.chat.SearchMessages(f.searchConv, f.searchQuery, from, to, searchResultLimit)
	if err != nil {
		f.toastError(err.Error())
		f.searchResults = nil
		return
	}
	f.searchResults = results
}

// searchDialog 是聊天记录检索弹窗；挂在 View 根部与 filesDialog 并列。
func (f *Feature) searchDialog(c ui.C) {
	if !f.searchOpen {
		return
	}
	i18n := f.deps.I18n

	// 不给 footer：标题栏 ×、Esc、点遮罩都能关闭，再放一颗关闭按钮是重复的。
	// body/footer 均可为 nil，footer 传 nil 即整块不渲染。
	ui.Modal(c, &f.searchOpen, i18n.T("lanchat.search.title"), ui.ModalSpec{Width: 660, Height: 520},
		func() {
			ui.Column(c).Fill().Gap(8).Children(func() {
				// 检索词：绑定 *string，与上帧快照 searchSeen 比对，变了就查库。
				// 文本输入本身会触发重绘，检测放在 List 声明之前，当帧就能看到新结果。
				ui.Row(c).FillWidth().Items(ui.Center).Gap(8).Children(func() {
					ui.Icon(c, kit.IconActionSearch).Size(16, 16).Color(c.Theme().MutedForeground)
					ui.TextField(c, &f.searchQuery, "", i18n.T("lanchat.search.placeholder")).FillWidth().Grow(1)
					ui.Text(c, i18n.Tf("lanchat.search.count", "n", strconv.Itoa(len(f.searchResults)))).
						FontSize(10).Muted()
				})
				if f.searchQuery != f.searchSeen {
					f.searchSeen = f.searchQuery
					f.searchClearArm = false
					f.runSearch()
				}

				// 时间范围 chips：同时约束检索与清除。
				ui.Row(c).FillWidth().Items(ui.Center).Gap(6).Children(func() {
					for idx := 0; idx <= searchRangeMonth; idx++ {
						cc := c.Key("lanchat.search.range." + strconv.Itoa(idx))
						btn := ui.Button(cc, f.searchRangeLabel(idx))
						if f.searchRange == idx {
							btn = btn.Outline()
						} else {
							btn = btn.Ghost()
						}
						if btn.Clicked() {
							f.searchRange = idx
							f.searchClearArm = false
							f.runSearch()
						}
					}
				})

				if len(f.searchResults) == 0 {
					ui.Column(c).Grow(1).FillWidth().Items(ui.Center).Children(func() {
						ui.Text(c, i18n.T("lanchat.search.empty")).FontSize(12).Muted().Pad(24)
					})
				} else {
					ui.List(c, &f.searchList, len(f.searchResults), f.searchResultRow).
						Grow(1).FillWidth().Label(i18n.T("lanchat.search.title"))
					if f.searchList.Changed() {
						f.jumpToSearchResult(f.searchList.Selected())
					}
				}

				ui.Divider(c)
				f.searchClearSection(c)
			})
		}, nil)

	if !f.searchOpen {
		f.searchConv = ""
		f.searchQuery = ""
		f.searchSeen = ""
		f.searchResults = nil
		f.searchClearArm = false
		f.searchNotice = ""
	}
}

// searchRangeLabel 返回时间范围预设的文案。
func (f *Feature) searchRangeLabel(idx int) string {
	i18n := f.deps.I18n
	switch idx {
	case searchRangeToday:
		return i18n.T("lanchat.search.rangeToday")
	case searchRangeWeek:
		return i18n.T("lanchat.search.rangeWeek")
	case searchRangeMonth:
		return i18n.T("lanchat.search.rangeMonth")
	}
	return i18n.T("lanchat.search.rangeAll")
}

// searchResultRow 是一条检索结果：单行「时间 昵称 摘要」，尽量密。
func (f *Feature) searchResultRow(row ui.ListRow) {
	if row.Index < 0 || row.Index >= len(f.searchResults) {
		return
	}
	msg := f.searchResults[row.Index]
	theme := row.C.Theme()
	own := msg.From == f.ident.NodeID
	nick := f.senderName(msg)
	row.Element.PadX(10).PadY(2).FillWidth().Gap(8).Items(ui.Center)
	row.Element.Children(func() {
		// 时间/昵称/摘要在选择区里：能拖选、双击选词、Ctrl+C 复制，
		// 右键还是「复制 / 全选」。整行不再当按钮——那会把行内文字排除在选择区外
		// （framework 里「带 Hit 的控件」内部的文字不参与选择），跳转交给行尾按钮。
		ui.TextSelectionArea(row.C, f.searchSelectArea(msg.ID)).Grow(1).Children(func() {
			ui.Row(row.C).FillWidth().Items(ui.Center).Gap(8).Children(func() {
				ui.Text(row.C, searchTimeText(msg.TS)).FontSize(10).Muted()
				nameText := ui.Text(row.C, nick).FontSize(11).Bold()
				if own {
					nameText = nameText.Color(theme.Primary)
				}
				summary := previewText(msg)
				if summary == "" {
					summary = msg.Text
				}
				ui.Text(row.C, summary).FontSize(11).Grow(1).Ellipsis()
			})
		})
		jumpLabel := f.deps.I18n.T("lanchat.search.jump")
		if chatIconButton(row.C, kit.IconChevronRight, jumpLabel).Clicked() {
			f.jumpToSearchResult(row.Index)
		}
	})
}

// searchTimeText 格式化检索结果的时间列：今年省年份，往年的带上。
func searchTimeText(ts time.Time) string {
	local := ts.Local()
	if local.Year() == time.Now().Local().Year() {
		return local.Format("01-02 15:04")
	}
	return local.Format("2006-01-02 15:04")
}

// jumpToSearchResult 关掉弹窗并尝试定位到主聊天列表里的那条消息。
// 主列表只加载最近 300 条，更早的结果定位不了（只能看摘要）。
func (f *Feature) jumpToSearchResult(index int) {
	if index < 0 || index >= len(f.searchResults) {
		return
	}
	target := f.searchResults[index].ID
	f.searchOpen = false
	for idx, msg := range f.messages {
		if msg.ID == target {
			f.msgList.ScrollTo(idx, ui.ListCenter)
			break
		}
	}
	f.invalidate()
}

// searchClearSection 是弹窗底部的清除区：按当前时间范围删除本会话记录，
// 两段确认（与群成员踢人的 kickConfirm 模式一致）。
func (f *Feature) searchClearSection(c ui.C) {
	i18n := f.deps.I18n
	ui.Row(c).FillWidth().Items(ui.Center).Gap(8).Children(func() {
		scope := i18n.Tf("lanchat.search.clearScope", "range", f.searchRangeLabel(f.searchRange))
		ui.Text(c, scope).FontSize(10).Muted().Grow(1).Ellipsis()

		label := i18n.T("lanchat.search.clear")
		if f.searchClearArm {
			label = i18n.T("lanchat.search.clearConfirm")
		}
		if ui.Button(c, label).DestructiveOutline().Small().Clicked() {
			if !f.searchClearArm {
				// 第一段：只武装，下一帧按钮变成「确认清除」。
				f.searchClearArm = true
				f.invalidate()
				return
			}
			f.clearSearchRange()
		}
		if f.searchNotice != "" {
			ui.Text(c, f.searchNotice).FontSize(10).Muted()
		}
	})
}

// clearSearchRange 执行清除：删除当前会话在选定时间范围内的消息，
// 刷新主列表与检索结果。清除范围随当前选中的时间预设走。
func (f *Feature) clearSearchRange() {
	if f.chat == nil || f.searchConv == "" {
		return
	}
	from, to := f.searchRangeBounds()
	deleted, err := f.chat.DeleteMessages(f.searchConv, from, to)
	if err != nil {
		f.toastError(err.Error())
		f.searchNotice = ""
		f.invalidate()
		return
	}
	f.searchClearArm = false
	f.searchNotice = f.deps.I18n.Tf("lanchat.search.cleared", "n", strconv.Itoa(deleted))
	f.reloadChat()
	f.runSearch()
	f.invalidate()
}
