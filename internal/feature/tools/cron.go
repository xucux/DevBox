package tools

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/vivaui/viva/ui"
)

// cronScanMinutes 是查找下次运行时间的上限（约 5 年）。
const cronScanMinutes = 5 * 366 * 24 * 60

// cronState 是 Cron 解析的状态。
type cronState struct {
	expr    string
	count   int
	summary string
	next    []string
	nextRaw string
	err     string
	loaded  bool
}

// cronField 是一段的解析结果：按取值下标置位，wildcard 表示原始就是 * 或 ?。
type cronField struct {
	set      []bool
	wildcard bool
}

func (f cronField) has(v int) bool { return v >= 0 && v < len(f.set) && f.set[v] }

// list 返回排序后的取值，供界面展示。
func (f cronField) list() string {
	if f.wildcard {
		return "*"
	}
	parts := make([]string, 0, len(f.set))
	for i, on := range f.set {
		if on {
			parts = append(parts, strconv.Itoa(i))
		}
	}
	return strings.Join(parts, ",")
}

// cronSchedule 是解析后的 5 段表达式。
type cronSchedule struct {
	minute, hour, dom, month, dow cronField
	domRestricted, dowRestricted  bool
}

// matches 判断某一分钟是否触发。
//
// 日与周同时受限时按 Vixie cron 的「或」语义：任一满足即触发。
func (s *cronSchedule) matches(t time.Time) bool {
	if !s.minute.has(t.Minute()) || !s.hour.has(t.Hour()) || !s.month.has(int(t.Month())) {
		return false
	}
	domOK := s.dom.has(t.Day())
	dowOK := s.dow.has(int(t.Weekday()))
	if s.domRestricted && s.dowRestricted {
		return domOK || dowOK
	}
	return domOK && dowOK
}

// nextTimes 从 from 之后逐分钟查找，返回最多 n 个触发时间。
func (s *cronSchedule) nextTimes(from time.Time, n int) []time.Time {
	out := make([]time.Time, 0, n)
	t := from.Truncate(time.Minute).Add(time.Minute)
	for i := 0; i < cronScanMinutes && len(out) < n; i++ {
		if s.matches(t) {
			out = append(out, t)
		}
		t = t.Add(time.Minute)
	}
	return out
}

var (
	cronMonths = map[string]int{
		"jan": 1, "feb": 2, "mar": 3, "apr": 4, "may": 5, "jun": 6,
		"jul": 7, "aug": 8, "sep": 9, "oct": 10, "nov": 11, "dec": 12,
	}
	cronWeekdays = map[string]int{
		"sun": 0, "mon": 1, "tue": 2, "wed": 3, "thu": 4, "fri": 5, "sat": 6,
	}
	cronMacros = map[string]string{
		"@hourly":   "0 * * * *",
		"@daily":    "0 0 * * *",
		"@midnight": "0 0 * * *",
		"@weekly":   "0 0 * * 0",
		"@monthly":  "0 0 1 * *",
		"@yearly":   "0 0 1 1 *",
		"@annually": "0 0 1 1 *",
	}
)

// parseCron 解析标准 5 段表达式或常用宏。
func parseCron(expr string) (*cronSchedule, error) {
	expr = strings.TrimSpace(expr)
	if expr == "" {
		return nil, errors.New("表达式为空")
	}
	if strings.HasPrefix(expr, "@") {
		expanded, ok := cronMacros[strings.ToLower(expr)]
		if !ok {
			return nil, fmt.Errorf("未知的宏 %s", expr)
		}
		expr = expanded
	}
	fields := strings.Fields(expr)
	if len(fields) != 5 {
		return nil, fmt.Errorf("需要 5 段（分 时 日 月 周），得到 %d 段", len(fields))
	}

	minute, err := parseCronField(fields[0], 0, 59, nil)
	if err != nil {
		return nil, fmt.Errorf("分: %w", err)
	}
	hour, err := parseCronField(fields[1], 0, 23, nil)
	if err != nil {
		return nil, fmt.Errorf("时: %w", err)
	}
	dom, err := parseCronField(fields[2], 1, 31, nil)
	if err != nil {
		return nil, fmt.Errorf("日: %w", err)
	}
	month, err := parseCronField(fields[3], 1, 12, cronMonths)
	if err != nil {
		return nil, fmt.Errorf("月: %w", err)
	}
	dow, err := parseCronField(fields[4], 0, 7, cronWeekdays)
	if err != nil {
		return nil, fmt.Errorf("周: %w", err)
	}

	return &cronSchedule{
		minute:        minute,
		hour:          hour,
		dom:           dom,
		month:         month,
		dow:           dow,
		domRestricted: !dom.wildcard,
		dowRestricted: !dow.wildcard,
	}, nil
}

// parseCronField 解析一段，支持 * ? 列表 区间 步长。
func parseCronField(text string, minValue, maxValue int, names map[string]int) (cronField, error) {
	field := cronField{set: make([]bool, maxValue+1)}
	if text == "*" || text == "?" {
		for i := minValue; i <= maxValue; i++ {
			field.set[i] = true
		}
		field.wildcard = true
	} else {
		for _, part := range strings.Split(text, ",") {
			part = strings.TrimSpace(part)
			if part == "" {
				return field, errors.New("空的列表项")
			}
			step := 1
			if idx := strings.IndexByte(part, '/'); idx >= 0 {
				stepText := part[idx+1:]
				part = part[:idx]
				n, err := strconv.Atoi(stepText)
				if err != nil || n <= 0 {
					return field, fmt.Errorf("步长 %q 不合法", stepText)
				}
				step = n
			}

			lo, hi := 0, 0
			switch {
			case part == "*":
				lo, hi = minValue, maxValue
			case strings.Contains(part, "-"):
				bounds := strings.SplitN(part, "-", 2)
				a, err := parseCronValue(bounds[0], names)
				if err != nil {
					return field, err
				}
				b, err := parseCronValue(bounds[1], names)
				if err != nil {
					return field, err
				}
				lo, hi = a, b
			default:
				v, err := parseCronValue(part, names)
				if err != nil {
					return field, err
				}
				lo, hi = v, v
				if step != 1 {
					// "5/15" 表示从 5 开始每 15。
					hi = maxValue
				}
			}
			if lo < minValue || hi > maxValue || lo > hi {
				return field, fmt.Errorf("%q 超出范围 %d-%d", part, minValue, maxValue)
			}
			for v := lo; v <= hi; v += step {
				field.set[v] = true
			}
		}
	}

	// 星期 7 与 0 都是周日，统一归一到 0。
	if maxValue == 7 && field.set[7] {
		field.set[0] = true
		field.set[7] = false
	}
	return field, nil
}

// parseCronValue 解析数字或月份/星期的英文缩写。
func parseCronValue(text string, names map[string]int) (int, error) {
	text = strings.ToLower(strings.TrimSpace(text))
	if names != nil {
		if v, ok := names[text]; ok {
			return v, nil
		}
	}
	v, err := strconv.Atoi(text)
	if err != nil {
		return 0, fmt.Errorf("无法识别的值 %q", text)
	}
	return v, nil
}

// cronView 是 Cron 解析页。
func (f *Feature) cronView(c ui.C) {
	i18n := f.deps.I18n
	if !f.cron.loaded {
		f.cron.loaded = true
		// 首次进入先把默认表达式解析出来，页面不至于空着。
		f.runCron()
	}
	f.errorBar(c, &f.cron.err)

	ui.Row(c).FillWidth().Gap(8).Items(ui.Center).Children(func() {
		field := ui.TextField(c, &f.cron.expr, "", "*/15 * * * *").FillWidth().Grow(1).Mono()
		if field.Submitted() {
			f.runCron()
		}
		ui.Text(c, i18n.T("tools.cron.count")).FontSize(11).Muted()
		ui.Select(c, &f.cron.count, []int{5, 10}, intLabel)
		if ui.Button(c, i18n.T("tools.cron.parse")).Clicked() {
			f.runCron()
		}
	})

	ui.Text(c, i18n.T("tools.cron.hint")).FontSize(10).Muted()

	if f.cron.summary == "" {
		ui.Text(c, i18n.T("tools.cron.empty")).FontSize(11).Muted()
		return
	}

	ui.Row(c).FillWidth().Grow(1).Gap(12).Children(func() {
		ui.Column(c).Width(300).FillHeight().Gap(6).Children(func() {
			ui.Text(c, i18n.T("tools.cron.fields")).FontSize(11).Muted()
			ui.TextArea(c, &f.cron.summary, "", "").FillWidth().Grow(1).Mono().ReadOnly(true)
		})
		ui.Column(c).Grow(1).FillHeight().Gap(6).Children(func() {
			ui.Row(c).FillWidth().Gap(6).Items(ui.Center).Children(func() {
				ui.Text(c, i18n.T("tools.cron.next")).FontSize(11).Muted()
				ui.Spacer(c)
				if ui.Button(c, i18n.T("tools.copyResult")).Outline().Small().Clicked() {
					f.copyText(f.cron.nextRaw, &f.cron.err)
				}
			})
			ui.Scroll(c).Grow(1).FillWidth().Children(func() {
				for _, item := range f.cron.next {
					ui.Text(c, item).FontSize(12).Mono()
				}
			})
		})
	})
}

// runCron 解析表达式并列出下次运行时间。
func (f *Feature) runCron() {
	sched, err := parseCron(f.cron.expr)
	if err != nil {
		f.cron.summary, f.cron.next, f.cron.nextRaw = "", nil, ""
		f.cron.err = err.Error()
		f.invalidate()
		return
	}
	times := sched.nextTimes(time.Now(), f.cron.count)
	if len(times) == 0 {
		f.cron.summary, f.cron.next, f.cron.nextRaw = "", nil, ""
		f.cron.err = "未来 5 年内不会触发"
		f.invalidate()
		return
	}

	i18n := f.deps.I18n
	f.cron.summary = strings.Join([]string{
		i18n.T("tools.cron.field.minute") + ": " + sched.minute.list(),
		i18n.T("tools.cron.field.hour") + ": " + sched.hour.list(),
		i18n.T("tools.cron.field.dom") + ": " + sched.dom.list(),
		i18n.T("tools.cron.field.month") + ": " + sched.month.list(),
		i18n.T("tools.cron.field.dow") + ": " + sched.dow.list(),
	}, "\n")

	f.cron.next = make([]string, len(times))
	for i, t := range times {
		f.cron.next[i] = t.Format("2006-01-02 15:04")
	}
	f.cron.nextRaw = strings.Join(f.cron.next, "\n")
	f.cron.err = ""
	f.invalidate()
}
