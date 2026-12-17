package update

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	vivaupdate "github.com/vivaui/viva/update"

	"github.com/xucux/devbox/internal/core"
)

const (
	// MaxSharedVersions 是更新缓存里保留并可供局域网共享的版本数上限（按语义化版本从新到旧）。
	MaxSharedVersions = 3

	shareIndexSchema = 1
	shareIndexName   = "share-index.json"
)

// Artifact 是一份已按签名 feed 校验、可被本机复用 / 向局域网提供的更新安装包。
type Artifact struct {
	SHA256 string `json:"sha256"` // 64 位小写十六进制，唯一键
	// FileName 是缓存目录里的文件名（资产 URL 的 basename），禁止含路径分隔符。
	FileName    string    `json:"fileName"`
	Size        int64     `json:"size"`
	Version     string    `json:"version,omitempty"`
	Channel     string    `json:"channel,omitempty"`
	OS          string    `json:"os,omitempty"`
	Arch        string    `json:"arch,omitempty"`
	Format      string    `json:"format,omitempty"`
	VerifiedAt  time.Time `json:"verifiedAt,omitempty"`
	ModTimeNano int64     `json:"mtime,omitempty"` // 快速失效判断（文件被替换/重写）
}

// PeerFetchRequest 是一次局域网拉取请求：摘要、大小与落盘文件名来自签名 feed。
type PeerFetchRequest struct {
	SHA256   string
	FileName string
	Size     int64
	// Dir 是接收方缓存目录（通常与 ShareStore.Dir() 相同）。
	Dir string
}

// FetchResult 是局域网拉取结果：校验通过的落盘路径与来源节点昵称。
type FetchResult struct {
	Path     string
	PeerName string
}

// PeerFetcher 由 lanchat 实现，shell 在下载编排里调用；ctx 取消/超时立即停流。
type PeerFetcher interface {
	// FetchUpdate 向在线邻居查询摘要，流式拉到请求目录并完成 size+sha256 校验；
	// 没有可用邻居时快速返回 ErrNoPeer。进度与来源回调可在后台线程调用。
	FetchUpdate(ctx context.Context, req PeerFetchRequest, onSource func(peerName string), progress func(done, total int64)) (FetchResult, error)
}

// ErrNoPeer 表示当前局域网里没有可用的更新包来源。
var ErrNoPeer = errors.New("没有可用的局域网更新源")

type shareIndexDoc struct {
	Schema    int        `json:"schema"`
	Artifacts []Artifact `json:"artifacts"`
}

// ShareStore 管理更新缓存目录里已校验安装包的索引（按 sha256），并发安全、不做 UI。
type ShareStore struct {
	dir      string
	onChange func()

	mu     sync.Mutex
	bySHA  map[string]Artifact
	active map[string]int // sha -> 正在发送/引用中的数量（清理时跳过）

	persistMu sync.Mutex
}

// OpenShareStore 打开（必要时创建）缓存目录并载入索引；onChange 在可共享清单变化时回调。
func OpenShareStore(dir string, onChange func()) *ShareStore {
	s := &ShareStore{
		dir:      dir,
		onChange: onChange,
		bySHA:    map[string]Artifact{},
		active:   map[string]int{},
	}
	if strings.TrimSpace(dir) != "" {
		_ = os.MkdirAll(dir, 0o755)
	}
	s.loadIndex()
	return s
}

// Dir 返回缓存目录。
func (s *ShareStore) Dir() string { return s.dir }

// Count 返回当前索引里的可共享包数量。
func (s *ShareStore) Count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.bySHA)
}

// Register 登记一份已校验的安装包并落盘索引；成功后按版本清理只保留最近 3 个版本。
func (s *ShareStore) Register(a Artifact) error {
	a.SHA256 = NormalizeSHA256(a.SHA256)
	if !ValidSHA256(a.SHA256) {
		return errors.New("更新包摘要无效")
	}
	a.FileName = strings.TrimSpace(a.FileName)
	if !ValidArtifactFileName(a.FileName) {
		return errors.New("更新包文件名无效")
	}
	if a.Size <= 0 {
		return errors.New("更新包大小无效")
	}
	if strings.TrimSpace(a.Version) == "" {
		a.Version = versionFromFileName(a.FileName)
	}
	version := artifactVersion(a)
	if version == "" {
		return errors.New("更新包版本无法解析")
	}
	a.Version = version
	info, err := os.Stat(filepath.Join(s.dir, a.FileName))
	if err != nil {
		return fmt.Errorf("更新包文件不存在: %w", err)
	}
	if !info.Mode().IsRegular() || info.Size() != a.Size {
		return errors.New("更新包文件大小与摘要信息不一致")
	}
	if a.ModTimeNano == 0 {
		a.ModTimeNano = info.ModTime().UnixNano()
	}
	if a.VerifiedAt.IsZero() {
		a.VerifiedAt = time.Now()
	}

	s.mu.Lock()
	s.bySHA[a.SHA256] = a
	s.mu.Unlock()
	persistErr := s.persist()
	s.Prune()
	s.removePartial(a)
	s.notify()
	return persistErr
}

// removePartial 清掉同摘要的局域网残留临时文件；成功登记后不再需要续传它。
func (s *ShareStore) removePartial(a Artifact) {
	if strings.TrimSpace(s.dir) == "" || a.SHA256 == "" || a.FileName == "" {
		return
	}
	_ = os.Remove(filepath.Join(s.dir, PartialFileName(a.FileName, a.SHA256)))
}

// PartialFileName 是局域网拉取的断点续传临时文件名。
func PartialFileName(fileName, sha string) string {
	short := NormalizeSHA256(sha)
	if len(short) > 8 {
		short = short[:8]
	}
	return fileName + ".lanpart-" + short
}

// Lookup 按 sha256 查已验证安装包；文件被清除/大小或修改时间变化时剔除并返回 miss。
func (s *ShareStore) Lookup(sha string) (Artifact, bool) {
	a, _, ok := s.lookup(sha, false)
	return a, ok
}

// Acquire 与 Lookup 相同，但把该包标记为使用中（清理时跳过）；release 必须调用。
func (s *ShareStore) Acquire(sha string) (Artifact, func(), bool) {
	return s.lookup(sha, true)
}

func (s *ShareStore) lookup(sha string, acquire bool) (Artifact, func(), bool) {
	sha = NormalizeSHA256(sha)
	if sha == "" {
		return Artifact{}, nil, false
	}
	var stale bool
	s.mu.Lock()
	a, ok := s.bySHA[sha]
	if !ok {
		s.mu.Unlock()
		return Artifact{}, nil, false
	}
	if !s.fileMatches(a) {
		delete(s.bySHA, sha)
		stale = true
		s.mu.Unlock()
		if stale {
			_ = s.persist()
			s.notify()
		}
		return Artifact{}, nil, false
	}
	var release func()
	if acquire {
		s.active[sha]++
		release = func() {
			s.mu.Lock()
			if s.active[sha] > 0 {
				s.active[sha]--
				if s.active[sha] == 0 {
					delete(s.active, sha)
				}
			}
			s.mu.Unlock()
		}
	}
	s.mu.Unlock()
	return a, release, true
}

// Prune 只保留最近 MaxSharedVersions 个版本：删除更旧版本的缓存文件与索引条目。
//
// 同一版本的多平台/通道包都保留；正在被引用（Acquire）的文件本轮跳过；
// 只处理索引登记且文件名合法的文件，不碰索引文件与下载临时文件。
func (s *ShareStore) Prune() {
	type versionGroup struct {
		version string
		items   []Artifact
	}
	var groups []versionGroup
	changed := false

	s.mu.Lock()
	// 先剔除磁盘上已失效的条目。
	for sha, a := range s.bySHA {
		if !s.fileMatches(a) {
			delete(s.bySHA, sha)
			changed = true
		}
	}
	byVersion := map[string]int{}
	for _, a := range s.bySHA {
		version := artifactVersion(a)
		if version == "" {
			continue // 无法比较版本的条目不参与清理，也不会占名额
		}
		index, ok := byVersion[version]
		if !ok {
			index = len(groups)
			byVersion[version] = index
			groups = append(groups, versionGroup{version: version})
		}
		groups[index].items = append(groups[index].items, a)
	}
	// 语义化版本从新到旧。
	sort.SliceStable(groups, func(i, j int) bool {
		cmp, err := vivaupdate.Compare(groups[i].version, groups[j].version)
		if err != nil {
			return false
		}
		return cmp > 0
	})
	var drop []Artifact
	for index := MaxSharedVersions; index < len(groups); index++ {
		drop = append(drop, groups[index].items...)
	}
	for _, a := range drop {
		if s.active[a.SHA256] > 0 {
			continue
		}
		path := filepath.Join(s.dir, a.FileName)
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			continue // 被占用/删除失败：保留索引，下次再清
		}
		delete(s.bySHA, a.SHA256)
		changed = true
	}
	s.mu.Unlock()

	if changed {
		_ = s.persist()
		s.notify()
	}
}

// ScanLegacy 扫描缓存目录，把不依赖索引就存在的旧版安装包（DevBox-<ver>-...）计算 sha256 后接入共享。
//
// 只识别标准资产文件名；在后台调用（会读取并哈希大文件），不阻塞窗口线程。
func (s *ShareStore) ScanLegacy() {
	if strings.TrimSpace(s.dir) == "" {
		return
	}
	entries, err := os.ReadDir(s.dir)
	if err != nil {
		return
	}
	type knownFile struct {
		sha     string
		size    int64
		modTime int64
	}
	s.mu.Lock()
	known := make(map[string]knownFile, len(s.bySHA))
	for sha, a := range s.bySHA {
		known[a.FileName] = knownFile{sha: sha, size: a.Size, modTime: a.ModTimeNano}
	}
	s.mu.Unlock()

	var found []Artifact
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		name := entry.Name()
		if !ValidArtifactFileName(name) {
			continue
		}
		version := versionFromFileName(name)
		if version == "" {
			continue
		}
		info, err := entry.Info()
		if err != nil || !info.Mode().IsRegular() || info.Size() <= 0 {
			continue
		}
		if k, ok := known[name]; ok && k.size == info.Size() && k.modTime == info.ModTime().UnixNano() {
			// 已有索引且大小/修改时间一致：不重复读盘哈希，失效判断交给 Lookup。
			continue
		}
		sha, err := hashFile(filepath.Join(s.dir, name))
		if err != nil {
			continue
		}
		after, err := os.Stat(filepath.Join(s.dir, name))
		if err != nil || !after.Mode().IsRegular() ||
			after.Size() != info.Size() || !after.ModTime().Equal(info.ModTime()) {
			continue
		}
		found = append(found, Artifact{
			SHA256:      sha,
			FileName:    name,
			Size:        info.Size(),
			Version:     version,
			VerifiedAt:  time.Now(),
			ModTimeNano: info.ModTime().UnixNano(),
		})
	}
	if len(found) > 0 {
		s.mu.Lock()
		for _, a := range found {
			if _, exists := s.bySHA[a.SHA256]; !exists {
				s.bySHA[a.SHA256] = a
			}
		}
		s.mu.Unlock()
		_ = s.persist()
	}
	s.Prune()
	if len(found) > 0 {
		s.notify()
	}
}

// CachedArtifact 检查 dir 里是否已有与资产 fileName/size/sha256 完全一致的完整文件。
//
// 会完整读盘计算 sha256（由调用方放在后台 goroutine 里）；命中可跳过局域网与 HTTP 下载。
func CachedArtifact(dir string, asset vivaupdate.Asset) (string, bool) {
	if strings.TrimSpace(dir) == "" || asset.Size <= 0 {
		return "", false
	}
	sha := NormalizeSHA256(asset.SHA256)
	if !ValidSHA256(sha) {
		return "", false
	}
	name := AssetFileName(asset)
	path := filepath.Join(dir, name)
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() != asset.Size {
		return "", false
	}
	if got, err := hashFile(path); err != nil || got != sha {
		return "", false
	}
	return path, true
}

// AssetFileName 返回资产 URL 的文件名（与 viva update 的缓存命名规则一致）。
func AssetFileName(asset vivaupdate.Asset) string {
	if parsed, err := url.Parse(asset.URL); err == nil {
		name := path.Base(strings.ReplaceAll(parsed.Path, "\\", "/"))
		if ValidArtifactFileName(name) {
			return name
		}
	}
	return "update-archive"
}

// ValidArtifactFileName 判断缓存文件名是否安全（单层、不含路径分隔符与非法字符）。
func ValidArtifactFileName(name string) bool {
	if name == "" || name == "." || name == ".." || strings.HasPrefix(name, ".") {
		return false
	}
	if name != filepath.Base(name) {
		return false
	}
	return !strings.ContainsAny(name, "/\\:*?\"<>|\x00")
}

// NormalizeSHA256 统一小写并去空白。
func NormalizeSHA256(raw string) string {
	return strings.ToLower(strings.TrimSpace(raw))
}

// ValidSHA256 报告是否为 64 位十六进制摘要。
func ValidSHA256(sha string) bool {
	if len(sha) != 64 {
		return false
	}
	_, err := hex.DecodeString(sha)
	return err == nil
}

// VerifyFile 校验文件大小与 sha256 是否与期望一致。
func VerifyFile(path string, size int64, sha string) bool {
	sha = NormalizeSHA256(sha)
	if !ValidSHA256(sha) || size <= 0 {
		return false
	}
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() != size {
		return false
	}
	got, err := hashFile(path)
	return err == nil && got == sha
}

func (s *ShareStore) fileMatches(a Artifact) bool {
	if !ValidArtifactFileName(a.FileName) {
		return false
	}
	info, err := os.Stat(filepath.Join(s.dir, a.FileName))
	if err != nil || !info.Mode().IsRegular() || info.Size() != a.Size {
		return false
	}
	if a.ModTimeNano != 0 && info.ModTime().UnixNano() != a.ModTimeNano {
		return false
	}
	return true
}

func (s *ShareStore) loadIndex() {
	if strings.TrimSpace(s.dir) == "" {
		return
	}
	raw, err := os.ReadFile(filepath.Join(s.dir, shareIndexName))
	if err != nil {
		return
	}
	var doc shareIndexDoc
	if err := json.Unmarshal(raw, &doc); err != nil || doc.Schema != shareIndexSchema {
		return
	}
	for _, a := range doc.Artifacts {
		a.SHA256 = NormalizeSHA256(a.SHA256)
		if !ValidSHA256(a.SHA256) || !ValidArtifactFileName(a.FileName) || a.Size <= 0 {
			continue
		}
		version := artifactVersion(a)
		if version == "" {
			continue
		}
		a.Version = version
		s.mu.Lock()
		if s.fileMatches(a) {
			s.bySHA[a.SHA256] = a
		}
		s.mu.Unlock()
	}
}

func (s *ShareStore) persist() error {
	if strings.TrimSpace(s.dir) == "" {
		return errors.New("更新缓存目录为空")
	}
	s.persistMu.Lock()
	defer s.persistMu.Unlock()

	s.mu.Lock()
	doc := shareIndexDoc{Schema: shareIndexSchema, Artifacts: make([]Artifact, 0, len(s.bySHA))}
	for _, a := range s.bySHA {
		doc.Artifacts = append(doc.Artifacts, a)
	}
	s.mu.Unlock()
	sort.Slice(doc.Artifacts, func(i, j int) bool { return doc.Artifacts[i].SHA256 < doc.Artifacts[j].SHA256 })

	raw, err := json.MarshalIndent(doc, "", "  ")
	if err != nil {
		return fmt.Errorf("序列化共享索引失败: %w", err)
	}
	raw = append(raw, '\n')
	if err := os.MkdirAll(s.dir, 0o755); err != nil {
		return fmt.Errorf("创建更新缓存目录失败: %w", err)
	}
	if err := core.WriteFileAtomic(filepath.Join(s.dir, shareIndexName), raw, 0o644); err != nil {
		return fmt.Errorf("写入共享索引失败: %w", err)
	}
	return nil
}

func (s *ShareStore) notify() {
	if s.onChange != nil {
		s.onChange()
	}
}

// artifactVersion 取可供比较的语义化版本：优先 Artifact.Version，缺失时从文件名推断。
func artifactVersion(a Artifact) string {
	version := normalizeVersion(a.Version)
	if _, err := vivaupdate.Compare(version, "0.0.0"); err == nil {
		return version
	}
	return versionFromFileName(a.FileName)
}

// normalizeVersion 去掉版本号前导 v/V，保证同一版本不会因写法不同分成两组。
func normalizeVersion(raw string) string {
	return strings.TrimPrefix(strings.TrimPrefix(strings.TrimSpace(raw), "v"), "V")
}

// versionFromFileName 从 DevBox-<version>-<os>-<arch>... 解析版本号。
func versionFromFileName(name string) string {
	if !ValidArtifactFileName(name) {
		return ""
	}
	lower := strings.ToLower(name)
	isArtifact := strings.HasSuffix(lower, ".exe") ||
		strings.HasSuffix(lower, ".zip") ||
		strings.HasSuffix(lower, ".tar.gz")
	if !isArtifact {
		return ""
	}
	parts := strings.Split(name, "-")
	if len(parts) < 3 || !strings.EqualFold(parts[0], "DevBox") {
		return ""
	}
	version := strings.TrimSpace(parts[1])
	if _, err := vivaupdate.Compare(version, "0.0.0"); err != nil {
		return ""
	}
	return version
}

func hashFile(path string) (string, error) {
	file, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer file.Close()
	hasher := sha256.New()
	if _, err := io.Copy(hasher, file); err != nil {
		return "", err
	}
	return hex.EncodeToString(hasher.Sum(nil)), nil
}
