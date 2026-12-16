package backup

import (
	"bytes"
	"context"
	"encoding/base64"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/xucux/devbox/internal/core"
)

func testPaths(t *testing.T) core.Paths {
	t.Helper()
	root := t.TempDir()
	p := core.Paths{
		Root:    root,
		Notes:   filepath.Join(root, "notes"),
		Cache:   filepath.Join(root, "cache"),
		Backups: filepath.Join(root, "backups"),
		Logs:    filepath.Join(root, "logs"),
	}
	for _, dir := range []string{p.Notes, p.Cache, p.Backups, p.Logs, filepath.Join(root, "manual")} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	write := func(rel, content string) {
		path := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("config.json", `{"version":1}`)
	write("notes/a.md", "# note")
	write("manual/git.json", `{}`)
	write("backups/env/x.json", `{}`)
	write("cache/recommend.md", "# rec")
	write("cache/recommend.meta.json", `{}`)
	write("data.db", "db")
	write("lanchat/config.json", `{"version":1}`)
	write("lanchat/lanchat.db", "chat")
	write("lanchat/identity.json", `{}`)
	write("logs/devbox.log", "log")
	write("cache/other.bin", "other")
	return p
}

func TestCollectFilesWhitelist(t *testing.T) {
	p := testPaths(t)
	files, err := collectFiles(p, false)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]bool{}
	for _, f := range files {
		got[f.Path] = true
	}
	for _, want := range []string{"config.json", "notes/a.md", "manual/git.json", "backups/env/x.json", "cache/recommend.md", "cache/recommend.meta.json"} {
		if !got[want] {
			t.Fatalf("missing %s in %#v", want, got)
		}
	}
	for _, banned := range []string{"data.db", "logs/devbox.log", "cache/other.bin", "lanchat/config.json", "lanchat/lanchat.db", "lanchat/identity.json"} {
		if got[banned] {
			t.Fatalf("%s should be excluded", banned)
		}
	}

	withClip, err := collectFiles(p, true)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, f := range withClip {
		if f.Path == "data.db" {
			found = true
		}
	}
	if !found {
		t.Fatal("data.db should be included when asked")
	}
}

func TestCreatePreviewExtract(t *testing.T) {
	p := testPaths(t)
	files, err := collectFiles(p, false)
	if err != nil {
		t.Fatal(err)
	}
	zipPath := filepath.Join(t.TempDir(), "backup.zip")
	manifest := Manifest{Version: 1, CreatedAt: time.Now(), Files: files}
	if err := CreateArchive(zipPath, manifest, p.Root); err != nil {
		t.Fatal(err)
	}

	read, err := ReadManifest(zipPath)
	if err != nil {
		t.Fatal(err)
	}
	if len(read.Files) != len(files) {
		t.Fatalf("manifest files = %d, want %d", len(read.Files), len(files))
	}

	// 把笔记改新：默认恢复应跳过它。
	note := filepath.Join(p.Notes, "a.md")
	if err := os.WriteFile(note, []byte("local edit"), 0o644); err != nil {
		t.Fatal(err)
	}
	future := time.Now().Add(time.Hour)
	if err := os.Chtimes(note, future, future); err != nil {
		t.Fatal(err)
	}
	preview, err := PreviewArchive(zipPath, p.Root)
	if err != nil {
		t.Fatal(err)
	}
	newer := false
	for _, item := range preview {
		if item.Path == "notes/a.md" && item.LocalNewer {
			newer = true
		}
	}
	if !newer {
		t.Fatal("preview should mark notes/a.md as locally newer")
	}

	restored, skipped, err := Extract(zipPath, p.Root, false)
	if err != nil {
		t.Fatal(err)
	}
	if restored == 0 || skipped != 1 {
		t.Fatalf("restore = %d skipped = %d", restored, skipped)
	}
	raw, _ := os.ReadFile(note)
	if string(raw) != "local edit" {
		t.Fatalf("newer local file was overwritten: %q", raw)
	}

	// 显式覆盖：笔记回到备份内容。
	restored, _, err = Extract(zipPath, p.Root, true)
	if err != nil {
		t.Fatal(err)
	}
	if restored == 0 {
		t.Fatal("expected files to be restored")
	}
	raw, _ = os.ReadFile(note)
	if string(raw) != "# note" {
		t.Fatalf("note = %q", raw)
	}

	if _, err := safeJoin(p.Root, "../evil"); err == nil {
		t.Fatal("path traversal should be rejected")
	}
}

func TestLocalBackupAndHistory(t *testing.T) {
	p := testPaths(t)
	dir := filepath.Join(p.Backups, "local")
	first, err := createLocalBackup(p, dir, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(first); err != nil {
		t.Fatalf("first local backup missing: %v", err)
	}

	if err := os.WriteFile(filepath.Join(p.Notes, "a.md"), []byte("# updated"), 0o644); err != nil {
		t.Fatal(err)
	}
	second, err := createLocalBackup(p, dir, false)
	if err != nil {
		t.Fatal(err)
	}
	if second == first {
		t.Fatal("second backup should not overwrite the first")
	}

	files, err := listLocalBackups(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != 2 {
		t.Fatalf("local backups = %d, want 2", len(files))
	}
	if files[0].Name != filepath.Base(second) {
		t.Fatalf("history not sorted by newest: %+v", files)
	}

	// 备份目录位于白名单目录内时，新包不能再包含旧备份 zip。
	manifest, err := ReadManifest(second)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range manifest.Files {
		if strings.HasPrefix(entry.Path, "backups/local/") || strings.HasSuffix(entry.Path, ".zip") {
			t.Fatalf("local backup leaked into archive: %s", entry.Path)
		}
	}
	foundNote := false
	for _, entry := range manifest.Files {
		if entry.Path == "notes/a.md" {
			foundNote = true
		}
	}
	if !foundNote {
		t.Fatal("notes/a.md missing from local backup")
	}

	preview, err := PreviewArchive(second, p.Root)
	if err != nil {
		t.Fatal(err)
	}
	if len(preview) == 0 {
		t.Fatal("preview should list files")
	}

	// 关闭本地预览不能删掉历史 zip。
	f := New(Deps{Paths: p})
	f.previewZip = second
	f.previewTemp = false
	f.closePreview()
	if _, err := os.Stat(second); err != nil {
		t.Fatalf("closing local preview deleted history zip: %v", err)
	}
	// 临时下载包关闭时要删。
	tmp := filepath.Join(t.TempDir(), "preview.zip")
	if err := os.WriteFile(tmp, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	f.previewZip = tmp
	f.previewTemp = true
	f.closePreview()
	if _, err := os.Stat(tmp); !os.IsNotExist(err) {
		t.Fatalf("temp preview zip should be removed, err=%v", err)
	}

	if got := localBackupDir(p, ""); got != filepath.Join(p.Root, "local-backups") {
		t.Fatalf("default local dir = %q", got)
	}
	if got := localExcludeDir(p, dir); got == "" {
		t.Fatal("local dir inside root should be excluded")
	}
	if got := localExcludeDir(p, t.TempDir()); got != "" {
		t.Fatalf("outside local dir should not be excluded, got %q", got)
	}
}

func TestWebDAVClient(t *testing.T) {
	stored := map[string][]byte{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth := r.Header.Get("Authorization")
		want := "Basic " + base64.StdEncoding.EncodeToString([]byte("u:p"))
		if auth != want {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		switch r.Method {
		case "MKCOL":
			w.WriteHeader(http.StatusCreated)
		case http.MethodPut:
			body, _ := io.ReadAll(r.Body)
			stored[strings.TrimPrefix(r.URL.Path, "/dav")] = body
			w.WriteHeader(http.StatusCreated)
		case http.MethodGet:
			body, ok := stored[strings.TrimPrefix(r.URL.Path, "/dav")]
			if !ok {
				w.WriteHeader(http.StatusNotFound)
				return
			}
			_, _ = w.Write(body)
		case "PROPFIND":
			w.WriteHeader(http.StatusMultiStatus)
			_, _ = fmt.Fprintf(w, `<?xml version="1.0"?>
<d:multistatus xmlns:d="DAV:">
  <d:response><d:href>/dav/DevBox/</d:href><d:propstat><d:prop><d:resourcetype><d:collection/></d:resourcetype></d:prop></d:propstat></d:response>
  <d:response><d:href>/dav/DevBox/devbox-1.zip</d:href><d:propstat><d:prop>
    <d:getcontentlength>1234</d:getcontentlength>
    <d:getlastmodified>%s</d:getlastmodified>
  </d:prop></d:propstat></d:response>
</d:multistatus>`, time.Now().UTC().Format(http.TimeFormat))
		default:
			w.WriteHeader(http.StatusMethodNotAllowed)
		}
	}))
	defer server.Close()

	client := &Client{BaseURL: server.URL + "/dav", Username: "u", Password: "p", HTTP: server.Client()}
	ctx := context.Background()
	if err := client.Mkcol(ctx, "/DevBox"); err != nil {
		t.Fatal(err)
	}
	if err := client.Upload(ctx, "/DevBox/devbox-1.zip", strings.NewReader("zipdata"), 7); err != nil {
		t.Fatal(err)
	}
	list, err := client.List(ctx, "/DevBox")
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 || list[0].Name != "devbox-1.zip" || list[0].Size != 1234 {
		t.Fatalf("list = %+v", list)
	}
	var buf bytes.Buffer
	if err := client.Download(ctx, "/DevBox/devbox-1.zip", &buf); err != nil {
		t.Fatal(err)
	}
	if buf.String() != "zipdata" {
		t.Fatalf("download = %q", buf.String())
	}
}

// 同修改时间的备份（同一秒连续创建）按名称里的同秒序号倒排：-2 新于 -1，-1 新于无后缀。
func TestListLocalBackupsTieBreaksSameSecondNames(t *testing.T) {
	dir := t.TempDir()
	when := time.Date(2026, 12, 16, 8, 7, 1, 0, time.UTC)
	names := []string{
		"devbox-20261216-080701.zip",
		"devbox-20261216-080701-2.zip",
		"devbox-20261216-080701-1.zip",
	}
	for _, name := range names {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte("zip"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(path, when, when); err != nil {
			t.Fatal(err)
		}
	}
	files, err := listLocalBackups(dir)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"devbox-20261216-080701-2.zip",
		"devbox-20261216-080701-1.zip",
		"devbox-20261216-080701.zip",
	}
	if len(files) != len(want) {
		t.Fatalf("备份数 = %d，想要 %d", len(files), len(want))
	}
	for i := range want {
		if files[i].Name != want[i] {
			t.Fatalf("第 %d 项 = %q，想要 %q（全部：%v）", i, files[i].Name, want[i], files)
		}
	}
}
