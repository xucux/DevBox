package lanchat

import (
	"strings"
	"time"
)

// gameChatLimit 是单局游戏聊天的内存上限；超出丢最旧，不落库。
const gameChatLimit = 200

// gameChatMaxRunes 是单条游戏聊天文本的长度上限（按 rune 计）。
const gameChatMaxRunes = 200

// gameChatLine 是游戏聊天面板里的一条消息；Self 表示本机发出。
type gameChatLine struct {
	From string
	Nick string
	Text string
	Self bool
	TS   int64
}

// HandleGameChat 收到牌局内的伴生聊天。
//
// 只在消息属于当前活跃牌局时收下；对端瞬断导致发送失败不重试——
// 游戏聊天定位为轻量伴生通道，主聊天通道仍可兜底。
func (f *Feature) HandleGameChat(fromNode string, msg gameChatMsg) {
	text := truncateGameChat(msg.Text)
	if msg.GameID == "" || text == "" || msg.From != fromNode {
		return
	}
	f.gameMu.Lock()
	if !f.gameChatActiveLocked(msg.GameID) {
		f.gameMu.Unlock()
		return
	}
	f.appendGameChatLocked(msg.GameID, gameChatLine{
		From: msg.From,
		Nick: msg.FromNick,
		Text: text,
		TS:   msg.TS,
	})
	f.gameMu.Unlock()
	// 不在底部（翻历史）或聊天栏折叠时，把新消息计入未读提示；窗口线程读取
	// gameChatList 与折叠状态，所以放到 post 回调里判断。
	f.post(func() {
		if f.gameChatCollapsed || !f.gameChatList.AtEnd() {
			f.gameChatUnread++
		}
		f.invalidate()
	})
}

// sendGameChat 发送一条游戏聊天：先记进本机日志，再直发给另外两家。
func (f *Feature) sendGameChat(text string) {
	text = truncateGameChat(text)
	if text == "" {
		return
	}
	self := f.ident.NodeID
	nick := f.displayNick()

	f.gameMu.Lock()
	gameID, players := f.gameChatTargetLocked()
	if gameID == "" {
		f.gameMu.Unlock()
		return
	}
	f.appendGameChatLocked(gameID, gameChatLine{
		From: self,
		Nick: nick,
		Text: text,
		Self: true,
		TS:   time.Now().Unix(),
	})
	f.gameChatInput = ""
	f.gameMu.Unlock()

	if engine := f.currentEngine(); engine != nil {
		msg := gameChatMsg{GameID: gameID, From: self, FromNick: nick, Text: text, TS: time.Now().Unix()}
		for _, player := range players {
			if player != self {
				engine.SendGameChat(player, msg)
			}
		}
	}
	// 自己发消息视为「去最新」：关闭表情浮层、清未读并回到底部。
	f.gameEmojiOpen = false
	f.gameChatUnread = 0
	f.gameChatList.ScrollToEnd()
	f.invalidate()
}

// gameChatTargetLocked 返回当前活跃牌局的 ID 与玩家列表；没有牌局时 ID 为空。
// 调用方必须持有 gameMu。
func (f *Feature) gameChatTargetLocked() (string, []string) {
	if f.hostGame != nil {
		return f.hostGame.ID(), f.hostGame.Players()
	}
	if f.gameView != nil {
		return f.gameView.gameID(), f.gameView.playersList()
	}
	return "", nil
}

// gameChatActiveLocked 报告 gameID 是否为本机当前活跃牌局。调用方必须持有 gameMu。
func (f *Feature) gameChatActiveLocked(gameID string) bool {
	id, _ := f.gameChatTargetLocked()
	return id != "" && id == gameID
}

// appendGameChatLocked 追加一条日志；换局自动清空旧记录，超过上限丢最旧。
// 调用方必须持有 gameMu。
func (f *Feature) appendGameChatLocked(gameID string, line gameChatLine) {
	if f.gameChatGameID != gameID {
		f.gameChatGameID = gameID
		f.gameChatLog = nil
	}
	f.gameChatLog = append(f.gameChatLog, line)
	if len(f.gameChatLog) > gameChatLimit {
		f.gameChatLog = f.gameChatLog[len(f.gameChatLog)-gameChatLimit:]
	}
}

// gameChatLineAt 返回第 index 条日志的指针副本；越界返回 nil。调用方必须持有 gameMu。
func (f *Feature) gameChatLineAt(index int) *gameChatLine {
	if index < 0 || index >= len(f.gameChatLog) {
		return nil
	}
	line := f.gameChatLog[index]
	return &line
}

// truncateGameChat 清理输入：去首尾空白，超长按 rune 截断。
func truncateGameChat(text string) string {
	text = strings.TrimSpace(text)
	if text == "" {
		return ""
	}
	runes := []rune(text)
	if len(runes) > gameChatMaxRunes {
		return string(runes[:gameChatMaxRunes])
	}
	return text
}

// gameChatQuickPhrases 返回快捷短语，按当前语言取词。
func (f *Feature) gameChatQuickPhrases() []string {
	i18n := f.deps.I18n
	return []string{
		i18n.T("lanchat.game.chat.quick1"),
		i18n.T("lanchat.game.chat.quick2"),
		i18n.T("lanchat.game.chat.quick3"),
		i18n.T("lanchat.game.chat.quick4"),
	}
}
