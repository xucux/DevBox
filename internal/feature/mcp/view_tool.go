package mcp

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/ui"

	"github.com/xucux/devbox/internal/mcpkit"
	"github.com/xucux/devbox/internal/platform/clip"
)

// 工具详情：参数表单（与原始 JSON 双向同步）、调用结果、资源与提示词面板。

// promptArg 是提示词参数表单里的一行。
type promptArg struct {
	Name        string
	Description string
	Required    bool
	Text        string
}

// ---------- 参数表单 ----------

// resetForm 用当前工具的 schema 重建参数表单，并把生成的参数（含 schema default）写回原始 JSON。
//
// 两个视图必须一开始就一致：否则用户在表单里改了值再切到原始 JSON，
// 会看到一个和表单对不上的旧文本。
func (f *Feature) resetForm() {
	tool := f.toolByName(f.selected)
	f.form = buildForm(tool.InputSchema, json.RawMessage(f.argsText))
	f.argsView = argsViewForm
	f.argsErr = ""
	if raw, err := f.form.arguments(); err == nil {
		f.argsText = string(raw)
	}
}

// syncArgs 把当前表单值写成参数 JSON；有非法字段时保留上一份合法 JSON 并给出原因。
func (f *Feature) syncArgs() {
	raw, err := f.form.arguments()
	if err != nil {
		f.argsErr = err.Error()
		f.invalidate()
		return
	}
	f.argsErr = ""
	f.argsText = string(raw)
	f.invalidate()
}

// enterFormView 从原始 JSON 切回表单：重新用原文解析，解析失败就停在原始视图并标红。
func (f *Feature) enterFormView() {
	text := strings.TrimSpace(f.argsText)
	if text != "" && !json.Valid([]byte(text)) {
		f.argsErr = f.deps.I18n.T("mcp.detail.badJson")
		f.argsView = argsViewRaw
		f.invalidate()
		return
	}
	f.form = buildForm(f.toolByName(f.selected).InputSchema, json.RawMessage(text))
	f.argsErr = ""
	f.invalidate()
}

// argsEditor 是参数编辑区：视图切换 + 表单/原始 JSON + 运行条。
func (f *Feature) argsEditor(c ui.C) {
	i18n := f.deps.I18n
	ui.Row(c).FillWidth().Gap(8).Items(ui.Center).Children(func() {
		ui.Text(c, i18n.T("mcp.detail.args")).FontSize(11).Muted()
		view := f.argsView
		ui.Choice(c, &f.argsView, []argsView{argsViewForm, argsViewRaw}, func(v argsView) string {
			if v == argsViewRaw {
				return i18n.T("mcp.detail.rawJson")
			}
			return i18n.T("mcp.detail.form")
		}).Small()
		if f.argsView != view && f.argsView == argsViewForm {
			// 用户从原始 JSON 切回表单：先尝试解析，失败会被弹回原始视图。
			c.After(f.enterFormView)
		}
		ui.Spacer(c)
		if f.argsView == argsViewRaw {
			if ui.Button(c, i18n.T("mcp.detail.pretty")).Ghost().Small().Clicked() {
				f.prettyArguments()
			}
		}
		if ui.Button(c, i18n.T("mcp.detail.reset")).Ghost().Small().Clicked() {
			f.resetForm()
			f.invalidate()
		}
	})

	if f.argsView == argsViewForm {
		f.formFields(c)
	} else {
		ui.TextArea(c, &f.argsText, "", "{}").FillWidth().Height(120).Mono()
	}
	if f.argsErr != "" {
		ui.Text(c, f.argsErr).FontSize(10).Color(c.Theme().Danger)
	}
	ui.Row(c).FillWidth().Gap(8).Items(ui.Center).Children(func() {
		call := ui.Button(c, i18n.T("mcp.detail.call")).Loading(f.calling).Disabled(f.calling)
		if call.Clicked() {
			f.callTool()
		}
		if f.calling {
			if ui.Button(c, i18n.T("mcp.detail.cancel")).Outline().Small().Clicked() {
				f.cancelCall()
			}
		}
		if f.result != nil {
			if ui.Button(c, i18n.T("mcp.detail.copyResult")).Ghost().Small().Clicked() {
				f.copyText(f.result.Text())
			}
			ui.Text(c, resultSummary(f.result)).FontSize(10).Muted()
			if f.result.IsError {
				ui.Badge(c, i18n.T("mcp.detail.isError")).Destructive()
			}
		}
	})
}

// formFields 画参数表单：字段标题 + 控件 + 说明，嵌套对象带分组标题。
func (f *Feature) formFields(c ui.C) {
	i18n := f.deps.I18n
	if f.form.empty {
		ui.Text(c, i18n.T("mcp.detail.noArgs")).FontSize(11).Muted().Pad(4)
		return
	}
	lastGroup := ""
	ui.Scroll(c).MaxHeight(220).FillWidth().Children(func() {
		ui.Column(c).FillWidth().Gap(6).Children(func() {
			for index := range f.form.Fields {
				field := &f.form.Fields[index]
				if field.Group != lastGroup {
					lastGroup = field.Group
					if field.Group != "" {
						ui.Text(c, field.Group).FontSize(9).Muted().Mono()
					}
				}
				f.formFieldRow(c.KeyInt(7400+index), field)
			}
			if f.form.Note != "" {
				ui.Text(c, f.form.Note).FontSize(9).Muted()
			}
		})
	})
}

// formFieldRow 画一个字段。
func (f *Feature) formFieldRow(c ui.C, field *formField) {
	i18n := f.deps.I18n
	title := field.Title
	if field.Required {
		title += " *"
	}
	ui.Column(c).FillWidth().Gap(2).Children(func() {
		ui.Row(c).FillWidth().Gap(6).Items(ui.Center).Children(func() {
			ui.Text(c, title).FontSize(11).Bold()
			ui.Text(c, fieldTypeLabel(field)).FontSize(9).Muted().Mono()
			if field.Format != "" {
				ui.Text(c, field.Format).FontSize(9).Muted().Mono()
			}
			if field.Invalid != "" {
				ui.Text(c, field.Invalid).FontSize(9).Color(c.Theme().Danger).Ellipsis()
			}
		})
		if field.Kind == fieldUnsupported {
			ui.Text(c, mcpkit.FirstNonEmpty(field.Text, i18n.T("mcp.detail.useRawJson"))).FontSize(10).Muted().Mono()
			return
		}
		f.formFieldControl(c, field)
		if field.Description != "" {
			ui.Text(c, field.Description).FontSize(9).Muted().MaxLines(2)
		}
	})
}

// formFieldControl 画字段控件。值变化后立即把表单同步成参数 JSON。
func (f *Feature) formFieldControl(c ui.C, field *formField) {
	switch field.Kind {
	case fieldBoolean:
		before := field.On
		// 铁律 14：绑定的值不是在点击当帧写回，必须读 Clicked 后再比较。
		if ui.Checkbox(c, &field.On, field.Title).Clicked() && field.On != before {
			f.syncArgs()
		}
	case fieldEnum:
		if len(field.Options) == 0 {
			ui.Text(c, field.Choice).FontSize(11).Muted()
			return
		}
		if ui.Select(c, &field.Choice, field.Options, nil).FillWidth().Changed() {
			f.syncArgs()
		}
	case fieldArray, fieldNumber, fieldInteger, fieldString:
		placeholder := ""
		switch field.Kind {
		case fieldArray:
			placeholder = "a, b, c"
		case fieldNumber, fieldInteger:
			placeholder = "0"
		}
		before := field.Text
		control := ui.TextField(c, &field.Text, field.Title, placeholder).FillWidth()
		if field.Kind == fieldNumber || field.Kind == fieldInteger || field.Kind == fieldArray {
			control.Mono()
		}
		if field.Text != before {
			f.syncArgs()
		}
	}
}

// fieldTypeLabel 是字段类型徽标的文案。
func fieldTypeLabel(field *formField) string {
	switch field.Kind {
	case fieldBoolean:
		return "boolean"
	case fieldEnum:
		return "enum"
	case fieldInteger:
		return "integer"
	case fieldNumber:
		return "number"
	case fieldArray:
		if field.ItemKind == fieldInteger {
			return "integer[]"
		}
		if field.ItemKind == fieldNumber {
			return "number[]"
		}
		return "string[]"
	case fieldUnsupported:
		return "raw"
	default:
		return "string"
	}
}

// ---------- 结果 ----------

// resultView 画调用结果：content 逐块 + structuredContent 树。
func (f *Feature) resultView(c ui.C) {
	i18n := f.deps.I18n
	switch {
	case f.calling:
		ui.Row(c).Gap(8).Items(ui.Center).Children(func() {
			ui.Spinner(c)
			ui.Text(c, i18n.T("mcp.detail.waiting")).FontSize(11).Muted()
		})
		return
	case f.resultErr != "":
		ui.Text(c, f.resultErr).FontSize(11).Color(c.Theme().Danger)
		return
	case f.result == nil:
		ui.Text(c, i18n.T("mcp.detail.noResult")).FontSize(11).Muted()
		return
	}
	result := f.result
	ui.Scroll(c).Grow(1).FillWidth().Children(func() {
		ui.Column(c).FillWidth().Gap(8).Children(func() {
			for index, block := range result.Content {
				key := c.KeyInt(7500 + index)
				switch block.Type {
				case "text":
					ui.Wrap(key, block.Text).FontSize(12).LineHeight(18).OverflowWrap(ui.OverflowWrapAnywhere)
				case "image":
					f.imageBlock(key, block, f.resultBMP[index])
				case "resource":
					f.resourceBlock(key, block)
				default:
					ui.Text(key, mcpkit.ClipPayload(string(block.Raw))).FontSize(10).Mono().Muted()
				}
			}
			if f.structTree != nil {
				f.structuredView(c)
			} else if len(result.Structured) > 0 {
				ui.Text(c, i18n.T("mcp.detail.structured")).FontSize(11).Muted()
				ui.TextArea(c, &f.structuredText, "", "{}").FillWidth().Height(120).Mono().ReadOnly(true)
			}
		})
	})
}

// imageBlock 是 image 块：缩略图 + 复制 base64 / 存为文件。
func (f *Feature) imageBlock(c ui.C, block mcpkit.ContentBlock, bitmap *gfx.Bitmap) {
	i18n := f.deps.I18n
	ui.Column(c).Gap(4).Children(func() {
		if bitmap != nil {
			ui.Image(c, *bitmap)
		} else {
			ui.Text(c, i18n.Tf("mcp.detail.imageBlock", "mime", block.MIMEType)).FontSize(11).Muted()
		}
		ui.Row(c).Gap(6).Items(ui.Center).Children(func() {
			ui.Text(c, mcpkit.FirstNonEmpty(block.MIMEType, "image/*")).FontSize(9).Muted().Mono()
			ui.Spacer(c)
			if ui.Button(c, i18n.T("mcp.detail.copyBase64")).Ghost().XSmall().Clicked() {
				f.copyText(block.Data)
			}
			if ui.Button(c, i18n.T("mcp.detail.saveImage")).Ghost().XSmall().Clicked() {
				f.saveImageBlock(block)
			}
		})
	})
}

// resourceBlock 是 content 里 type=resource 的块。
func (f *Feature) resourceBlock(c ui.C, block mcpkit.ContentBlock) {
	i18n := f.deps.I18n
	label := block.URI
	if block.Resource != nil {
		if block.Resource.URI != "" {
			label = block.Resource.URI
		}
		if block.Resource.Text != "" {
			ui.Wrap(c, block.Resource.Text).FontSize(12).LineHeight(18)
			return
		}
		if block.Resource.Blob != "" {
			if bitmap := decodeImageBlock(block.Resource.Blob, block.Resource.MIMEType, 180); bitmap != nil {
				ui.Image(c, *bitmap)
				return
			}
		}
	}
	ui.Text(c, i18n.T("mcp.detail.resource")+": "+label).FontSize(11).Muted().Mono()
}

// structuredView 是 structuredContent 的只读树：可折叠，行数有上限。
func (f *Feature) structuredView(c ui.C) {
	theme := c.Theme()
	ui.Row(c).FillWidth().Gap(8).Items(ui.Center).Children(func() {
		ui.Text(c, f.deps.I18n.T("mcp.detail.structured")).FontSize(11).Muted()
		ui.Spacer(c)
		if ui.Button(c, f.deps.I18n.T("mcp.detail.copyStructured")).Ghost().XSmall().Clicked() {
			f.copyText(f.structuredText)
		}
	})
	ui.Column(c).FillWidth().Gap(1).Children(func() {
		for index, item := range f.structRows {
			cc := c.KeyInt(7600 + index)
			f.structuredRow(cc, item, theme)
		}
	})
}

// structuredRow 画树的一行：缩进 + 折叠箭头 + 键 + 值。
func (f *Feature) structuredRow(c ui.C, item treeRow, theme *gfx.Theme) {
	node := item.Node
	row := ui.Row(c).FillWidth().PadY(1).Gap(4).Items(ui.Center)
	row.Children(func() {
		ui.Row(c).Width(float32(item.Depth) * 12)
		if node.Kind != treeScalar {
			open := !f.structCollapsed[item.Path]
			glyph, label := "▸", f.deps.I18n.T("mcp.detail.expand")
			if open {
				glyph, label = "▾", f.deps.I18n.T("mcp.detail.collapse")
			}
			toggle := ui.Row(c).Size(14, 14).Radius(3).Items(ui.Center).
				Hit(ui.ID(c), label).Hover(ui.Look{}.Background(theme.Hover))
			if toggle.Clicked() {
				f.toggleStructure(item.Path)
			}
			toggle.Children(func() {
				ui.Text(c, glyph).FontSize(9).Muted()
			})
		} else {
			ui.Row(c).Width(14)
		}
		if !item.ArrayElem && node.Key != "" {
			ui.Text(c, node.Key+":").FontSize(11).Color(theme.Primary).Mono()
		} else if item.ArrayElem {
			ui.Text(c, "["+lastPathSegment(item.Path)+"]").FontSize(10).Muted().Mono()
		}
		if node.Kind != treeScalar {
			ui.Text(c, treeSummary(node)).FontSize(11).Muted().Mono()
		} else if node.IsString {
			ui.Wrap(c, strconv.Quote(node.Text)).FontSize(11).Mono().MaxLines(4)
		} else {
			ui.Text(c, node.Text).FontSize(11).Mono()
		}
	})
}

// lastPathSegment 取下标路径的最后一段。
func lastPathSegment(path string) string {
	if index := strings.LastIndexByte(path, '.'); index >= 0 {
		return path[index+1:]
	}
	return path
}

// saveImageBlock 把图片块解码后写到数据目录，并把路径复制到剪贴板。
func (f *Feature) saveImageBlock(block mcpkit.ContentBlock) {
	i18n := f.deps.I18n
	raw, err := base64.StdEncoding.DecodeString(block.Data)
	if err != nil {
		f.errText = i18n.T("mcp.detail.badImage")
		f.invalidate()
		return
	}
	path, err := f.writeExport("mcp-image-", imageExt(block.MIMEType), raw)
	if err != nil {
		f.errText = err.Error()
		f.invalidate()
		return
	}
	_ = clip.SetClipboardText(path)
	f.toaster.Show(i18n.Tf("mcp.detail.savedImage", "path", path), "", ui.ToastSuccess)
	f.invalidate()
}

// writeExport 把字节写进数据目录，返回完整路径。
func (f *Feature) writeExport(prefix, ext string, data []byte) (string, error) {
	dir := strings.TrimSpace(f.deps.Paths.Root)
	if dir == "" {
		dir = os.TempDir()
	}
	name := prefix + time.Now().Format("20060102-150405") + "." + ext
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, data, 0o600); err != nil {
		return "", fmt.Errorf("写入 %s 失败: %w", path, err)
	}
	return path, nil
}

// imageExt 按 MIME 挑一个扩展名。
func imageExt(mime string) string {
	switch strings.ToLower(strings.TrimSpace(mime)) {
	case "image/jpeg", "image/jpg":
		return "jpg"
	case "image/gif":
		return "gif"
	case "image/webp":
		return "webp"
	default:
		return "png"
	}
}

// ---------- 资源 ----------

// resourcePane 是资源详情：URI、MIME、正文或图片。
func (f *Feature) resourcePane(c ui.C) {
	i18n := f.deps.I18n
	if f.selectedR == "" {
		ui.Text(c, i18n.T("mcp.res.pick")).FontSize(11).Muted().Pad(12)
		return
	}
	ui.Column(c).Grow(1).FillWidth().Gap(8).Children(func() {
		ui.Row(c).FillWidth().Gap(8).Items(ui.Center).Children(func() {
			ui.Text(c, f.selectedR).FontSize(12).Bold().Mono().Ellipsis().Grow(1)
			if ui.Button(c, i18n.T("mcp.res.reload")).Ghost().Small().Clicked() {
				f.readResource(f.selectedR)
			}
		})
		switch {
		case f.resLoading:
			ui.Row(c).Gap(8).Items(ui.Center).Children(func() {
				ui.Spinner(c)
				ui.Text(c, i18n.T("mcp.res.loading")).FontSize(11).Muted()
			})
		case f.resErr != "":
			ui.Text(c, f.resErr).FontSize(11).Color(c.Theme().Danger)
		case f.resResult == nil:
			ui.Text(c, i18n.T("mcp.res.noResult")).FontSize(11).Muted()
		default:
			f.resourceContent(c)
		}
	})
}

func (f *Feature) resourceContent(c ui.C) {
	res := f.resResult
	if f.resBMP != nil {
		ui.Image(c, *f.resBMP)
	}
	if res.MIMEType != "" {
		ui.Text(c, res.MIMEType).FontSize(9).Muted().Mono()
	}
	if res.Text != "" {
		ui.Scroll(c).Grow(1).FillWidth().Children(func() {
			ui.Wrap(c, res.Text).FontSize(12).LineHeight(18).OverflowWrap(ui.OverflowWrapAnywhere)
		})
	} else if res.Blob != "" {
		ui.Text(c, f.deps.I18n.Tf("mcp.res.blob", "n", strconv.Itoa(len(res.Blob)))).FontSize(11).Muted()
	}
}

// ---------- 提示词 ----------

// promptPane 是提示词详情：参数表单 + 展开后的消息。
func (f *Feature) promptPane(c ui.C) {
	i18n := f.deps.I18n
	if f.selectedP == "" {
		ui.Text(c, i18n.T("mcp.prompt.pick")).FontSize(11).Muted().Pad(12)
		return
	}
	prompt := f.promptByName(f.selectedP)
	ui.Column(c).Grow(1).FillWidth().Gap(8).Children(func() {
		ui.Text(c, prompt.Display()).FontSize(14).Bold()
		if desc := strings.TrimSpace(prompt.Description); desc != "" {
			ui.Paragraph(c, desc, 3).FontSize(11).Muted()
		}
		if len(f.promptArgs) > 0 {
			ui.Column(c).FillWidth().Gap(4).Children(func() {
				for index := range f.promptArgs {
					arg := &f.promptArgs[index]
					title := arg.Name
					if arg.Required {
						title += " *"
					}
					ui.Row(c.KeyInt(7700 + index)).FillWidth().Gap(8).Items(ui.Center).Children(func() {
						ui.Text(c, title).FontSize(11).Width(140)
						ui.TextField(c, &arg.Text, arg.Name, arg.Description).Grow(1)
					})
				}
			})
		}
		ui.Row(c).FillWidth().Gap(8).Items(ui.Center).Children(func() {
			get := ui.Button(c, i18n.T("mcp.prompt.get")).Loading(f.promptLoad).Disabled(f.promptLoad)
			if get.Clicked() {
				f.getPrompt()
			}
			if f.promptResult != nil && ui.Button(c, i18n.T("mcp.prompt.copy")).Ghost().Small().Clicked() {
				f.copyText(promptResultText(f.promptResult))
			}
		})
		if f.promptErr != "" {
			ui.Text(c, f.promptErr).FontSize(11).Color(c.Theme().Danger)
		}
		if f.promptResult != nil {
			ui.Scroll(c).Grow(1).FillWidth().Children(func() {
				ui.Column(c).FillWidth().Gap(6).Children(func() {
					if f.promptResult.Description != "" {
						ui.Text(c, f.promptResult.Description).FontSize(11).Muted()
					}
					for index, message := range f.promptResult.Messages {
						cc := c.KeyInt(7800 + index)
						ui.Column(cc).FillWidth().Gap(2).Children(func() {
							ui.Text(cc, message.Role).FontSize(9).Muted().Mono()
							ui.Wrap(cc, message.Text).FontSize(12).LineHeight(18).OverflowWrap(ui.OverflowWrapAnywhere)
						})
					}
				})
			})
		}
	})
}

// promptByName 查找提示词。
func (f *Feature) promptByName(name string) mcpkit.Prompt {
	for _, prompt := range f.prompts {
		if prompt.Name == name {
			return prompt
		}
	}
	return mcpkit.Prompt{Name: name}
}

// promptResultText 把提示词结果拼成可复制的文本。
func promptResultText(result *mcpkit.PromptResult) string {
	var builder strings.Builder
	if result.Description != "" {
		builder.WriteString(result.Description)
		builder.WriteString("\n\n")
	}
	for _, message := range result.Messages {
		builder.WriteString("[" + message.Role + "]\n")
		builder.WriteString(message.Text)
		builder.WriteString("\n\n")
	}
	return strings.TrimSpace(builder.String())
}

// ---------- 复制 mcp 配置片段 ----------

// copyMCPConfig 生成一份「贴到别的客户端」的 mcpServers 片段。
//
// 凭据头会带上占位符：真实 token 在系统密钥链里，不能写进剪贴板。
func (f *Feature) copyMCPConfig() {
	kind := "http"
	if f.session.Transport == mcpkit.TransportSSE {
		kind = "sse"
	}
	headers := map[string]string{}
	for _, header := range parseHeaderLines(f.headersText) {
		if mcpkit.IsSecretName(header.Name) {
			headers[header.Name] = "Bearer <token>"
			continue
		}
		headers[header.Name] = header.Value
	}
	entry := map[string]any{"url": strings.TrimSpace(f.url), "type": kind}
	if len(headers) > 0 {
		entry["headers"] = headers
	}
	raw, err := json.MarshalIndent(map[string]any{
		"mcpServers": map[string]any{mcpkit.FirstNonEmpty(f.session.ServerName, "mcp-server"): entry},
	}, "", "  ")
	if err != nil {
		f.errText = err.Error()
		f.invalidate()
		return
	}
	f.copyText(string(raw))
}
