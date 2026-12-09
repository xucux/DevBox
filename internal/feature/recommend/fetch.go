package recommend

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

// fetchResult 是一次远程更新的结果。
type fetchResult struct {
	Content     string
	ETag        string
	NotModified bool
}

// maxRecommendSize 是远程文档的大小上限，防止误配大文件把内存吃满。
const maxRecommendSize = 2 << 20

// fetchRecommend 拉取远端 Markdown；带 etag 且服务端返回 304 时不读正文。
func fetchRecommend(ctx context.Context, client *http.Client, url, etag string) (fetchResult, error) {
	url = strings.TrimSpace(url)
	if url == "" {
		return fetchResult{}, fmt.Errorf("推荐软件地址为空")
	}
	if client == nil {
		client = &http.Client{Timeout: 15 * time.Second}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return fetchResult{}, fmt.Errorf("构建请求失败: %w", err)
	}
	req.Header.Set("User-Agent", "DevBox/"+versionHint)
	if etag != "" {
		req.Header.Set("If-None-Match", etag)
	}
	resp, err := client.Do(req)
	if err != nil {
		return fetchResult{}, fmt.Errorf("网络不可用: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusNotModified {
		return fetchResult{ETag: etag, NotModified: true}, nil
	}
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return fetchResult{}, fmt.Errorf("远端返回 %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, maxRecommendSize+1))
	if err != nil {
		return fetchResult{}, fmt.Errorf("读取响应失败: %w", err)
	}
	if len(raw) > maxRecommendSize {
		return fetchResult{}, fmt.Errorf("远端文档超过 %d KB", maxRecommendSize/1024)
	}
	content := strings.TrimSpace(string(raw))
	if content == "" {
		return fetchResult{}, fmt.Errorf("远端文档为空")
	}
	return fetchResult{Content: content, ETag: resp.Header.Get("ETag")}, nil
}

// versionHint 只用于 User-Agent，避免暴露不必要的细节。
const versionHint = "1"
