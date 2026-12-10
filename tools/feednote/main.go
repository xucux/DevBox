// Command feednote 给 viva feed 生成的 latest.json 补充本次发布说明，并重新签名。
//
// viva feed 只写 notes_url，不带正文；发布说明统一维护在仓库根目录的
// ver-history.json，这里按版本号取出来写进 latest.description / description_en。
// 改动字节后原签名失效，所以本工具同时负责用同一把 Ed25519 私钥重签名。
//
// 发版流程里的用法：
//
//	go run ./tools/feednote -feed dist/latest.json -history ver-history.json
//
// 私钥默认读环境变量 VIVA_UPDATE_KEY，也可用 -key 指定文件。
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"strings"
	"time"

	vivaupdate "github.com/vivaui/viva/update"
)

// feed 与 viva feed 的输出结构一致，多出两个发布说明字段。
type feed struct {
	Schema  int        `json:"schema"`
	App     string     `json:"app"`
	Channel string     `json:"channel,omitempty"`
	Expires *time.Time `json:"expires,omitempty"`
	Latest  release    `json:"latest"`
}

type release struct {
	Version       string             `json:"version"`
	Date          time.Time          `json:"date"`
	NotesURL      string             `json:"notes_url,omitempty"`
	Description   string             `json:"description,omitempty"`
	DescriptionEN string             `json:"description_en,omitempty"`
	MinOS         map[string]string  `json:"min_os,omitempty"`
	Assets        []vivaupdate.Asset `json:"assets"`
}

// historyFile 是 ver-history.json 的顶层结构。
type historyFile struct {
	Versions []historyEntry `json:"versions"`
}

type historyEntry struct {
	Version string `json:"version"`
	Notes   string `json:"notes"`
	NotesEN string `json:"notes_en"`
}

func main() {
	feedPath := flag.String("feed", "dist/latest.json", "viva feed 生成的 latest.json")
	historyPath := flag.String("history", "ver-history.json", "版本迭代记录")
	version := flag.String("version", "", "要补说明的版本（默认取 feed 里的版本）")
	keyPath := flag.String("key", "", "Ed25519 私钥文件（默认 $VIVA_UPDATE_KEY）")
	flag.Parse()

	if err := run(*feedPath, *historyPath, *version, *keyPath); err != nil {
		fmt.Fprintln(os.Stderr, "feednote:", err)
		os.Exit(1)
	}
}

func run(feedPath, historyPath, version, keyPath string) error {
	rawFeed, err := os.ReadFile(feedPath)
	if err != nil {
		return fmt.Errorf("读取 %s 失败: %w", feedPath, err)
	}
	var doc feed
	if err := json.Unmarshal(rawFeed, &doc); err != nil {
		return fmt.Errorf("解析 %s 失败: %w", feedPath, err)
	}

	target := strings.TrimSpace(version)
	if target == "" {
		target = strings.TrimSpace(doc.Latest.Version)
	}
	if target == "" {
		return fmt.Errorf("%s 没有 latest.version", feedPath)
	}
	if doc.Latest.Version != target {
		return fmt.Errorf("feed 版本是 %s，但要求补 %s 的说明", doc.Latest.Version, target)
	}

	rawHistory, err := os.ReadFile(historyPath)
	if err != nil {
		return fmt.Errorf("读取 %s 失败: %w", historyPath, err)
	}
	var history historyFile
	if err := json.Unmarshal(rawHistory, &history); err != nil {
		return fmt.Errorf("解析 %s 失败: %w", historyPath, err)
	}

	var entry *historyEntry
	for index := range history.Versions {
		if strings.TrimSpace(history.Versions[index].Version) == target {
			entry = &history.Versions[index]
			break
		}
	}
	if entry == nil {
		return fmt.Errorf("%s 没有版本 %s 的记录；发版前先补一条", historyPath, target)
	}
	notes := strings.TrimSpace(entry.Notes)
	if notes == "" {
		return fmt.Errorf("ver-history.json 里 %s 的 notes 为空", target)
	}

	doc.Latest.Description = notes
	doc.Latest.DescriptionEN = strings.TrimSpace(entry.NotesEN)

	data, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return fmt.Errorf("序列化 %s 失败: %w", feedPath, err)
	}

	keyText, err := readKey(keyPath)
	if err != nil {
		return err
	}
	key, err := vivaupdate.ParsePrivateKey(keyText)
	if err != nil {
		return fmt.Errorf("更新私钥无效: %w", err)
	}
	signature, err := vivaupdate.Sign(data, key)
	if err != nil {
		return fmt.Errorf("签名失败: %w", err)
	}

	if err := writeFile(feedPath, data); err != nil {
		return err
	}
	if err := writeFile(feedPath+".sig", []byte(signature)); err != nil {
		return err
	}
	fmt.Printf("feednote: 已写入 %s 的发布说明（%d 字节 Markdown），并重新签名\n", target, len(notes))
	return nil
}

// readKey 读取私钥文本：-key 优先，否则用 VIVA_UPDATE_KEY。
func readKey(path string) (string, error) {
	if strings.TrimSpace(path) == "" {
		text := os.Getenv("VIVA_UPDATE_KEY")
		if strings.TrimSpace(text) == "" {
			return "", fmt.Errorf("缺少签名私钥：传 -key FILE 或设置 VIVA_UPDATE_KEY")
		}
		return text, nil
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("读取私钥 %s 失败: %w", path, err)
	}
	return string(raw), nil
}

func writeFile(path string, data []byte) error {
	if err := os.WriteFile(path, data, 0o644); err != nil {
		return fmt.Errorf("写入 %s 失败: %w", path, err)
	}
	return nil
}
