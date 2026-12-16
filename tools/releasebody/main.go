// Command releasebody 从 ver-history.json 生成 GitHub Release 的正文。
//
// GitHub 自动生成的 “Full Changelog: v0.2.0...v0.2.1” 只是提交列表，对用户没有
// 信息量；发布说明统一维护在仓库根目录的 ver-history.json（中文 notes + 英文 notes_en），
// 这里按版本号取出来输出为 Markdown，供 release.yml 创建/更新 Release 时作为 body。
//
// 发版流程里的用法：
//
//	go run ./tools/releasebody -history ver-history.json -version 0.2.1 -out release-body.md
//
// 输出规则：中文 notes 在前；notes_en 非空且与 notes 不同时，用一行 --- 分隔接在后面。
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"strings"
)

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
	historyPath := flag.String("history", "ver-history.json", "版本迭代记录")
	version := flag.String("version", "", "版本号（如 0.2.1）")
	outPath := flag.String("out", "", "输出文件（留空写标准输出）")
	flag.Parse()

	if err := run(*historyPath, *version, *outPath); err != nil {
		fmt.Fprintln(os.Stderr, "releasebody:", err)
		os.Exit(1)
	}
}

func run(historyPath, version, outPath string) error {
	target := strings.TrimSpace(version)
	if target == "" {
		return fmt.Errorf("缺少 -version")
	}
	raw, err := os.ReadFile(historyPath)
	if err != nil {
		return fmt.Errorf("读取 %s 失败: %w", historyPath, err)
	}
	body, err := extract(raw, target)
	if err != nil {
		return err
	}
	if strings.TrimSpace(outPath) == "" {
		_, err = os.Stdout.WriteString(body)
		return err
	}
	if err := os.WriteFile(outPath, []byte(body), 0o644); err != nil {
		return fmt.Errorf("写入 %s 失败: %w", outPath, err)
	}
	return nil
}

// extract 从 ver-history.json 的原始字节里取指定版本的发布说明。
func extract(raw []byte, target string) (string, error) {
	var history historyFile
	if err := json.Unmarshal(raw, &history); err != nil {
		return "", fmt.Errorf("解析 ver-history.json 失败: %w", err)
	}
	var entry *historyEntry
	for index := range history.Versions {
		if strings.TrimSpace(history.Versions[index].Version) == target {
			entry = &history.Versions[index]
			break
		}
	}
	if entry == nil {
		return "", fmt.Errorf("ver-history.json 没有版本 %s 的记录；发版前先补一条", target)
	}
	notes := strings.TrimSpace(entry.Notes)
	if notes == "" {
		return "", fmt.Errorf("ver-history.json 里 %s 的 notes 为空", target)
	}
	body := notes + "\n"
	if en := strings.TrimSpace(entry.NotesEN); en != "" && en != notes {
		body += "\n---\n\n" + en + "\n"
	}
	return body, nil
}
