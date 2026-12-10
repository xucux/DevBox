package tools

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/vivaui/viva/ui"
)

// 雪花 ID 的位布局（经典 Snowflake）：
// 1 位符号（恒 0）| 41 位毫秒时间 | 5 位数据中心 | 5 位机器 | 12 位序列。
const (
	snowflakeSeqBits    = 12
	snowflakeWorkerBits = 5
	snowflakeDCBits     = 5

	snowflakeSeqMask    int64 = 1<<snowflakeSeqBits - 1
	snowflakeWorkerMask int64 = 1<<snowflakeWorkerBits - 1
	snowflakeDCMask     int64 = 1<<snowflakeDCBits - 1
	// snowflakeMsMask 是 41 位毫秒时间戳的上限（约 69.7 年）。
	snowflakeMsMask int64 = 1<<41 - 1

	maxSnowflakeDC     = 1<<snowflakeDCBits - 1
	maxSnowflakeWorker = 1<<snowflakeWorkerBits - 1
)

// snowflakeEpoch 是时间的起算点：2020-01-01 00:00:00 UTC。
//
// 不用 1970：41 位从 1970 起算会在 2039 年就溢出；从 2020 起算可用到 2089 年。
// 与其他实现互认 ID 时纪元必须一致，本工具的反解也只按这个纪元解释。
var snowflakeEpoch = time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)

// snowState 是雪花 ID 工具的状态。
type snowState struct {
	dc     int
	worker int
	count  int

	// gen 记住上一毫秒与序列；换数据中心/机器号时重建。
	gen *snowflakeGen

	items []string
	err   string

	decodeInput string
	decodeNote  string
	decodeBad   bool
}

// snowflakeGen 发号器：同一毫秒内序列递增，用满后借下一毫秒，时钟回拨时停在上一毫秒。
type snowflakeGen struct {
	dc, worker int64
	lastMs     int64
	seq        int64
}

// newSnowflakeGen 构造发号器；越界的数据中心/机器号按掩码截断（界面只给合法值）。
func newSnowflakeGen(dc, worker int) *snowflakeGen {
	return &snowflakeGen{
		dc:     int64(dc) & snowflakeDCMask,
		worker: int64(worker) & snowflakeWorkerMask,
	}
}

// Next 按当前时刻发一个 ID。
//
// 序列用满 4096 条/毫秒时把毫秒时间戳 +1 继续发，而不是等待时钟：
// 发号在窗口线程上跑，等 1ms 也是阻塞；借用毫秒只影响 ID 里的时间戳（最多几百微秒的偏差），
// 换来的是严格递增且绝不重复。
func (g *snowflakeGen) Next(now time.Time) (int64, error) {
	ms := now.UnixMilli() - snowflakeEpoch.UnixMilli()
	if ms < 0 {
		return 0, errors.New("系统时间早于雪花纪元 2020-01-01")
	}
	switch {
	case ms > g.lastMs:
		g.seq = 0
	case ms == g.lastMs:
		g.seq++
	default:
		// 时钟回拨：停在上一毫秒继续发号，避免和已发出的 ID 撞号。
		ms = g.lastMs
		g.seq++
	}
	if g.seq > snowflakeSeqMask {
		ms = g.lastMs + 1
		g.seq = 0
	}
	if ms > snowflakeMsMask {
		return 0, errors.New("系统时间超出雪花 ID 可表示的范围（2089 年后）")
	}
	g.lastMs = ms
	return ms<<(snowflakeSeqBits+snowflakeWorkerBits+snowflakeDCBits) |
		g.dc<<(snowflakeSeqBits+snowflakeWorkerBits) |
		g.worker<<snowflakeSeqBits |
		g.seq, nil
}

// snowflakeParts 是反解结果。
type snowflakeParts struct {
	at     time.Time
	dc     int64
	worker int64
	seq    int64
}

// decodeSnowflake 把 ID 拆回时间、数据中心、机器号与序列号。
func decodeSnowflake(id int64) (snowflakeParts, error) {
	if id <= 0 {
		return snowflakeParts{}, errors.New("ID 必须是正整数")
	}
	ms := id >> (snowflakeSeqBits + snowflakeWorkerBits + snowflakeDCBits)
	if ms > snowflakeMsMask {
		return snowflakeParts{}, errors.New("超出雪花 ID 的 41 位时间范围")
	}
	return snowflakeParts{
		at:     snowflakeEpoch.Add(time.Duration(ms) * time.Millisecond),
		dc:     (id >> (snowflakeSeqBits + snowflakeWorkerBits)) & snowflakeDCMask,
		worker: (id >> snowflakeSeqBits) & snowflakeWorkerMask,
		seq:    id & snowflakeSeqMask,
	}, nil
}

// snowflakeView 是雪花 ID 工具：参数 + 生成列表 + 粘贴反解。
func (f *Feature) snowflakeView(c ui.C) {
	i18n := f.deps.I18n
	f.errorBar(c, &f.snow.err)

	ui.Row(c).FillWidth().Gap(10).Items(ui.Center).Children(func() {
		ui.Text(c, i18n.T("tools.snow.dc")).FontSize(11).Muted()
		ui.Select(c, &f.snow.dc, rangeInts(maxSnowflakeDC), intLabel)
		ui.Text(c, i18n.T("tools.snow.worker")).FontSize(11).Muted()
		ui.Select(c, &f.snow.worker, rangeInts(maxSnowflakeWorker), intLabel)
		ui.Text(c, i18n.T("tools.snow.count")).FontSize(11).Muted()
		ui.Choice(c, &f.snow.count, []int{1, 5, 10}, intLabel)
		if ui.Button(c, i18n.T("tools.snow.generate")).Clicked() {
			f.runSnowflake()
		}
		if ui.Button(c, i18n.T("tools.copyAll")).Ghost().Small().Clicked() {
			f.copyText(uuidAll(f.snow.items), &f.snow.err)
		}
	})

	ui.Text(c, i18n.T("tools.snow.hint")).FontSize(11).Muted()

	if len(f.snow.items) == 0 {
		ui.Text(c, i18n.T("tools.snow.empty")).FontSize(11).Muted()
	} else {
		ui.Scroll(c).Grow(1).FillWidth().Children(func() {
			for i := range f.snow.items {
				cc := c.KeyInt(9000 + i)
				id := f.snow.items[i]
				ui.Row(cc).FillWidth().Gap(8).Items(ui.Center).Children(func() {
					ui.Text(cc, id).Mono().FontSize(12)
					ui.Spacer(cc)
					if ui.Button(cc, i18n.T("tools.copy")).Ghost().Small().Clicked() {
						f.copyText(id, &f.snow.err)
					}
				})
			}
		})
	}

	ui.Divider(c)

	ui.Row(c).FillWidth().Gap(10).Items(ui.Center).Children(func() {
		ui.Text(c, i18n.T("tools.snow.decode")).FontSize(11).Muted()
		ui.TextField(c, &f.snow.decodeInput, "", i18n.T("tools.snow.decodePlaceholder")).Width(320)
		if ui.Button(c, i18n.T("tools.snow.decodeBtn")).Ghost().Small().Clicked() {
			f.decodeInputSnowflake()
		}
	})
	if f.snow.decodeNote != "" {
		text := ui.Text(c, f.snow.decodeNote).FontSize(11)
		if f.snow.decodeBad {
			text.Color(c.Theme().Danger)
		} else {
			text.Muted()
		}
	}
}

// runSnowflake 按当前参数发一批 ID（最多保留 50 条，与 UUID 一致）。
func (f *Feature) runSnowflake() {
	g := f.snow.gen
	if g == nil || g.dc != int64(f.snow.dc) || g.worker != int64(f.snow.worker) {
		g = newSnowflakeGen(f.snow.dc, f.snow.worker)
		f.snow.gen = g
	}

	// 整批用同一个时刻：同一毫秒内靠序列区分，正是雪花 ID 的正常形态。
	now := time.Now()
	for range f.snow.count {
		id, err := g.Next(now)
		if err != nil {
			f.snow.err = fmt.Sprintf("%s: %v", f.deps.I18n.T("tools.snow.failed"), err)
			f.invalidate()
			return
		}
		f.snow.items = append(f.snow.items, strconv.FormatInt(id, 10))
	}
	if len(f.snow.items) > 50 {
		f.snow.items = f.snow.items[len(f.snow.items)-50:]
	}
	f.snow.err = ""
	f.invalidate()
}

// decodeInputSnowflake 解析输入框里的 ID：成功给人话时间与各段，失败说清原因。
func (f *Feature) decodeInputSnowflake() {
	i18n := f.deps.I18n
	raw := strings.TrimSpace(f.snow.decodeInput)
	if raw == "" {
		f.snow.decodeNote = ""
		f.snow.decodeBad = false
		f.invalidate()
		return
	}
	id, err := strconv.ParseInt(raw, 10, 64)
	if err == nil {
		var parts snowflakeParts
		parts, err = decodeSnowflake(id)
		if err == nil {
			f.snow.decodeNote = i18n.Tf("tools.snow.decoded",
				"time", parts.at.Local().Format("2006-01-02 15:04:05.000"),
				"dc", strconv.FormatInt(parts.dc, 10),
				"worker", strconv.FormatInt(parts.worker, 10),
				"seq", strconv.FormatInt(parts.seq, 10))
			f.snow.decodeBad = false
			f.invalidate()
			return
		}
	}
	f.snow.decodeNote = fmt.Sprintf("%s: %v", i18n.T("tools.snow.decodeFailed"), err)
	f.snow.decodeBad = true
	f.invalidate()
}

// rangeInts 返回 0..n 的整数选项（Select 的候选值）。
func rangeInts(n int) []int {
	out := make([]int, n+1)
	for i := range out {
		out[i] = i
	}
	return out
}
