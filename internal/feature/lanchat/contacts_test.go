package lanchat

import (
	"fmt"
	"testing"
	"time"
)

func TestAliasNormalizedAndPersisted(t *testing.T) {
	cfg := Config{Aliases: map[string]string{
		"  peer-a  ": " 阿林 ",
		"":           "ignored",
		"peer-b":     "   ",
	}}
	cfg = cfg.WithDefaults()
	if len(cfg.Aliases) != 1 || cfg.Aliases["peer-a"] != "阿林" {
		t.Fatalf("aliases = %+v", cfg.Aliases)
	}

	root := t.TempDir()
	saved := DefaultConfig()
	saved.Aliases = cfg.Aliases
	if err := SaveConfig(root, saved); err != nil {
		t.Fatal(err)
	}
	loaded, err := LoadConfig(root)
	if err != nil {
		t.Fatal(err)
	}
	if loaded.Aliases["peer-a"] != "阿林" {
		t.Fatalf("loaded aliases = %+v", loaded.Aliases)
	}
}

func TestPeerLabelPrefersAlias(t *testing.T) {
	f := New(Deps{})
	f.cfg.Aliases = map[string]string{"p1": "阿林"}

	peer := PeerView{NodeID: "p1", Nick: "小林", IP: "192.168.1.23"}
	if got := f.peerLabel(peer); got != "阿林" {
		t.Fatalf("peerLabel = %q, want 阿林", got)
	}

	// 匿名节点也可以有本地备注。
	peer.Anonymous = true
	if got := f.peerLabel(peer); got != "阿林" {
		t.Fatalf("anonymous peerLabel = %q, want 阿林", got)
	}

	delete(f.cfg.Aliases, "p1")
	if got := f.peerLabel(peer); got != "192.168.1.23" {
		t.Fatalf("anonymous without alias = %q", got)
	}
}

func TestConvDisplayTitleUsesAlias(t *testing.T) {
	f := New(Deps{})
	f.ident.NodeID = "self"
	f.cfg.Aliases = map[string]string{"peer": "阿林"}

	conv := Conversation{
		ID:    DirectConvID("self", "peer"),
		Kind:  ConvKindDirect,
		Title: "小林",
	}
	if got := f.convDisplayTitle(conv); got != "阿林" {
		t.Fatalf("convDisplayTitle = %q, want 阿林", got)
	}
}

func TestSenderNameUsesAlias(t *testing.T) {
	f := New(Deps{})
	f.ident.NodeID = "self"
	f.cfg.Aliases = map[string]string{"peer": "阿林"}

	msg := Message{From: "peer", FromNick: "小林", Kind: MsgKindText}
	if got := f.senderName(msg); got != "阿林" {
		t.Fatalf("senderName = %q, want 阿林", got)
	}
}

func TestScanTargetsIncludesGlobalBroadcast(t *testing.T) {
	targets := scanTargets(DefaultUDPPort)
	if len(targets) == 0 {
		t.Fatal("scanTargets returned nothing")
	}
	want := fmt.Sprintf("255.255.255.255:%d", DefaultUDPPort)
	if targets[0].Broadcast != want {
		t.Fatalf("first target = %q, want %q", targets[0].Broadcast, want)
	}
}

func TestScanLogBounded(t *testing.T) {
	engine := NewEngine(EngineDeps{Identity: Identity{NodeID: "self"}, Config: DefaultConfig()})
	total := scanLogLimit + 20
	for i := 0; i < total; i++ {
		engine.recordScan(scanEventProbeSend, fmt.Sprintf("target-%d", i), "")
	}
	events := engine.ScanLog()
	if len(events) != scanLogLimit {
		t.Fatalf("scan log = %d, want %d", len(events), scanLogLimit)
	}
	if got := events[len(events)-1].Target; got != fmt.Sprintf("target-%d", total-1) {
		t.Fatalf("newest event = %q", got)
	}
}

func TestScanLogAnnounceRateLimited(t *testing.T) {
	engine := NewEngine(EngineDeps{Identity: Identity{NodeID: "self"}, Config: DefaultConfig()})
	engine.recordAnnounce("peer-a", "192.168.1.23", "小林")
	engine.recordAnnounce("peer-a", "192.168.1.23", "小林")
	if got := len(engine.ScanLog()); got != 1 {
		t.Fatalf("announce log = %d, want 1 (rate limited)", got)
	}

	engine.mu.Lock()
	engine.announceLogged["peer-a"] = time.Now().Add(-2 * scanAnnounceLogInterval)
	engine.mu.Unlock()
	engine.recordAnnounce("peer-a", "192.168.1.23", "小林")
	if got := len(engine.ScanLog()); got != 2 {
		t.Fatalf("announce log = %d, want 2 after the window", got)
	}
}

func TestPeerOnlineFromUDPOrTCP(t *testing.T) {
	engine := NewEngine(EngineDeps{Identity: Identity{NodeID: "self"}, Config: DefaultConfig()})
	engine.running = true
	engine.nodes["p"] = &peer{
		info:    PeerView{NodeID: "p", Nick: "peer"},
		udpSeen: time.Now(),
	}
	snap := engine.Snapshot()
	if len(snap.Peers) != 1 || !snap.Peers[0].Online {
		t.Fatalf("recent UDP peer should be online: %+v", snap.Peers)
	}

	engine.nodes["p"].udpSeen = time.Now().Add(-2 * peerOnlineWindow)
	if snap := engine.Snapshot(); snap.Peers[0].Online {
		t.Fatal("stale UDP peer should be offline")
	}

	engine.nodes["p"].info.Connected = true
	if snap := engine.Snapshot(); !snap.Peers[0].Online {
		t.Fatal("TCP-connected peer should be online")
	}
}
