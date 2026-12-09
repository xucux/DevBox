package git

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// gitState 是一次 Git 配置读取的结果。
type gitState struct {
	// Available 表示找到了 git 可执行文件；否则只读展示 ~/.gitconfig。
	Available bool
	GitPath   string
	// ConfigPath 是实际读取的全局配置文件路径（git 可能用 XDG 位置）。
	ConfigPath string
	Values     map[string]string
	Includes   []includeRule
	Err        string
}

// includeRule 是只读展示的 include / includeIf 规则。
type includeRule struct {
	Condition string
	Path      string
}

// gitForm 是界面上的 Git 全局配置表单。
type gitForm struct {
	UserName         string
	UserEmail        string
	AutoCRLF         string
	Editor           string
	DefaultBranch    string
	QuotePath        bool
	CredentialHelper string
	HTTPProxy        string
	HTTPSProxy       string
	PullRebase       string
	PushDefault      string
	SSHCommand       string
}

// keyChange 是一条待写入的配置变更。
type keyChange struct {
	Key string
	Old string
	New string
}

// loadGit 读取全局 Git 配置。
//
// 有 git 时以 `git config --global` 为准（含 include 展开）；
// 没有 git 时回退解析 ~/.gitconfig，页面只读。
func loadGit(ctx context.Context, runner Runner, homeDir string) gitState {
	st := gitState{Values: map[string]string{}}
	if homeDir == "" {
		homeDir, _ = os.UserHomeDir()
	}
	defaultPath := filepath.Join(homeDir, ".gitconfig")
	st.ConfigPath = defaultPath

	gitPath, err := runner.Look("git")
	if err != nil {
		loadGitFallback(&st, defaultPath)
		return st
	}
	st.Available = true
	st.GitPath = gitPath

	runCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	res, err := runner.Run(runCtx, gitPath, "config", "--global", "--list", "--show-origin")
	if err != nil {
		st.Err = fmt.Sprintf("执行 git 失败: %v", err)
		loadGitFallback(&st, defaultPath)
		return st
	}
	if res.Code != 0 {
		// 配置文件不存在时 git 可能返回非零；按空配置处理，仍然可写。
		if strings.TrimSpace(res.Stderr) != "" {
			st.Err = strings.TrimSpace(res.Stderr)
		}
		loadGitFallback(&st, defaultPath)
		return st
	}

	origin := ""
	for _, line := range strings.Split(strings.ReplaceAll(res.Stdout, "\r\n", "\n"), "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		originPart, kv := "", line
		if idx := strings.IndexByte(line, '\t'); idx >= 0 {
			originPart, kv = line[:idx], line[idx+1:]
		}
		if origin == "" && strings.HasPrefix(originPart, "file:") {
			origin = strings.TrimPrefix(originPart, "file:")
		}
		key, value := splitKeyValue(kv)
		if key == "" {
			continue
		}
		st.Values[strings.ToLower(key)] = value
	}
	if origin != "" {
		st.ConfigPath = filepath.FromSlash(strings.Trim(origin, `"`))
	}
	st.Includes = includeRules(st.Values)
	return st
}

// loadGitFallback 在没有 git 或读取失败时解析 ~/.gitconfig。
func loadGitFallback(st *gitState, path string) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return
	}
	ini := parseIni(string(raw))
	st.Values = ini.mapValues()
	st.Includes = includeRules(st.Values)
}

// includeRules 从展平的键值里挑出 include/includeIf。
func includeRules(values map[string]string) []includeRule {
	var out []includeRule
	for key, value := range values {
		switch {
		case strings.HasPrefix(key, "includeif.") && strings.HasSuffix(key, ".path"):
			cond := strings.TrimSuffix(strings.TrimPrefix(key, "includeif."), ".path")
			out = append(out, includeRule{Condition: cond, Path: value})
		case key == "include.path":
			out = append(out, includeRule{Condition: "include", Path: value})
		}
	}
	return out
}

// formFromValues 把键值映射到表单，并补齐 git 的默认值。
func formFromValues(values map[string]string) gitForm {
	quotePath := true
	if raw, ok := values["core.quotepath"]; ok && raw != "" {
		quotePath = !isFalse(raw)
	}
	return gitForm{
		UserName:         values["user.name"],
		UserEmail:        values["user.email"],
		AutoCRLF:         values["core.autocrlf"],
		Editor:           values["core.editor"],
		DefaultBranch:    values["init.defaultbranch"],
		QuotePath:        quotePath,
		CredentialHelper: values["credential.helper"],
		HTTPProxy:        values["http.proxy"],
		HTTPSProxy:       values["https.proxy"],
		PullRebase:       values["pull.rebase"],
		PushDefault:      values["push.default"],
		SSHCommand:       values["core.sshcommand"],
	}
}

func isFalse(raw string) bool {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "false", "no", "off", "0":
		return true
	}
	return false
}

// diffForm 返回表单相对当前值的变更，按界面顺序排列。
func diffForm(values map[string]string, form gitForm) []keyChange {
	changes := make([]keyChange, 0, 12)
	add := func(key, newValue string) {
		old := strings.TrimSpace(values[key])
		newValue = strings.TrimSpace(newValue)
		if old == newValue {
			return
		}
		changes = append(changes, keyChange{Key: key, Old: old, New: newValue})
	}
	add("user.name", form.UserName)
	add("user.email", form.UserEmail)
	add("core.autocrlf", form.AutoCRLF)
	add("core.editor", form.Editor)
	add("init.defaultbranch", form.DefaultBranch)
	oldQuote, ok := values["core.quotepath"]
	if !ok || oldQuote == "" {
		oldQuote = "true"
	}
	newQuote := "false"
	if form.QuotePath {
		newQuote = "true"
	}
	if !strings.EqualFold(oldQuote, newQuote) {
		changes = append(changes, keyChange{Key: "core.quotepath", Old: oldQuote, New: newQuote})
	}
	add("credential.helper", form.CredentialHelper)
	add("http.proxy", form.HTTPProxy)
	add("https.proxy", form.HTTPSProxy)
	add("pull.rebase", form.PullRebase)
	add("push.default", form.PushDefault)
	add("core.sshcommand", form.SSHCommand)
	return changes
}

// applyGitChanges 逐条写 git 配置，并回读校验。
//
// 用 --replace-all 保证一个键只有一个值：界面只展示/编辑单值，
// 保留多值会让「看到的」和「生效的」不一致。
func applyGitChanges(ctx context.Context, runner Runner, gitPath string, changes []keyChange) error {
	if len(changes) == 0 {
		return nil
	}
	runCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()

	for _, change := range changes {
		var args []string
		if change.New == "" {
			args = []string{"config", "--global", "--unset-all", change.Key}
		} else {
			args = []string{"config", "--global", "--replace-all", change.Key, change.New}
		}
		res, err := runner.Run(runCtx, gitPath, args...)
		if err != nil {
			return fmt.Errorf("写入 %s 失败: %w", change.Key, err)
		}
		if change.New != "" && res.Code != 0 {
			return fmt.Errorf("写入 %s 失败: %s", change.Key, strings.TrimSpace(res.Stderr))
		}
	}

	// 回读校验：git 写失败但退出码为 0 的情况也要兜住。
	for _, change := range changes {
		res, err := runner.Run(runCtx, gitPath, "config", "--global", "--get", change.Key)
		if err != nil {
			return fmt.Errorf("校验 %s 失败: %w", change.Key, err)
		}
		got := strings.TrimSpace(res.Stdout)
		if change.New == "" {
			if got != "" {
				return fmt.Errorf("校验 %s 失败: 仍为 %q", change.Key, got)
			}
			continue
		}
		if got != change.New {
			return fmt.Errorf("校验 %s 失败: 期望 %q，实际 %q", change.Key, change.New, got)
		}
	}
	return nil
}
