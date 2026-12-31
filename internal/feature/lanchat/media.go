package lanchat

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/vivaui/viva/ui"
	"github.com/vivaui/viva/ui/video"

	"github.com/xucux/devbox/internal/kit"
	"github.com/xucux/devbox/internal/platform"
)

// mediaKind 是聊天文件消息里可点击播放的媒体类别。
type mediaKind uint8

const (
	mediaNone mediaKind = iota
	mediaVideo
	mediaAudio
)

// 测试钩子：默认走 Viva 的 ui/video 与系统默认程序。
var (
	openMediaPlayer     = video.Open
	openMediaExternally = platform.OpenPath
)

// mediaKindForName 按扩展名判断文件能否在聊天里点击播放：mp4 / flv 视频，mp3 音频。
func mediaKindForName(name string) mediaKind {
	switch strings.ToLower(filepath.Ext(strings.TrimSpace(name))) {
	case ".mp4", ".flv":
		return mediaVideo
	case ".mp3":
		return mediaAudio
	}
	return mediaNone
}

// mediaKindForMessage 返回消息对应文件的媒体类别；非文件消息（含图片）返回 mediaNone。
func mediaKindForMessage(msg Message) mediaKind {
	if msg.Kind != MsgKindFile || msg.File == nil || msg.Revoked {
		return mediaNone
	}
	if kind := mediaKindForName(msg.File.Name); kind != mediaNone {
		return kind
	}
	// 旧消息可能只有 LocalPath 带扩展名。
	return mediaKindForName(msg.File.LocalPath)
}

// mediaPrefersExternal 报告该文件是否应直接交给系统默认播放器。
//
// Windows 的 Media Foundation 与 macOS 的 AVFoundation 都没有 FLV 解复用器，
// 内置播放器必然失败；Linux 的 GStreamer（装了 good plugins）可以内置播放，先试内置。
func mediaPrefersExternal(path string) bool {
	if !strings.EqualFold(filepath.Ext(path), ".flv") {
		return false
	}
	return runtime.GOOS == "windows" || runtime.GOOS == "darwin"
}

func mediaFileExists(path string) bool {
	info, err := os.Stat(path)
	return err == nil && !info.IsDir()
}

// openMediaMessage 是点击媒体文件卡片的入口：本地已有文件就播放，未下载先接收再自动播放。
func (f *Feature) openMediaMessage(msg Message) {
	kind := mediaKindForMessage(msg)
	if kind == mediaNone || msg.File == nil {
		return
	}
	own := msg.From == f.ident.NodeID
	if !own && msg.File.State != FileStateDone {
		// 文件还在对方那里：点卡片即开始接收，落盘校验完成后再打开播放器。
		f.mediaAutoOpen = msg.ID
		if !f.startReceiving(msg) {
			f.mediaAutoOpen = ""
			return
		}
		f.toastMessage(f.deps.I18n.T("lanchat.media.receiving"), ui.ToastInfo)
		f.invalidate()
		return
	}
	path := strings.TrimSpace(msg.File.LocalPath)
	if path == "" || !mediaFileExists(path) {
		f.toastError(f.deps.I18n.T("lanchat.media.missing"))
		f.invalidate()
		return
	}
	if kind == mediaVideo && mediaPrefersExternal(path) {
		f.launchExternalMedia(path)
		return
	}
	player, err := openMediaPlayer(path)
	if err != nil || player == nil {
		// 没有可用的系统媒体框架或解码器打不开：退回系统默认播放器。
		f.launchExternalMedia(path)
		return
	}
	f.closeMedia()
	player.Fit(video.Contain)
	player.SetLoop(false)
	player.SetMuted(false)
	player.SetVolume(1)
	f.mediaPlayer = player
	f.mediaKind = kind
	f.mediaMsg = msg
	f.mediaMuted = false
	f.mediaSeek = ui.SliderState{}
	f.mediaOpen = true
	player.Play()
	f.invalidate()
}

// launchExternalMedia 在后台线程用系统默认播放器打开文件：ShellExecute 可能泵消息，
// 不能在绘制帧/窗口线程里同步调用。
func (f *Feature) launchExternalMedia(path string) {
	go func() {
		if err := openMediaExternally(path); err != nil {
			f.post(func() {
				f.toastError(f.deps.I18n.Tf("lanchat.media.openFailed", "err", err.Error()))
				f.invalidate()
			})
		}
	}()
}

// closeMedia 关闭播放器并清空弹窗状态；可重复调用。
func (f *Feature) closeMedia() {
	if f.mediaPlayer != nil {
		_ = f.mediaPlayer.Close()
		f.mediaPlayer = nil
	}
	f.mediaOpen = false
	f.mediaMsg = Message{}
	f.mediaKind = mediaNone
	f.mediaMuted = false
	f.mediaSeek = ui.SliderState{}
}

// openCurrentMediaExternally 用系统默认播放器重新打开当前弹窗对应的文件。
func (f *Feature) openCurrentMediaExternally() {
	path := ""
	if f.mediaMsg.File != nil {
		path = strings.TrimSpace(f.mediaMsg.File.LocalPath)
	}
	if path == "" || !mediaFileExists(path) {
		f.toastError(f.deps.I18n.T("lanchat.media.missing"))
		f.invalidate()
		return
	}
	f.closeMedia()
	f.launchExternalMedia(path)
	f.invalidate()
}

func (f *Feature) mediaFileName() string {
	if f.mediaMsg.File != nil {
		if name := strings.TrimSpace(f.mediaMsg.File.Name); name != "" {
			return name
		}
	}
	return "media"
}

func (f *Feature) mediaMetaText() string {
	if f.mediaMsg.File == nil {
		return ""
	}
	meta := humanFileSize(f.mediaMsg.File.Size)
	if f.mediaMsg.File.MIME != "" {
		meta += " · " + f.mediaMsg.File.MIME
	}
	return meta
}

// mediaLoading 报告播放器是否还没拿到时长（仍在加载）。
func (f *Feature) mediaLoading() bool {
	p := f.mediaPlayer
	if p == nil || p.Err() != nil {
		return false
	}
	return p.Duration() <= 0 && p.Position() <= 0 && p.State() != video.Ended
}

// mediaDialog 是媒体播放弹窗，由页面最后声明，叠在聊天界面之上。
func (f *Feature) mediaDialog(c ui.C) {
	if !f.mediaOpen {
		return
	}
	i18n := f.deps.I18n
	errText := ""
	if f.mediaPlayer != nil {
		if err := f.mediaPlayer.Err(); err != nil {
			errText = err.Error()
		}
	}
	bounds := c.Bounds()
	width := min(float32(760), bounds.Width-120)
	height := min(float32(560), bounds.Height-150)
	width = max(width, 360)
	height = max(height, 280)
	ui.Modal(c, &f.mediaOpen, i18n.T("lanchat.media.title"), ui.ModalSpec{Width: width, Height: height},
		func() {
			ui.Column(c).Fill().Gap(10).Children(func() {
				switch {
				case errText != "":
					f.mediaFailureView(c, errText)
				case f.mediaKind == mediaVideo:
					f.mediaVideoStage(c)
				default:
					f.mediaAudioStage(c)
				}
				if errText == "" {
					f.mediaControls(c)
				}
			})
		},
		func() {
			if ui.Button(c, i18n.T("lanchat.media.openExternal")).Ghost().Clicked() {
				f.openCurrentMediaExternally()
			}
			if ui.Button(c, i18n.T("common.close")).Clicked() {
				f.mediaOpen = false
			}
		})
	if !f.mediaOpen {
		f.closeMedia()
		return
	}
	// 播放中进度/时间要持续刷新：音频没有画面帧唤醒窗口，视频也按 8Hz 更新读数。
	if p := f.mediaPlayer; p != nil && errText == "" && p.Playing() {
		if canvas := c.Canvas(); canvas != nil && canvas.HasClock() {
			canvas.RequestFrameIn(120 * time.Millisecond)
		}
	}
}

// mediaFailureView 是内置播放器加载/解码失败时的提示。
func (f *Feature) mediaFailureView(c ui.C, errText string) {
	i18n := f.deps.I18n
	theme := c.Theme()
	ui.Column(c).Fill().Items(ui.Center).Justify(ui.Center).Gap(8).Children(func() {
		ui.Icon(c, kit.IconInfo).Size(28, 28).Color(theme.MutedForeground)
		ui.Text(c, i18n.T("lanchat.media.playFailed")).FontSize(13).Bold()
		ui.Wrap(c, errText).FontSize(11).Muted().MaxWidthPercent(90).OverflowWrap(ui.OverflowWrapAnywhere)
		ui.Text(c, i18n.T("lanchat.media.fallbackHint")).FontSize(11).Muted()
	})
}

// mediaVideoStage 是视频画面区：按 Contain 等比缩放，未出首帧时显示加载中。
func (f *Feature) mediaVideoStage(c ui.C) {
	p := f.mediaPlayer
	if p == nil {
		return
	}
	theme := c.Theme()
	ui.Column(c).Grow(1).FillWidth().Radius(8).Background(theme.Secondary).Children(func() {
		ui.Stack(c).Fill().Children(func() {
			video.View(c, f.mediaFileName(), p).Fill()
			if f.mediaLoading() {
				ui.Column(c).Absolute().Inset(0).Items(ui.Center).Justify(ui.Center).Children(func() {
					ui.Text(c, f.deps.I18n.T("lanchat.media.loading")).FontSize(12).Muted()
				})
			}
		})
	})
}

// mediaAudioStage 是音频（mp3）的居中卡片：音符 + 文件名 + 大小/类型。
func (f *Feature) mediaAudioStage(c ui.C) {
	i18n := f.deps.I18n
	theme := c.Theme()
	ui.Column(c).Grow(1).FillWidth().Items(ui.Center).Justify(ui.Center).Gap(10).Children(func() {
		ui.Column(c).Size(96, 96).Radius(20).Background(theme.Secondary).Items(ui.Center).Justify(ui.Center).Children(func() {
			ui.Icon(c, kit.IconActionMusic).Size(42, 42).Color(kit.EnsureContrast(theme.Primary, 4.5, theme.Secondary))
		})
		ui.Text(c, f.mediaFileName()).FontSize(14).Bold().MaxWidthPercent(86).Ellipsis().EllipsisTooltip(true)
		if meta := f.mediaMetaText(); meta != "" {
			ui.Text(c, meta).FontSize(11).Muted()
		}
		if f.mediaLoading() {
			ui.Text(c, i18n.T("lanchat.media.loading")).FontSize(11).Muted()
		}
	})
}

// mediaControls 是视频/音频共用的控制条：播放暂停 + 进度条 + 当前/总时长 + 静音。
func (f *Feature) mediaControls(c ui.C) {
	i18n := f.deps.I18n
	p := f.mediaPlayer
	if p == nil {
		return
	}
	ui.Row(c).FillWidth().Items(ui.Center).Gap(10).Children(func() {
		playing := p.Playing()
		playLabel := i18n.T("lanchat.media.play")
		playIcon := kit.IconActionPlay
		if playing {
			playLabel = i18n.T("lanchat.media.pause")
			playIcon = kit.IconActionPause
		}
		if ui.Button(c, playLabel).Icon(playIcon).Ghost().Small().IconOnly().Tooltip(playLabel).Clicked() {
			if playing {
				p.Pause()
			} else {
				p.Play()
			}
			f.invalidate()
		}
		duration := p.Duration()
		pos := p.Position()
		if duration > 0 {
			seconds := float32(duration.Seconds())
			if !f.mediaSeek.Dragging() {
				f.mediaSeek.Value = min(max(float32(pos.Seconds()), 0), seconds)
			}
			if ui.Slider(c, &f.mediaSeek).Range(0, seconds).Grow(1).Label(i18n.T("lanchat.media.progress")).Changed() {
				p.Seek(time.Duration(float64(f.mediaSeek.Value) * float64(time.Second)))
				f.invalidate()
			}
			if f.mediaSeek.Dragging() {
				pos = time.Duration(float64(f.mediaSeek.Value) * float64(time.Second))
			}
		} else {
			// 时长未知（加载中）：放一条禁用的空轨道占位，避免控制条跳动。
			ui.Slider(c, &f.mediaSeek).Range(0, 1).Grow(1).Disabled(true).Label(i18n.T("lanchat.media.progress"))
		}
		ui.Text(c, mediaTimeText(pos, duration)).FontSize(11).Muted().Shrink(0)
		muteLabel := i18n.T("lanchat.media.mute")
		muteIcon := kit.IconActionVolume
		if f.mediaMuted {
			muteLabel = i18n.T("lanchat.media.unmute")
			muteIcon = kit.IconActionMute
		}
		if ui.Button(c, muteLabel).Icon(muteIcon).Ghost().Small().IconOnly().Tooltip(muteLabel).Clicked() {
			f.mediaMuted = !f.mediaMuted
			p.SetMuted(f.mediaMuted)
			f.invalidate()
		}
	})
}

// mediaClock 把时长格式化成 m:ss（超过一小时 h:mm:ss）。
func mediaClock(d time.Duration) string {
	if d < 0 {
		d = 0
	}
	total := int(d / time.Second)
	if total >= 3600 {
		return fmt.Sprintf("%d:%02d:%02d", total/3600, total%3600/60, total%60)
	}
	return fmt.Sprintf("%d:%02d", total/60, total%60)
}

func mediaTimeText(pos, duration time.Duration) string {
	return mediaClock(pos) + " / " + mediaClock(duration)
}
