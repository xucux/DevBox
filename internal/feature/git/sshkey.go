package git

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/xucux/devbox/internal/platform"
)

// sshKey 是 ~/.ssh 下的一把密钥。
type sshKey struct {
	Name        string
	PrivatePath string
	PublicPath  string
	Type        string
	Bits        int
	Comment     string
	Fingerprint string
	// Encrypted 表示私钥带 passphrase（用空 passphrase 推导公钥失败时判定）。
	Encrypted bool
	InAgent   bool
	HasPublic bool
	ModTime   time.Time
}

// agentState 是 ssh-agent 的探测结果。
type agentState struct {
	Available bool
	Err       string
}

// loadSSHKeys 扫描 ~/.ssh 下的私钥，并探测 ssh-agent。
func loadSSHKeys(ctx context.Context, runner Runner, dir string) ([]sshKey, agentState) {
	if dir == "" {
		resolved, err := platform.SSHDir()
		if err != nil {
			return nil, agentState{Err: err.Error()}
		}
		dir = resolved
	}
	entries, err := os.ReadDir(dir)
	if os.IsNotExist(err) {
		agent, _ := loadAgent(ctx, runner)
		return nil, agent
	}
	if err != nil {
		return nil, agentState{Err: fmt.Sprintf("读取 %s 失败: %v", dir, err)}
	}

	agent, fingerprints := loadAgent(ctx, runner)
	keygen, keygenErr := runner.Look("ssh-keygen")
	hasKeygen := keygenErr == nil

	keys := make([]sshKey, 0, len(entries))
	for _, entry := range entries {
		if entry.IsDir() || isExcludedSSHFile(entry.Name()) {
			continue
		}
		privatePath := filepath.Join(dir, entry.Name())
		if !looksLikePrivateKey(privatePath, entry.Name()) {
			continue
		}
		info, err := entry.Info()
		if err != nil {
			continue
		}
		key := sshKey{
			Name:        entry.Name(),
			PrivatePath: privatePath,
			PublicPath:  privatePath + ".pub",
			Type:        keyTypeFromName(entry.Name()),
			ModTime:     info.ModTime(),
			InAgent:     false,
		}
		if raw, err := os.ReadFile(key.PublicPath); err == nil {
			key.HasPublic = true
			key.Type, key.Comment = parsePublicKey(string(raw))
			if hasKeygen {
				probePublicKey(ctx, runner, keygen, key.PublicPath, &key)
			}
		} else if hasKeygen {
			// 没有 .pub：用空 passphrase 现场推导；失败基本可以判定带 passphrase。
			probePrivateKey(ctx, runner, keygen, privatePath, &key)
		}
		if agent.Available && key.Fingerprint != "" && fingerprints[agentKey(key.Fingerprint)] {
			key.InAgent = true
		}
		keys = append(keys, key)
	}
	sort.SliceStable(keys, func(i, j int) bool { return strings.ToLower(keys[i].Name) < strings.ToLower(keys[j].Name) })
	return keys, agent
}

func agentKey(fingerprint string) string {
	fingerprint = strings.TrimSpace(fingerprint)
	if idx := strings.IndexByte(fingerprint, ' '); idx >= 0 {
		fingerprint = fingerprint[:idx]
	}
	return strings.ToLower(fingerprint)
}

// loadAgent 探测 ssh-agent，并返回当前已加载的指纹集合。
func loadAgent(ctx context.Context, runner Runner) (agentState, map[string]bool) {
	sshAdd, err := runner.Look("ssh-add")
	if err != nil {
		return agentState{}, nil
	}
	runCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	res, err := runner.Run(runCtx, sshAdd, "-l")
	if err != nil {
		return agentState{Err: err.Error()}, nil
	}
	fps := map[string]bool{}
	for _, line := range strings.Split(strings.ReplaceAll(res.Stdout, "\r\n", "\n"), "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		if _, fp, _, _ := parseKeygenLine(line); fp != "" {
			fps[agentKey(fp)] = true
		}
	}
	if res.Code == 2 || strings.Contains(strings.ToLower(res.Stderr), "could not open a connection") {
		return agentState{Err: strings.TrimSpace(res.Stderr)}, fps
	}
	return agentState{Available: true}, fps
}

// probePublicKey 用 ssh-keygen -l 取位数与指纹。
func probePublicKey(ctx context.Context, runner Runner, keygen, pubPath string, key *sshKey) {
	runCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	res, err := runner.Run(runCtx, keygen, "-l", "-f", pubPath)
	if err != nil || res.Code != 0 {
		return
	}
	bits, fp, comment, typ := parseKeygenLine(strings.TrimSpace(res.Stdout))
	if bits > 0 {
		key.Bits = bits
	}
	if fp != "" {
		key.Fingerprint = fp
	}
	if comment != "" {
		key.Comment = comment
	}
	if typ != "" {
		key.Type = typ
	}
}

// probePrivateKey 对没有 .pub 的私钥：先推导公钥，再算指纹。
func probePrivateKey(ctx context.Context, runner Runner, keygen, privatePath string, key *sshKey) {
	runCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	res, err := runner.Run(runCtx, keygen, "-y", "-P", "", "-f", privatePath)
	if err != nil || res.Code != 0 || strings.TrimSpace(res.Stdout) == "" {
		key.Encrypted = true
		return
	}
	derived := strings.TrimSpace(res.Stdout)
	typ, comment := parsePublicKey(derived)
	if typ != "" {
		key.Type = typ
	}
	if comment != "" {
		key.Comment = comment
	}
	fpRes, err := runner.RunInput(runCtx, keygen, []string{"-lf", "-"}, derived+"\n")
	if err != nil || fpRes.Code != 0 {
		return
	}
	bits, fp, fpComment, fpType := parseKeygenLine(strings.TrimSpace(fpRes.Stdout))
	if bits > 0 {
		key.Bits = bits
	}
	if fp != "" {
		key.Fingerprint = fp
	}
	if fpComment != "" {
		key.Comment = fpComment
	}
	if fpType != "" {
		key.Type = fpType
	}
}

// parseKeygenLine 解析 `256 SHA256:xxx comment (ED25519)`。
func parseKeygenLine(line string) (bits int, fingerprint, comment, typ string) {
	fields := strings.Fields(line)
	if len(fields) < 2 {
		return 0, "", "", ""
	}
	bits, _ = strconv.Atoi(fields[0])
	fingerprint = fields[1]
	rest := fields[2:]
	if len(rest) > 0 {
		last := rest[len(rest)-1]
		if strings.HasPrefix(last, "(") && strings.HasSuffix(last, ")") {
			typ = strings.Trim(last, "()")
			rest = rest[:len(rest)-1]
		}
	}
	comment = strings.Join(rest, " ")
	return bits, fingerprint, comment, typ
}

// parsePublicKey 解析 `ssh-ed25519 AAAA... comment`。
func parsePublicKey(content string) (typ, comment string) {
	fields := strings.Fields(strings.TrimSpace(content))
	if len(fields) == 0 {
		return "", ""
	}
	typ = fields[0]
	if len(fields) > 2 {
		comment = strings.Join(fields[2:], " ")
	}
	return typ, comment
}

// isExcludedSSHFile 排除公钥与 OpenSSH 自身的文件。
func isExcludedSSHFile(name string) bool {
	lower := strings.ToLower(name)
	switch {
	case strings.HasSuffix(lower, ".pub"):
		return true
	case lower == "config", lower == "config~":
		return true
	case strings.HasPrefix(lower, "known_hosts"):
		return true
	case strings.HasPrefix(lower, "authorized_keys"):
		return true
	case strings.HasPrefix(lower, "environment"):
		return true
	}
	return false
}

// looksLikePrivateKey 只认真正像私钥的文件：PEM 头或常见命名。
func looksLikePrivateKey(path, name string) bool {
	lower := strings.ToLower(name)
	if strings.HasPrefix(lower, "id_") || strings.HasSuffix(lower, "_key") || strings.HasSuffix(lower, ".pem") {
		return true
	}
	file, err := os.Open(path)
	if err != nil {
		return false
	}
	defer file.Close()
	buf := make([]byte, 128)
	n, _ := file.Read(buf)
	return strings.Contains(string(buf[:n]), "PRIVATE KEY")
}

func keyTypeFromName(name string) string {
	lower := strings.ToLower(name)
	switch {
	case strings.Contains(lower, "ed25519"):
		return "ED25519"
	case strings.Contains(lower, "ecdsa"):
		return "ECDSA"
	case strings.Contains(lower, "rsa"):
		return "RSA"
	}
	return ""
}

// generateSSHKey 调用 ssh-keygen 生成密钥对。
func generateSSHKey(ctx context.Context, runner Runner, keygen, dir, name, keyType string, bits int, comment, passphrase string) error {
	if err := validateKeyName(name); err != nil {
		return err
	}
	if err := platform.EnsurePrivateDir(dir); err != nil {
		return err
	}
	privatePath := filepath.Join(dir, name)
	if _, err := os.Stat(privatePath); err == nil {
		return fmt.Errorf("已存在同名密钥: %s", name)
	}
	args := []string{"-q", "-t", keyType, "-f", privatePath, "-C", comment, "-N", passphrase}
	if keyType == "rsa" || keyType == "ecdsa" {
		if bits <= 0 {
			bits = 4096
		}
		args = append(args, "-b", strconv.Itoa(bits))
	}
	runCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	res, err := runner.Run(runCtx, keygen, args...)
	if err != nil {
		return fmt.Errorf("生成密钥失败: %w", err)
	}
	if res.Code != 0 {
		return fmt.Errorf("生成密钥失败: %s", strings.TrimSpace(res.Stderr))
	}
	if err := platform.RestrictPrivateFile(privatePath); err != nil {
		return err
	}
	return nil
}

// validateKeyName 拒绝路径分隔符与上跳，避免写到 ~/.ssh 之外。
func validateKeyName(name string) error {
	name = strings.TrimSpace(name)
	if name == "" {
		return fmt.Errorf("密钥名称不能为空")
	}
	if name == "." || name == ".." || strings.ContainsAny(name, `/\:`) {
		return fmt.Errorf("密钥名称不能包含路径分隔符")
	}
	return nil
}

// sshAddKey 把密钥加入/移出 ssh-agent。
func sshAddKey(ctx context.Context, runner Runner, sshAdd, privatePath string, remove bool) error {
	args := []string{privatePath}
	if remove {
		args = []string{"-d", privatePath}
	}
	runCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	res, err := runner.Run(runCtx, sshAdd, args...)
	if err != nil {
		return fmt.Errorf("ssh-add 执行失败: %w", err)
	}
	if res.Code != 0 {
		msg := strings.TrimSpace(res.Stderr)
		if msg == "" {
			msg = strings.TrimSpace(res.Stdout)
		}
		return fmt.Errorf("ssh-add 失败: %s", msg)
	}
	return nil
}
