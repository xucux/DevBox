// Package update 是 DevBox 的桌面端更新客户端。
//
// 发布侧用 `viva feed` 生成 latest.json + Ed25519 分离签名；这里拉取、验签、
// 比对版本，再用 viva 的 update 包下载与安装。与 viva 的 Feed 相比多认一个
// latest.description / description_en 字段（由发版流程从 ver-history.json 注入），
// 用于在设置页直接展示本次发布说明。
package update

import (
	"context"
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"runtime"
	"strings"
	"time"

	vivaupdate "github.com/vivaui/viva/update"

	"github.com/xucux/devbox/assets"
	"github.com/xucux/devbox/internal/core"
)

const (
	// AppID 必须与 viva.toml 的 [app] id 一致。
	AppID = "dev.xucux.devbox"

	// 稳定通道走 GitHub 的 latest 别名；测试通道走固定 beta Release 里的滚动 feed。
	stableFeedURL = "https://github.com/xucux/DevBox/releases/latest/download/latest.json"
	betaFeedURL   = "https://github.com/xucux/DevBox/releases/download/beta/latest.json"

	maxFeedBytes      int64 = 1 << 20
	maxSignatureBytes int64 = 4 << 10
	feedTimeout             = 30 * time.Second
)

var (
	// ErrSignature 表示 latest.json 与 .sig 对不上，或不是内置公钥签的。
	ErrSignature = errors.New("更新包签名校验失败")
	// ErrFeed 表示 latest.json 的字段不符合契约。
	ErrFeed = errors.New("更新信息格式无效")
)

// Release 是一次可用更新，供界面展示与下载安装。
type Release struct {
	Version string
	Date    time.Time
	// NotesURL 是 Release 页面。
	NotesURL string
	// Description 是本次发布说明（Markdown，中文）；DescriptionEN 可选。
	Description   string
	DescriptionEN string
	// Asset 是当前平台要下载的资产，由 feed 按 nsis > zip > tar.gz 选出。
	Asset vivaupdate.Asset
}

// Settings 是一次检查 / 下载所需的全部配置。
type Settings struct {
	// Current 是正在运行的版本。
	Current string
	// Beta 决定拉稳定 feed 还是测试 feed。
	Beta bool
	// Proxy 是网络代理设置（core.UpdateConfig.Proxy）。
	Proxy string
	// Source 是更新源：core.UpdateSourceGitHub / core.UpdateSourceMirror。
	Source string
	// Mirror 是镜像前缀，仅 Source 为 mirror 时使用。
	Mirror string
}

// Manager 按当前版本与通道检查与安装更新，可重复使用但只服务一个通道。
type Manager struct {
	current string
	channel string
	source  string
	// mirrorPrefix 非空表示走镜像：feed 与资产地址都加这个前缀。
	mirrorPrefix string
	feedURL      string
	keys         []ed25519.PublicKey
	client       *vivaupdate.Client
	httpClient   *http.Client
}

// New 构造更新客户端。
func New(settings Settings) (*Manager, error) {
	key, err := vivaupdate.ParsePublicKey(assets.UpdatePubKey)
	if err != nil {
		return nil, fmt.Errorf("内置更新公钥无效: %w", err)
	}
	channel, rawFeedURL := "stable", stableFeedURL
	if settings.Beta {
		channel, rawFeedURL = "beta", betaFeedURL
	}
	source := core.NormalizeUpdateSource(settings.Source)
	feedURL := rawFeedURL
	mirrorPrefix := ""
	proxy := settings.Proxy
	if source == core.UpdateSourceMirror {
		prefix, err := core.NormalizeUpdateMirror(settings.Mirror)
		if err != nil {
			return nil, err
		}
		mirrorPrefix = prefix
		// 镜像前缀作用于 latest.json、签名与安装包地址。
		feedURL = prefix + rawFeedURL
		// 镜像通道直连：镜像本身就是加速入口，不再叠加用户配置的网络代理。
		proxy = core.UpdateProxyNone
	}
	transport, err := proxyTransport(proxy)
	if err != nil {
		return nil, err
	}
	httpClient := &http.Client{
		Transport: transport,
		Timeout:   feedTimeout,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if req.URL.Scheme != "https" {
				return fmt.Errorf("更新地址必须使用 HTTPS")
			}
			if len(via) >= 10 {
				return errors.New("重定向次数过多")
			}
			return nil
		},
	}
	client, err := vivaupdate.New(vivaupdate.Config{
		FeedURL:    feedURL,
		PublicKeys: []ed25519.PublicKey{key},
		App:        AppID,
		Channel:    channel,
		Current:    settings.Current,
		// 下载资产走同一个 Transport：代理配置必须覆盖「检查 + 下载」两段，
		// 只给 feed 设代理会出现「能检查到新版本、下载却超时」的半吊子状态。
		HTTP: httpClient,
	})
	if err != nil {
		return nil, err
	}
	return &Manager{
		current:      settings.Current,
		channel:      channel,
		source:       source,
		mirrorPrefix: mirrorPrefix,
		feedURL:      feedURL,
		keys:         []ed25519.PublicKey{key},
		client:       client,
		httpClient:   httpClient,
	}, nil
}

// proxyTransport 按代理设置构造 Transport 的代理函数。
//
// 三种取值：
//   - system（空串）：Proxy=nil，走 Go 默认的 HTTP_PROXY/HTTPS_PROXY；
//   - none：显式返回 nil，任何请求都不走代理（含环境变量里配的）；
//   - URL：http/https/socks5 交给 net/http 自己分发（它对 socks5 有内建支持）。
func proxyTransport(proxy string) (*http.Transport, error) {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	value, err := core.NormalizeUpdateProxy(proxy)
	if err != nil {
		return nil, err
	}
	switch value {
	case core.UpdateProxySystem:
		// 保持默认：Transport.Proxy 未设置时读环境变量。
	case core.UpdateProxyNone:
		transport.Proxy = func(*http.Request) (*url.URL, error) { return nil, nil }
	default:
		parsed, parseErr := url.Parse(value)
		if parseErr != nil {
			return nil, fmt.Errorf("更新代理地址无效: %w", parseErr)
		}
		transport.Proxy = http.ProxyURL(parsed)
	}
	return transport, nil
}

// Channel 返回当前通道（stable / beta），供界面显示。
func (m *Manager) Channel() string { return m.channel }

// Check 拉取并验签 latest.json；已是最新时返回 (nil, nil)。
func (m *Manager) Check(ctx context.Context) (*Release, error) {
	body, err := m.get(ctx, m.feedURL, maxFeedBytes)
	if err != nil {
		return nil, err
	}
	signatureText, err := m.get(ctx, m.feedURL+".sig", maxSignatureBytes)
	if err != nil {
		return nil, err
	}
	signature, err := decodeSignature(signatureText)
	if err != nil {
		return nil, err
	}
	if !verifyAny(m.keys, body, signature) {
		return nil, ErrSignature
	}

	var doc feed
	if err := json.Unmarshal(body, &doc); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrFeed, err)
	}
	if err := doc.validate(m.channel); err != nil {
		return nil, err
	}
	order, err := vivaupdate.Compare(doc.Latest.Version, m.current)
	if err != nil {
		return nil, fmt.Errorf("%w: 版本号无法比较: %v", ErrFeed, err)
	}
	if order <= 0 {
		return nil, nil
	}
	asset, err := doc.toFeed().Asset(runtime.GOOS, runtime.GOARCH)
	if err != nil {
		return nil, err
	}
	if m.mirrorPrefix != "" {
		asset = mirrorAsset(asset, m.mirrorPrefix)
	}
	return &Release{
		Version:       doc.Latest.Version,
		Date:          doc.Latest.Date,
		NotesURL:      doc.Latest.NotesURL,
		Description:   doc.Latest.Description,
		DescriptionEN: doc.Latest.DescriptionEN,
		Asset:         asset,
	}, nil
}

// mirrorAsset 给资产地址（含增量补丁）加上镜像前缀；校验用的 size / sha256 不变。
func mirrorAsset(asset vivaupdate.Asset, prefix string) vivaupdate.Asset {
	asset.URL = mirrorURL(prefix, asset.URL)
	for index := range asset.Patches {
		asset.Patches[index].URL = mirrorURL(prefix, asset.Patches[index].URL)
	}
	return asset
}

// mirrorURL 把镜像前缀拼在 GitHub 原始地址前：https://gh-proxy.org/ + https://github.com/...
func mirrorURL(prefix, target string) string {
	if prefix == "" || target == "" {
		return target
	}
	return prefix + target
}

// Download 把更新资产下载到 dir，返回已校验的文件路径；progress 收到 0–1 的比例。
func (m *Manager) Download(ctx context.Context, release *Release, dir string, progress func(float32)) (string, error) {
	if release == nil {
		return "", errors.New("没有可下载的更新")
	}
	if strings.TrimSpace(dir) == "" {
		return "", errors.New("更新缓存目录为空")
	}
	path, err := m.client.Download(ctx, release.Asset, dir, func(done, total int64) {
		if progress != nil && total > 0 {
			progress(float32(done) / float32(total))
		}
	})
	if err != nil {
		return "", fmt.Errorf("下载更新失败：%w", err)
	}
	return path, nil
}

// Install 启动安装程序；quit 在替换开始前被调用，应用应据此退出事件循环。
//
// 各平台的实现不同：Windows 的 NSIS 安装包要求管理员权限，直接交给安装包自己提权；
// 其余平台沿用 viva 的原地替换。
func Install(release *Release, artifact string, quit func()) error {
	if release == nil {
		return errors.New("没有可安装的更新")
	}
	if err := installPlatform(release, artifact, quit); err != nil {
		return fmt.Errorf("安装更新失败：%w", err)
	}
	return nil
}

// feed 是 latest.json 的结构；比 viva 的 Feed 多两个发布说明字段。
type feed struct {
	Schema  int       `json:"schema"`
	App     string    `json:"app"`
	Channel string    `json:"channel"`
	Expires time.Time `json:"expires,omitzero"`
	Latest  release   `json:"latest"`
}

type release struct {
	Version       string             `json:"version"`
	Date          time.Time          `json:"date"`
	NotesURL      string             `json:"notes_url"`
	Description   string             `json:"description"`
	DescriptionEN string             `json:"description_en"`
	MinOS         map[string]string  `json:"min_os"`
	Assets        []vivaupdate.Asset `json:"assets"`
}

// validate 检查 feed 是否属于本应用与本通道。
func (f feed) validate(channel string) error {
	if f.Schema != vivaupdate.SchemaVersion {
		return fmt.Errorf("%w: schema 是 %d，期望 %d", ErrFeed, f.Schema, vivaupdate.SchemaVersion)
	}
	if f.App != AppID {
		return fmt.Errorf("%w: feed 属于 %q，不是 %q", ErrFeed, f.App, AppID)
	}
	if f.Channel != channel {
		return fmt.Errorf("%w: feed 通道是 %q，当前是 %q", ErrFeed, f.Channel, channel)
	}
	if len(f.Latest.Assets) == 0 {
		return fmt.Errorf("%w: 没有可下载的资产", ErrFeed)
	}
	if !f.Expires.IsZero() && !time.Now().Before(f.Expires) {
		return fmt.Errorf("%w: feed 已于 %s 过期", ErrFeed, f.Expires.UTC().Format(time.RFC3339))
	}
	return nil
}

// toFeed 转成 viva 的 Feed，借用它的平台资产挑选规则。
func (f feed) toFeed() vivaupdate.Feed {
	return vivaupdate.Feed{
		Schema:  f.Schema,
		App:     f.App,
		Channel: f.Channel,
		Expires: f.Expires,
		Latest: vivaupdate.Release{
			Version:  f.Latest.Version,
			Date:     f.Latest.Date,
			NotesURL: f.Latest.NotesURL,
			MinOS:    f.Latest.MinOS,
			Assets:   f.Latest.Assets,
		},
	}
}

// get 读取一个 HTTPS 文档，超过 limit 字节直接拒绝。
func (m *Manager) get(ctx context.Context, rawURL string, limit int64) ([]byte, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, fmt.Errorf("更新请求无效: %w", err)
	}
	request.Header.Set("User-Agent", "devbox-update/1")
	response, err := m.httpClient.Do(request)
	if err != nil {
		return nil, fmt.Errorf("拉取更新信息失败：%w", err)
	}
	defer response.Body.Close()
	if response.Request != nil && response.Request.URL != nil && response.Request.URL.Scheme != "https" {
		return nil, errors.New("更新地址被重定向到非 HTTPS 地址")
	}
	if response.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("拉取 %s 失败：%s", rawURL, response.Status)
	}
	body, err := io.ReadAll(io.LimitReader(response.Body, limit+1))
	if err != nil {
		return nil, fmt.Errorf("读取更新信息失败：%w", err)
	}
	if int64(len(body)) > limit {
		return nil, fmt.Errorf("%w: 更新信息超过 %d 字节", ErrFeed, limit)
	}
	return body, nil
}

func decodeSignature(text []byte) ([]byte, error) {
	encoded := strings.TrimSpace(string(text))
	if encoded == "" {
		return nil, fmt.Errorf("%w: 签名为空", ErrSignature)
	}
	signature, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		signature, err = base64.RawStdEncoding.DecodeString(encoded)
	}
	if err != nil {
		return nil, fmt.Errorf("%w: 签名不是 base64", ErrSignature)
	}
	if len(signature) != ed25519.SignatureSize {
		return nil, fmt.Errorf("%w: 签名是 %d 字节，期望 %d", ErrSignature, len(signature), ed25519.SignatureSize)
	}
	return signature, nil
}

func verifyAny(keys []ed25519.PublicKey, body, signature []byte) bool {
	for _, key := range keys {
		if ed25519.Verify(key, body, signature) {
			return true
		}
	}
	return false
}
