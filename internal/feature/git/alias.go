package git

import (
	"regexp"
	"strings"
)

// ReplaceHostInText 把文本里的 Git 地址主机名替换成 SSH Host 别名。
//
// 支持三种输入：
//
//	git@github.com:22/group/repo.git  → git@<alias>:22/group/repo.git
//	git@github.com:group/repo.git     → git@<alias>:group/repo.git
//	https://github.com/group/repo.git → git@<alias>:/group/repo.git
//
// 返回替换后的地址与替换后的完整文本；没有识别到地址时两者都为空。
func ReplaceHostInText(text, alias string) (replacedURL, fullText string) {
	alias = firstToken(alias)
	if strings.TrimSpace(text) == "" || alias == "" {
		return "", ""
	}
	if match := sshWithPortPattern.FindStringSubmatch(text); match != nil {
		// match[0] 完整地址，match[1] 端口，match[2] 路径
		replaced := "git@" + alias + ":" + match[1] + "/" + match[2]
		return replaced, strings.Replace(text, match[0], replaced, 1)
	}
	if match := sshPattern.FindStringSubmatch(text); match != nil {
		replaced := "git@" + alias + ":" + match[1]
		return replaced, strings.Replace(text, match[0], replaced, 1)
	}
	if match := httpsPattern.FindStringSubmatch(text); match != nil {
		path := strings.TrimPrefix(match[1], "/")
		if path == "" {
			return "", ""
		}
		replaced := "git@" + alias + ":" + path
		return replaced, strings.Replace(text, match[0], replaced, 1)
	}
	return "", ""
}

var (
	sshWithPortPattern = regexp.MustCompile(`git@[^:\s]+:(\d+)/([^\s]+)`)
	sshPattern         = regexp.MustCompile(`git@[^:\s]+:([^\s]+)`)
	httpsPattern       = regexp.MustCompile(`https://[^/\s]+(/[^\s]*)?`)
)

// GitRemoteCommand 生成常用的 git remote 命令；地址为空时返回空串。
func GitRemoteCommand(url string) string {
	if strings.TrimSpace(url) == "" {
		return ""
	}
	return "git remote add origin " + url
}
