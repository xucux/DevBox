package lanchat

import (
	"bytes"
	"errors"
	"image"
	"image/gif"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/vivaui/viva/gfx"
	"github.com/vivaui/viva/headless"
	"github.com/vivaui/viva/ui/video"
)

// mediaTestGIF 是一段两帧小动图，用来构造不依赖系统媒体框架的 *video.Player。
func mediaTestGIF(t *testing.T) []byte {
	t.Helper()
	palette := testGIFPalette()
	var buf bytes.Buffer
	err := gif.EncodeAll(&buf, &gif.GIF{
		Image: []*image.Paletted{
			testGIFFrame(image.Rect(0, 0, 4, 4), palette, 1),
			testGIFFrame(image.Rect(0, 0, 4, 4), palette, 2),
		},
		Delay:  []int{10, 10},
		Config: image.Config{ColorModel: palette, Width: 4, Height: 4},
	})
	if err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// fakeMediaPlayer 返回一个用 GIF 解码器驱动的播放器，避开对系统媒体框架/音频设备的依赖。
func fakeMediaPlayer(gifData []byte) func(string) (*video.Player, error) {
	return func(path string) (*video.Player, error) {
		d, err := video.NewGIFDecoder(gifData)
		if err != nil {
			return nil, err
		}
		return video.NewDecoder(d), nil
	}
}

// openMediaChatPage 起一个带一条文件消息的无头聊天页；返回的可执行路径指向真实存在的临时文件。
func openMediaChatPage(t *testing.T, name string) (*Feature, *headless.Session, string) {
	t.Helper()
	feature, session := openChatPage(t, "占位消息")
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, []byte("media-bytes"), 0o644); err != nil {
		t.Fatal(err)
	}
	msg := Message{
		ID: "mf-media", ConvID: feature.activeConv, From: "peer-node", FromNick: "小林",
		To: "self-node", Kind: MsgKindFile, TS: time.Now(), State: MsgStateReceive,
		File: &FileMeta{
			Name: name, Size: 11, MIME: mimeForPath(path),
			SHA256: "x", State: FileStateDone, LocalPath: path,
		},
	}
	if _, err := feature.chat.SaveMessage(msg, false); err != nil {
		t.Fatal(err)
	}
	feature.reloadChat()
	feature.msgList.ScrollToEnd()
	for i := 0; i < 2; i++ {
		if err := session.Frame(); err != nil {
			t.Fatal(err)
		}
	}
	return feature, session, path
}

// clickPlayCard 找到媒体卡片的可点击热点并点下去。
func clickPlayCard(t *testing.T, feature *Feature, session *headless.Session, name string) {
	t.Helper()
	label := feature.deps.I18n.Tf("lanchat.media.playFile", "name", name)
	for _, hit := range session.Snapshot().Hits {
		if hit.Role != gfx.RoleButton || hit.Label != label {
			continue
		}
		if err := session.Click(hit.Bounds.X+hit.Bounds.Width/2, hit.Bounds.Y+hit.Bounds.Height/2); err != nil {
			t.Fatal(err)
		}
		// 点击在下一帧开头处理，再多画一帧让弹窗内容落定。
		for i := 0; i < 2; i++ {
			if err := session.Frame(); err != nil {
				t.Fatal(err)
			}
		}
		return
	}
	t.Fatalf("没有找到媒体卡片的点击热点 %q", label)
}

func TestMediaKindForName(t *testing.T) {
	cases := []struct {
		name string
		want mediaKind
	}{
		{"clip.mp4", mediaVideo},
		{"CLIP.MP4", mediaVideo},
		{"stream.flv", mediaVideo},
		{"song.mp3", mediaAudio},
		{"Song.MP3", mediaAudio},
		{"photo.png", mediaNone},
		{"archive.zip", mediaNone},
		{"", mediaNone},
	}
	for _, tc := range cases {
		if got := mediaKindForName(tc.name); got != tc.want {
			t.Errorf("mediaKindForName(%q) = %v, want %v", tc.name, got, tc.want)
		}
	}
	// 非文件消息（图片）即使文件名带媒体扩展名也不走点击播放。
	if got := mediaKindForMessage(Message{Kind: MsgKindImage, File: &FileMeta{Name: "a.mp4"}}); got != mediaNone {
		t.Fatalf("image message kind = %v, want none", got)
	}
	if got := mediaKindForMessage(Message{Kind: MsgKindFile, File: &FileMeta{Name: "a.mp4"}}); got != mediaVideo {
		t.Fatalf("file message kind = %v, want video", got)
	}
}

func TestMediaPrefersExternal(t *testing.T) {
	want := runtime.GOOS == "windows" || runtime.GOOS == "darwin"
	if got := mediaPrefersExternal("a.flv"); got != want {
		t.Fatalf("mediaPrefersExternal(a.flv) = %v, want %v (goos=%s)", got, want, runtime.GOOS)
	}
	for _, name := range []string{"a.mp4", "a.mp3"} {
		if mediaPrefersExternal(name) {
			t.Fatalf("mediaPrefersExternal(%q) = true, want false", name)
		}
	}
}

func TestMediaClockText(t *testing.T) {
	if got := mediaClock(0); got != "0:00" {
		t.Fatalf("mediaClock(0) = %q", got)
	}
	if got := mediaClock(65 * time.Second); got != "1:05" {
		t.Fatalf("mediaClock(65s) = %q", got)
	}
	if got := mediaClock(3661 * time.Second); got != "1:01:01" {
		t.Fatalf("mediaClock(3661s) = %q", got)
	}
	if got := mediaTimeText(12*time.Second, 125*time.Second); got != "0:12 / 2:05" {
		t.Fatalf("mediaTimeText = %q", got)
	}
}

func TestMediaCardClickOpensPlayerDialog(t *testing.T) {
	for _, tc := range []struct {
		name string
		kind mediaKind
	}{
		{"clip.mp4", mediaVideo},
		{"song.mp3", mediaAudio},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var opened []string
			origPlayer, origExternal := openMediaPlayer, openMediaExternally
			t.Cleanup(func() { openMediaPlayer, openMediaExternally = origPlayer, origExternal })
			openMediaPlayer = func(path string) (*video.Player, error) {
				opened = append(opened, path)
				return fakeMediaPlayer(mediaTestGIF(t))(path)
			}
			openMediaExternally = func(path string) error {
				t.Errorf("不应走系统播放器，path=%q", path)
				return nil
			}

			feature, session, path := openMediaChatPage(t, tc.name)
			clickPlayCard(t, feature, session, tc.name)

			if len(opened) != 1 || opened[0] != path {
				t.Fatalf("openMediaPlayer 调用 = %v，想要 [%q]", opened, path)
			}
			if !feature.mediaOpen || feature.mediaKind != tc.kind {
				t.Fatalf("弹窗未打开或类别不对: open=%v kind=%v", feature.mediaOpen, feature.mediaKind)
			}
			if feature.mediaPlayer == nil || feature.mediaMsg.ID != "mf-media" {
				t.Fatalf("播放器/消息状态不对: player=%v msg=%q", feature.mediaPlayer, feature.mediaMsg.ID)
			}
			if !session.HasText(feature.mediaFileName()) {
				t.Fatal("弹窗里没有显示文件名")
			}
			// 播放/暂停按钮是弹窗里的可点击热点（标签随播放状态切换）。
			playLabel, pauseLabel := feature.deps.I18n.T("lanchat.media.play"), feature.deps.I18n.T("lanchat.media.pause")
			found := false
			for _, hit := range session.Snapshot().Hits {
				if hit.Role == gfx.RoleButton && (hit.Label == playLabel || hit.Label == pauseLabel) {
					found = true
					break
				}
			}
			if !found {
				t.Fatal("弹窗控制条没有播放/暂停按钮")
			}

			// Esc 关弹窗后应释放播放器并清空状态。
			if err := session.Driver().Key(gfx.KeyEscape, 0); err != nil {
				t.Fatal(err)
			}
			for i := 0; i < 2; i++ {
				if err := session.Frame(); err != nil {
					t.Fatal(err)
				}
			}
			if feature.mediaPlayer != nil || feature.mediaMsg.ID != "" {
				t.Fatalf("关弹窗后未清理: player=%v msg=%q", feature.mediaPlayer, feature.mediaMsg.ID)
			}
		})
	}
}

func TestMediaOpenFailureFallsBackToSystemPlayer(t *testing.T) {
	origPlayer, origExternal := openMediaPlayer, openMediaExternally
	t.Cleanup(func() { openMediaPlayer, openMediaExternally = origPlayer, origExternal })
	openMediaPlayer = func(path string) (*video.Player, error) {
		return nil, errors.New("no decoder")
	}
	external := make(chan string, 1)
	openMediaExternally = func(path string) error {
		external <- path
		return nil
	}

	feature, session, path := openMediaChatPage(t, "clip.mp4")
	clickPlayCard(t, feature, session, "clip.mp4")

	select {
	case got := <-external:
		if got != path {
			t.Fatalf("系统播放器打开 %q，想要 %q", got, path)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("内置播放器失败后没有回退到系统默认播放器")
	}
	if feature.mediaOpen {
		t.Fatal("内置播放器失败且已回退时不应再开空弹窗")
	}
}

func TestMediaMissingLocalFileDoesNotOpen(t *testing.T) {
	origPlayer, origExternal := openMediaPlayer, openMediaExternally
	t.Cleanup(func() { openMediaPlayer, openMediaExternally = origPlayer, origExternal })
	openMediaPlayer = func(path string) (*video.Player, error) {
		t.Errorf("文件不存在时不应尝试打开播放器: %q", path)
		return nil, errors.New("unexpected")
	}
	openMediaExternally = func(path string) error {
		t.Errorf("文件不存在时不应调用系统播放器: %q", path)
		return nil
	}

	feature, session, _ := openMediaChatPage(t, "song.mp3")
	// 把消息的本地路径改成一个不存在的文件。
	msg, ok, err := feature.chat.MessageByID("mf-media")
	if err != nil || !ok {
		t.Fatalf("读取消息失败: ok=%v err=%v", ok, err)
	}
	msg.File.LocalPath = filepath.Join(t.TempDir(), "gone.mp3")
	if err := feature.chat.UpdateMessage(msg); err != nil {
		t.Fatal(err)
	}
	feature.reloadChat()
	feature.msgList.ScrollToEnd()
	for i := 0; i < 2; i++ {
		if err := session.Frame(); err != nil {
			t.Fatal(err)
		}
	}
	clickPlayCard(t, feature, session, "song.mp3")
	time.Sleep(50 * time.Millisecond)
	if feature.mediaOpen {
		t.Fatal("本地文件缺失时不应打开播放弹窗")
	}
}
