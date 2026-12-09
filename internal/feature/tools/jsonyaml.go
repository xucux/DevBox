package tools

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/vivaui/viva/ui"
	"gopkg.in/yaml.v3"
)

// jsonState 是 JSON 工具的状态。
type jsonState struct {
	input  string
	output string
	err    string
}

// yamlState 是 YAML ↔ JSON 工具的状态。
type yamlState struct {
	input  string
	output string
	err    string
}

// jsonView 是 JSON 查看/编辑：格式化、压缩、校验。
func (f *Feature) jsonView(c ui.C) {
	i18n := f.deps.I18n
	f.errorBar(c, &f.json.err)

	ui.Row(c).FillWidth().Gap(8).Items(ui.Center).Children(func() {
		if ui.Button(c, i18n.T("tools.json.format")).Clicked() {
			f.runJSON("format")
		}
		if ui.Button(c, i18n.T("tools.json.minify")).Outline().Clicked() {
			f.runJSON("minify")
		}
		if ui.Button(c, i18n.T("tools.json.validate")).Ghost().Clicked() {
			f.runJSON("validate")
		}
		ui.Spacer(c)
		if ui.Button(c, i18n.T("tools.copyResult")).Outline().Small().Clicked() {
			f.copyText(f.json.output, &f.json.err)
		}
		if ui.Button(c, i18n.T("tools.clear")).Ghost().Small().Clicked() {
			f.json.input, f.json.output, f.json.err = "", "", ""
		}
	})

	ui.Text(c, i18n.T("tools.input")).FontSize(11).Muted()
	ui.TextArea(c, &f.json.input, "", i18n.T("tools.json.placeholder")).
		FillWidth().Grow(1).Mono()

	ui.Text(c, i18n.T("tools.output")).FontSize(11).Muted()
	ui.TextArea(c, &f.json.output, "", "").FillWidth().Grow(1).Mono().ReadOnly(true)
}

// runJSON 按动作执行：format / minify / validate。
func (f *Feature) runJSON(action string) {
	if f.json.input == "" {
		f.json.output, f.json.err = "", ""
		f.invalidate()
		return
	}
	var (
		out string
		err error
	)
	switch action {
	case "format":
		out, err = formatJSON(f.json.input)
	case "minify":
		out, err = minifyJSON(f.json.input)
	default:
		err = validateJSON(f.json.input)
		if err == nil {
			f.json.output = f.json.input
			f.json.err = ""
			f.toaster.Show(f.deps.I18n.T("tools.json.valid"), "", ui.ToastSuccess)
			f.invalidate()
			return
		}
	}
	if err != nil {
		f.json.output = ""
		f.json.err = err.Error()
		f.invalidate()
		return
	}
	f.json.output = out
	f.json.err = ""
	f.invalidate()
}

// yamlView 是 YAML ↔ JSON 互转。
func (f *Feature) yamlView(c ui.C) {
	i18n := f.deps.I18n
	f.errorBar(c, &f.yaml.err)

	ui.Row(c).FillWidth().Gap(8).Items(ui.Center).Children(func() {
		if ui.Button(c, i18n.T("tools.yaml.toYAML")).Clicked() {
			f.runYAML(true)
		}
		if ui.Button(c, i18n.T("tools.yaml.toJSON")).Outline().Clicked() {
			f.runYAML(false)
		}
		ui.Spacer(c)
		if ui.Button(c, i18n.T("tools.copyResult")).Outline().Small().Clicked() {
			f.copyText(f.yaml.output, &f.yaml.err)
		}
		if ui.Button(c, i18n.T("tools.clear")).Ghost().Small().Clicked() {
			f.yaml.input, f.yaml.output, f.yaml.err = "", "", ""
		}
	})

	ui.Text(c, i18n.T("tools.yaml.placeholder")).FontSize(11).Muted()
	ui.TextArea(c, &f.yaml.input, "", "").FillWidth().Grow(1).Mono()

	ui.Text(c, i18n.T("tools.output")).FontSize(11).Muted()
	ui.TextArea(c, &f.yaml.output, "", "").FillWidth().Grow(1).Mono().ReadOnly(true)
}

// runYAML 按方向转换；toYAML 为真表示 JSON → YAML。
func (f *Feature) runYAML(toYAML bool) {
	if f.yaml.input == "" {
		f.yaml.output, f.yaml.err = "", ""
		f.invalidate()
		return
	}
	var (
		out string
		err error
	)
	if toYAML {
		out, err = jsonToYAML(f.yaml.input)
	} else {
		out, err = yamlToJSON(f.yaml.input)
	}
	if err != nil {
		f.yaml.output = ""
		f.yaml.err = err.Error()
		f.invalidate()
		return
	}
	f.yaml.output = out
	f.yaml.err = ""
	f.invalidate()
}

// formatJSON 只做缩进，保留键顺序与数字原样。
func formatJSON(src string) (string, error) {
	var buf bytes.Buffer
	if err := json.Indent(&buf, []byte(src), "", "  "); err != nil {
		return "", jsonError(src, err)
	}
	return buf.String(), nil
}

// minifyJSON 去掉多余空白。
func minifyJSON(src string) (string, error) {
	var buf bytes.Buffer
	if err := json.Compact(&buf, []byte(src)); err != nil {
		return "", jsonError(src, err)
	}
	return buf.String(), nil
}

// validateJSON 校验并给出行列位置。
func validateJSON(src string) error {
	var v any
	if err := json.Unmarshal([]byte(src), &v); err != nil {
		return jsonError(src, err)
	}
	return nil
}

// jsonError 把偏移量补成「第 N 行第 M 列」。
func jsonError(src string, err error) error {
	var syn *json.SyntaxError
	if errors.As(err, &syn) {
		line, col := lineCol(src, int(syn.Offset))
		return fmt.Errorf("%s（第 %d 行第 %d 列）", syn.Error(), line, col)
	}
	return err
}

// lineCol 把 1 起始的字节偏移换成行列。
func lineCol(src string, offset int) (int, int) {
	if offset < 1 {
		offset = 1
	}
	line, col := 1, 1
	for i := 0; i < offset-1 && i < len(src); i++ {
		if src[i] == '\n' {
			line++
			col = 1
			continue
		}
		col++
	}
	return line, col
}

// jsonToYAML 把 JSON 转成 YAML。
func jsonToYAML(src string) (string, error) {
	var v any
	if err := json.Unmarshal([]byte(src), &v); err != nil {
		return "", jsonError(src, err)
	}
	out, err := yaml.Marshal(v)
	if err != nil {
		return "", fmt.Errorf("生成 YAML 失败: %w", err)
	}
	return string(out), nil
}

// yamlToJSON 把 YAML 转成 JSON；YAML 的键必须是字符串。
func yamlToJSON(src string) (string, error) {
	var v any
	if err := yaml.Unmarshal([]byte(src), &v); err != nil {
		return "", fmt.Errorf("YAML 解析失败: %w", err)
	}
	out, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return "", fmt.Errorf("生成 JSON 失败（YAML 键必须是字符串）: %w", err)
	}
	return string(out), nil
}
