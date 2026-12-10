package lanchat

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestMakeAvatarPNG(t *testing.T) {
	source := image.NewRGBA(image.Rect(0, 0, 400, 200))
	for y := 0; y < 200; y++ {
		for x := 0; x < 400; x++ {
			source.Set(x, y, color.RGBA{R: uint8(x % 255), G: uint8(y % 255), B: 128, A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, source); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "avatar.png")
	if err := os.WriteFile(path, buf.Bytes(), 0o644); err != nil {
		t.Fatal(err)
	}

	data, err := makeAvatarPNG(path)
	if err != nil {
		t.Fatal(err)
	}
	img, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	if bounds := img.Bounds(); bounds.Dx() != avatarSize || bounds.Dy() != avatarSize {
		t.Fatalf("avatar = %v, want %d×%d", bounds, avatarSize, avatarSize)
	}
	bitmap := avatarBitmap(data, 64)
	if bitmap == nil || bitmap.Width != 64 || bitmap.Height != 64 {
		t.Fatalf("bitmap = %+v", bitmap)
	}
}

func TestAnonymousDiscoveryMessage(t *testing.T) {
	identity, err := ensureIdentity(t.TempDir(), "anonymous-machine")
	if err != nil {
		t.Fatal(err)
	}
	cfg := DefaultConfig()
	cfg.Visibility = VisibilityAnonymous
	engine := NewEngine(EngineDeps{Identity: identity, Config: cfg})
	engine.mu.Lock()
	message := engine.discoveryMsgLocked(kindAnnounce)
	engine.mu.Unlock()
	if message.Nick != "" || !message.Anonymous {
		t.Fatalf("anonymous announce = %+v", message)
	}

	cfg.Visibility = VisibilityInvisible
	engine.mu.Lock()
	engine.cfg.Visibility = VisibilityInvisible
	engine.mu.Unlock()
	engine.mu.Lock()
	message = engine.discoveryMsgLocked(kindAnnounce)
	engine.mu.Unlock()
	if !message.Invisible {
		t.Fatalf("invisible announce = %+v", message)
	}
}

func TestAvatarSync(t *testing.T) {
	skipInCI(t, "头像拉取/更新依赖引擎间真实 TCP 同步时序")
	identityA, err := ensureIdentity(t.TempDir(), "avatar-machine-a")
	if err != nil {
		t.Fatal(err)
	}
	identityB, err := ensureIdentity(t.TempDir(), "avatar-machine-b")
	if err != nil {
		t.Fatal(err)
	}
	tcpA, udpA := freeTCPPort(t), freeUDPPort(t)
	tcpB, udpB := freeTCPPort(t), freeUDPPort(t)

	cfgA := DefaultConfig()
	cfgA.Enabled = true
	cfgA.TCPPort = tcpA
	cfgA.UDPPort = udpA
	cfgB := DefaultConfig()
	cfgB.Enabled = true
	cfgB.TCPPort = tcpB
	cfgB.UDPPort = udpB
	cfgB.ManualPeers = []string{fmt.Sprintf("127.0.0.1:%d", tcpA)}

	engineA := NewEngine(EngineDeps{
		Identity:       identityA,
		Config:         cfgA,
		LocalAvatar:    []byte("avatar-v1"),
		LocalAvatarVer: 1,
	})
	engineB := NewEngine(EngineDeps{Identity: identityB, Config: cfgB})
	defer engineA.Stop()
	defer engineB.Stop()
	if err := engineA.Start(); err != nil {
		t.Fatal(err)
	}
	if err := engineB.Start(); err != nil {
		t.Fatal(err)
	}

	if ok := waitFor(t, 10*time.Second, func() bool {
		_, data := engineB.Avatar(identityA.NodeID)
		return string(data) == "avatar-v1"
	}); !ok {
		t.Fatal("avatar was not fetched")
	}

	engineA.SetAvatar(2, []byte("avatar-v2"))
	if ok := waitFor(t, 10*time.Second, func() bool {
		version, data := engineB.Avatar(identityA.NodeID)
		return version == 2 && string(data) == "avatar-v2"
	}); !ok {
		version, data := engineB.Avatar(identityA.NodeID)
		t.Fatalf("avatar update not fetched: version=%d data=%q", version, data)
	}
}
