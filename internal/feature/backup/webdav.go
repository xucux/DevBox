package backup

import (
	"context"
	"encoding/xml"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"path"
	"sort"
	"strconv"
	"strings"
	"time"
)

// Client 是最小 WebDAV 客户端：PROPFIND / MKCOL / PUT / GET。
//
// 只覆盖备份需要的子集；不引第三方 webdav 库（路线图 §7.6）。
type Client struct {
	BaseURL  string
	Username string
	Password string
	HTTP     *http.Client
}

// RemoteFile 是远程目录里的一个文件。
type RemoteFile struct {
	Name    string
	Size    int64
	ModTime time.Time
}

func (c *Client) client() *http.Client {
	if c.HTTP != nil {
		return c.HTTP
	}
	return &http.Client{Timeout: 60 * time.Second}
}

// urlFor 把基础地址与相对路径拼起来，保留基础地址自带的路径。
func (c *Client) urlFor(rel string) (string, error) {
	u, err := url.Parse(strings.TrimSpace(c.BaseURL))
	if err != nil {
		return "", fmt.Errorf("WebDAV 地址无效: %w", err)
	}
	if u.Scheme == "" || u.Host == "" {
		return "", fmt.Errorf("WebDAV 地址需要包含 http(s)://")
	}
	u.Path = path.Join(u.Path, rel)
	u.RawQuery = ""
	return u.String(), nil
}

func (c *Client) newRequest(ctx context.Context, method, rel string, body io.Reader) (*http.Request, error) {
	target, err := c.urlFor(rel)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, method, target, body)
	if err != nil {
		return nil, err
	}
	if c.Username != "" {
		req.SetBasicAuth(c.Username, c.Password)
	}
	return req, nil
}

// Mkcol 创建远程目录；已存在（405）视为成功。
func (c *Client) Mkcol(ctx context.Context, dir string) error {
	req, err := c.newRequest(ctx, "MKCOL", dir, nil)
	if err != nil {
		return err
	}
	resp, err := c.client().Do(req)
	if err != nil {
		return fmt.Errorf("创建远程目录失败: %w", err)
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusCreated, http.StatusOK, http.StatusMethodNotAllowed, http.StatusNoContent:
		return nil
	default:
		return responseError("创建远程目录", resp)
	}
}

// Upload 上传一个文件。
func (c *Client) Upload(ctx context.Context, rel string, body io.Reader, size int64) error {
	req, err := c.newRequest(ctx, http.MethodPut, rel, body)
	if err != nil {
		return err
	}
	req.ContentLength = size
	req.Header.Set("Content-Type", "application/zip")
	resp, err := c.client().Do(req)
	if err != nil {
		return fmt.Errorf("上传失败: %w", err)
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusOK, http.StatusCreated, http.StatusNoContent:
		return nil
	default:
		return responseError("上传", resp)
	}
}

// Download 下载一个文件到 w。
func (c *Client) Download(ctx context.Context, rel string, w io.Writer) error {
	req, err := c.newRequest(ctx, http.MethodGet, rel, nil)
	if err != nil {
		return err
	}
	resp, err := c.client().Do(req)
	if err != nil {
		return fmt.Errorf("下载失败: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return responseError("下载", resp)
	}
	_, err = io.Copy(w, resp.Body)
	return err
}

// List 列出目录下的文件；目录本身与子目录会被忽略。
func (c *Client) List(ctx context.Context, dir string) ([]RemoteFile, error) {
	body := `<?xml version="1.0"?>
<d:propfind xmlns:d="DAV:"><d:prop>
<d:displayname/><d:getcontentlength/><d:getlastmodified/><d:resourcetype/>
</d:prop></d:propfind>`
	req, err := c.newRequest(ctx, "PROPFIND", dir, strings.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Depth", "1")
	req.Header.Set("Content-Type", "application/xml")
	resp, err := c.client().Do(req)
	if err != nil {
		return nil, fmt.Errorf("读取远程目录失败: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusMultiStatus {
		return nil, responseError("读取远程目录", resp)
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return nil, err
	}
	var multi davMultistatus
	if err := xml.Unmarshal(raw, &multi); err != nil {
		return nil, fmt.Errorf("解析远程目录失败: %w", err)
	}

	out := make([]RemoteFile, 0, len(multi.Responses))
	for _, item := range multi.Responses {
		file, ok := item.file()
		if ok {
			out = append(out, file)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].ModTime.After(out[j].ModTime) })
	return out, nil
}

type davMultistatus struct {
	Responses []davResponse `xml:"response"`
}

type davResponse struct {
	Href      string        `xml:"href"`
	Propstats []davPropstat `xml:"propstat"`
}

type davPropstat struct {
	Prop davProp `xml:"prop"`
}

type davProp struct {
	DisplayName  string `xml:"displayname"`
	Length       string `xml:"getcontentlength"`
	LastModified string `xml:"getlastmodified"`
	ResourceType struct {
		Collections []struct{} `xml:"collection"`
	} `xml:"resourcetype"`
}

// file 从一条 PROPFIND 响应里取文件名、大小与时间；目录返回 ok=false。
func (d davResponse) file() (RemoteFile, bool) {
	if len(d.Propstats) == 0 {
		return RemoteFile{}, false
	}
	prop := d.Propstats[0].Prop
	if len(prop.ResourceType.Collections) > 0 {
		return RemoteFile{}, false
	}
	name := path.Base(strings.TrimSuffix(d.Href, "/"))
	if unescaped, err := url.PathUnescape(name); err == nil {
		name = unescaped
	}
	if name == "" || name == "." || name == "/" {
		return RemoteFile{}, false
	}
	size, _ := strconv.ParseInt(strings.TrimSpace(prop.Length), 10, 64)
	mod, _ := http.ParseTime(strings.TrimSpace(prop.LastModified))
	return RemoteFile{Name: name, Size: size, ModTime: mod}, true
}

func responseError(op string, resp *http.Response) error {
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
	msg := strings.TrimSpace(string(body))
	if msg == "" {
		msg = resp.Status
	}
	return fmt.Errorf("%s失败: %s", op, msg)
}
