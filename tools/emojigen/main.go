// Command emojigen 下载微信内置表情 PNG 并生成清单。
//
// 用法：
//
//	go run tools/emojigen/main.go -out assets/emoji
//
// 资源来自 https://github.com/xxk8/wechat-emojis （非官方整理，图片版权归腾讯公司所有）。
// 已存在且校验通过的文件会跳过；任何一张下载或校验失败都整体失败，不写半成品清单。
package main

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"image"
	_ "image/png"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sync"
	"time"
)

const (
	baseURL      = "https://raw.githubusercontent.com/xxk8/wechat-emojis/main/assets/"
	manifestVer  = 1
	emojiSize    = 100 // 官方素材统一 100×100
	downloadJobs = 8
)

// emojiSpec 是一个表情的分类与名称（名称即微信里的标记名）。
type emojiSpec struct {
	Category string
	Name     string
}

// emojiEntry 是清单里的一项。
type emojiEntry struct {
	Name     string `json:"name"`
	Category string `json:"category"`
	File     string `json:"file"`
}

// manifest 是 assets/emoji/manifest.json 的结构。
type manifest struct {
	Version int          `json:"version"`
	Emojis  []emojiEntry `json:"emojis"`
}

// specs 是 109 个微信内置表情（顺序即清单顺序，也是 e001..e109 的编号顺序）。
var specs = []emojiSpec{
	// face（75）
	{"face", "微笑"}, {"face", "撇嘴"}, {"face", "色"}, {"face", "发呆"}, {"face", "得意"},
	{"face", "流泪"}, {"face", "害羞"}, {"face", "闭嘴"}, {"face", "睡"}, {"face", "大哭"},
	{"face", "尴尬"}, {"face", "发怒"}, {"face", "调皮"}, {"face", "呲牙"}, {"face", "惊讶"},
	{"face", "难过"}, {"face", "囧"}, {"face", "抓狂"}, {"face", "吐"}, {"face", "偷笑"},
	{"face", "愉快"}, {"face", "白眼"}, {"face", "傲慢"}, {"face", "困"}, {"face", "惊恐"},
	{"face", "憨笑"}, {"face", "悠闲"}, {"face", "咒骂"}, {"face", "疑问"}, {"face", "嘘"},
	{"face", "晕"}, {"face", "衰"}, {"face", "骷髅"}, {"face", "敲打"}, {"face", "再见"},
	{"face", "擦汗"}, {"face", "抠鼻"}, {"face", "鼓掌"}, {"face", "坏笑"}, {"face", "右哼哼"},
	{"face", "鄙视"}, {"face", "委屈"}, {"face", "快哭了"}, {"face", "阴险"}, {"face", "亲亲"},
	{"face", "可怜"}, {"face", "笑脸"}, {"face", "生病"}, {"face", "脸红"}, {"face", "破涕为笑"},
	{"face", "恐惧"}, {"face", "失望"}, {"face", "无语"}, {"face", "嘿哈"}, {"face", "捂脸"},
	{"face", "机智"}, {"face", "皱眉"}, {"face", "耶"}, {"face", "吃瓜"}, {"face", "加油"},
	{"face", "汗"}, {"face", "天啊"}, {"face", "Emm"}, {"face", "社会社会"}, {"face", "旺柴"},
	{"face", "好的"}, {"face", "打脸"}, {"face", "哇"}, {"face", "翻白眼"}, {"face", "666"},
	{"face", "让我看看"}, {"face", "叹气"}, {"face", "苦涩"}, {"face", "裂开"}, {"face", "奸笑"},
	// gesture（10）
	{"gesture", "握手"}, {"gesture", "胜利"}, {"gesture", "抱拳"}, {"gesture", "勾引"}, {"gesture", "拳头"},
	{"gesture", "OK"}, {"gesture", "合十"}, {"gesture", "强"}, {"gesture", "拥抱"}, {"gesture", "弱"},
	// animal（4）
	{"animal", "猪头"}, {"animal", "跳跳"}, {"animal", "发抖"}, {"animal", "转圈"},
	// blessing（7）
	{"blessing", "庆祝"}, {"blessing", "礼物"}, {"blessing", "红包"}, {"blessing", "發"}, {"blessing", "福"},
	{"blessing", "烟花"}, {"blessing", "爆竹"},
	// other（13）
	{"other", "嘴唇"}, {"other", "爱心"}, {"other", "心碎"}, {"other", "啤酒"}, {"other", "咖啡"},
	{"other", "蛋糕"}, {"other", "凋谢"}, {"other", "菜刀"}, {"other", "炸弹"}, {"other", "便便"},
	{"other", "太阳"}, {"other", "月亮"}, {"other", "玫瑰"},
}

func main() {
	out := flag.String("out", filepath.Join("assets", "emoji"), "输出目录")
	force := flag.Bool("force", false, "已存在的文件也重新下载")
	flag.Parse()

	if err := generate(*out, *force); err != nil {
		fmt.Fprintln(os.Stderr, "emojigen:", err)
		os.Exit(1)
	}
}

// generate 下载全部表情并写出清单与来源说明。
func generate(outDir string, force bool) error {
	client := &http.Client{Timeout: 30 * time.Second}

	// 先整体校验名称表，避免清单里出现重复标记。
	seen := make(map[string]bool, len(specs))
	for _, spec := range specs {
		if seen[spec.Name] {
			return fmt.Errorf("表情名称重复: %s", spec.Name)
		}
		seen[spec.Name] = true
	}

	entries := make([]emojiEntry, len(specs))
	for i, spec := range specs {
		entries[i] = emojiEntry{
			Name:     spec.Name,
			Category: spec.Category,
			File:     fmt.Sprintf("%s/e%03d.png", spec.Category, i+1),
		}
	}

	if err := os.MkdirAll(outDir, 0o755); err != nil {
		return fmt.Errorf("创建 %s 失败: %w", outDir, err)
	}

	jobs := make(chan int)
	var wg sync.WaitGroup
	var mu sync.Mutex
	var firstErr error
	for worker := 0; worker < downloadJobs; worker++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range jobs {
				spec, entry := specs[i], entries[i]
				if err := fetchOne(client, spec, filepath.Join(outDir, filepath.FromSlash(entry.File)), force); err != nil {
					mu.Lock()
					if firstErr == nil {
						firstErr = err
					}
					mu.Unlock()
				}
			}
		}()
	}
	for i := range specs {
		jobs <- i
	}
	close(jobs)
	wg.Wait()
	if firstErr != nil {
		return firstErr
	}

	doc := manifest{Version: manifestVer, Emojis: entries}
	raw, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return fmt.Errorf("序列化清单失败: %w", err)
	}
	if err := os.WriteFile(filepath.Join(outDir, "manifest.json"), append(raw, '\n'), 0o644); err != nil {
		return fmt.Errorf("写入清单失败: %w", err)
	}
	if err := os.WriteFile(filepath.Join(outDir, "README.txt"), []byte(readme), 0o644); err != nil {
		return fmt.Errorf("写入 README 失败: %w", err)
	}
	fmt.Printf("共 %d 个表情，清单已写入 %s\n", len(entries), filepath.Join(outDir, "manifest.json"))
	return nil
}

// fetchOne 下载单个表情；已存在且校验通过时跳过。
func fetchOne(client *http.Client, spec emojiSpec, target string, force bool) error {
	if !force {
		if data, err := os.ReadFile(target); err == nil && validPNG(data) == nil {
			return nil
		}
	}
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		return fmt.Errorf("创建目录失败: %w", err)
	}
	rawURL := baseURL + spec.Category + "/" + url.PathEscape(spec.Name) + ".png"
	resp, err := client.Get(rawURL)
	if err != nil {
		return fmt.Errorf("下载 %s 失败: %w", spec.Name, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("下载 %s 失败: HTTP %d", spec.Name, resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return fmt.Errorf("读取 %s 失败: %w", spec.Name, err)
	}
	if err := validPNG(data); err != nil {
		return fmt.Errorf("%s 校验失败: %w", spec.Name, err)
	}
	if err := os.WriteFile(target, data, 0o644); err != nil {
		return fmt.Errorf("写入 %s 失败: %w", target, err)
	}
	return nil
}

// validPNG 校验是 PNG 且尺寸为 100×100。
func validPNG(data []byte) error {
	img, format, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return err
	}
	if format != "png" {
		return fmt.Errorf("格式是 %s，不是 png", format)
	}
	if img.Bounds().Dx() != emojiSize || img.Bounds().Dy() != emojiSize {
		return fmt.Errorf("尺寸是 %dx%d，不是 %dx%d", img.Bounds().Dx(), img.Bounds().Dy(), emojiSize, emojiSize)
	}
	return nil
}

const readme = `微信内置表情（109 个 PNG，100×100，透明背景）

来源：https://github.com/xxk8/wechat-emojis
该仓库为非官方整理，图片版权归腾讯公司所有；本目录仅随 DevBox 客户端内嵌分发，用于局域网聊天里的表情渲染。

文件由 tools/emojigen/main.go 生成：
- eNNN.png 是按清单顺序编号的 ASCII 文件名（规避 embed / FileServer / 中文路径编码问题）
- manifest.json 记录每个表情的名称、分类与文件名；消息里的标记形如 [微笑]
`
