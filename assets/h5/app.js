const { createApp, ref, computed, onMounted, nextTick } = Vue;

const app = createApp({
  setup() {
    const session = ref(localStorage.getItem('devbox.session') || '');
    const pairToken = ref('');
    const pairCode = ref('');
    const pairName = ref(localStorage.getItem('devbox.phoneName') || '');
    const pairing = ref(false);
    const pairError = ref('');

    const conversations = ref([]);
    const activeId = ref(localStorage.getItem('devbox.conv') || '');
    const messages = ref([]);
    const text = ref('');
    const sending = ref(false);
    const sidebarOpen = ref(false);
    const messagesEl = ref(null);
    const toast = ref('');
    const viewer = ref({ url: '', title: '' });

    const health = ref(false);
    const wsState = ref('offline'); // online | connecting | offline
    let ws = null;
    let retry = 1000;
    let refetchTimer = 0;
    let toastTimer = 0;
    // 骰子翻滚起点：消息 ID → 本地毫秒时间戳（0 表示历史消息直接定格）。
    // 网页端刷新会整表替换消息，靠这张表保证同一条骰子不重播，也不会在刷新中丢失动画。
    const diceStarts = new Map();

    // 表情与表情包：清单从 /emoji、/sticker 静态路由拉取，标记解析规则与桌面端一致。
    const emojiOpen = ref(false);
    const emojiTab = ref('emoji'); // recent | char | emoji | sticker
    const emojiSub = ref('');
    const emojiList = ref([]);
    const stickerList = ref([]);
    const recentEmoji = ref(readRecent('devbox.recentEmoji'));
    const recentSticker = ref(readRecent('devbox.recentSticker'));
    let catalogLoading = false;
    const emojiMap = new Map();
    const stickerMap = new Map();
    // 颜文字与桌面端共用 assets/emoji/kaomoji.json：分区键对应下面的中文标签。
    const charGroups = ref([]);
    const charEmoteLabels = {
      freq: '常用', happy: '开心', sad: '难过', angry: '生气', surprise: '惊讶',
      helpless: '无奈', animal: '动物', action: '动作', other: '其他',
    };
    const categoryLabels = { face: '人脸', gesture: '手势', animal: '动物', blessing: '祝福', other: '其他' };

    function readRecent(key) {
      try {
        const raw = JSON.parse(localStorage.getItem(key) || '[]');
        return Array.isArray(raw) ? raw : [];
      } catch (_) {
        return [];
      }
    }

    function pushRecent(key, value, limit) {
      const list = key === 'emoji' ? recentEmoji : recentSticker;
      const next = [value, ...list.value.filter((item) => item !== value)].slice(0, limit);
      list.value = next;
      localStorage.setItem(key === 'emoji' ? 'devbox.recentEmoji' : 'devbox.recentSticker', JSON.stringify(next));
    }

    function buildCatalogMaps() {
      emojiMap.clear();
      stickerMap.clear();
      for (const item of emojiList.value) emojiMap.set(item.name, item);
      for (const item of stickerList.value) stickerMap.set(item.id, item);
    }

    async function loadCatalog() {
      if (catalogLoading || emojiList.value.length) return;
      catalogLoading = true;
      try {
        const [emojiRes, stickerRes, charRes] = await Promise.all([
          axios.get('/emoji/manifest.json', { timeout: 15000 }),
          axios.get('/sticker/manifest.json', { timeout: 15000 }),
          axios.get('/emoji/kaomoji.json', { timeout: 15000 }),
        ]);
        emojiList.value = (emojiRes.data && emojiRes.data.emojis) || [];
        stickerList.value = (stickerRes.data && stickerRes.data.stickers) || [];
        charGroups.value = (charRes.data && charRes.data.groups) || [];
        buildCatalogMaps();
      } catch (_) {
        showToast('表情资源加载失败');
      } finally {
        catalogLoading = false;
      }
    }

    function emojiSrc(item) {
      return '/emoji/' + item.file;
    }

    function stickerSrc(item) {
      return '/sticker/' + item.file;
    }

    // segments 与桌面端 parseSegments 同规则：未命中清单的方括号内容原样保留。
    function segments(raw) {
      const text = String(raw || '');
      if (!text.includes('[')) return [{ kind: 'text', text }];
      const chars = Array.from(text);
      const out = [];
      let buf = '';
      const flush = () => {
        if (buf) {
          out.push({ kind: 'text', text: buf });
          buf = '';
        }
      };
      for (let i = 0; i < chars.length; ) {
        if (chars[i] !== '[') {
          buf += chars[i];
          i++;
          continue;
        }
        let end = -1;
        for (let j = i + 1; j < chars.length && j <= i + 24; j++) {
          if (chars[j] === ']') {
            end = j;
            break;
          }
        }
        if (end < 0) {
          buf += chars[i];
          i++;
          continue;
        }
        const inner = chars.slice(i + 1, end).join('');
        if (inner.startsWith('贴图:') && stickerMap.has(inner.slice(3))) {
          const item = stickerMap.get(inner.slice(3));
          flush();
          out.push({ kind: 'sticker', id: item.id, src: stickerSrc(item) });
          i = end + 1;
          continue;
        }
        if (emojiMap.has(inner)) {
          const item = emojiMap.get(inner);
          flush();
          out.push({ kind: 'emoji', name: item.name, src: emojiSrc(item) });
          i = end + 1;
          continue;
        }
        buf += chars[i];
        i++;
      }
      flush();
      return out;
    }

    const subTabs = computed(() => {
      if (emojiTab.value === 'char') return charGroups.value.map((group) => group.key);
      if (emojiTab.value === 'emoji') return [...new Set(emojiList.value.map((item) => item.category))];
      if (emojiTab.value === 'sticker') return [...new Set(stickerList.value.map((item) => item.pack))];
      return [];
    });
    const currentSub = computed(() => {
      if (subTabs.value.includes(emojiSub.value)) return emojiSub.value;
      return subTabs.value[0] || '';
    });
    const visibleEmojis = computed(() => {
      if (emojiTab.value === 'recent') return recentEmoji.value.map((name) => emojiMap.get(name)).filter(Boolean);
      return emojiList.value.filter((item) => item.category === currentSub.value);
    });
    const visibleChars = computed(() => {
      const group = charGroups.value.find((item) => item.key === currentSub.value);
      return group ? group.items : [];
    });
    const visibleStickers = computed(() => {
      if (emojiTab.value === 'recent') return recentSticker.value.map((id) => stickerMap.get(id)).filter(Boolean);
      return stickerList.value.filter((item) => item.pack === currentSub.value);
    });
    const panelEmpty = computed(() => {
      if (emojiTab.value === 'char') return !visibleChars.value.length;
      if (emojiTab.value === 'emoji' || emojiTab.value === 'recent') return !visibleEmojis.value.length;
      return !visibleStickers.value.length;
    });

    function subLabel(sub) {
      if (emojiTab.value === 'char') return charEmoteLabels[sub] || sub;
      if (emojiTab.value === 'sticker') return sub.toUpperCase();
      return categoryLabels[sub] || sub;
    }

    function toggleEmojiPanel() {
      emojiOpen.value = !emojiOpen.value;
      if (emojiOpen.value) loadCatalog();
    }

    function pickEmoji(name) {
      text.value += '[' + name + ']';
      pushRecent('emoji', name, 24);
    }

    function pickChar(value) {
      text.value += value;
    }

    async function sendSticker(id) {
      if (!activeId.value || sending.value) return;
      emojiOpen.value = false;
      pushRecent('sticker', id, 12);
      sending.value = true;
      try {
        await http.post('/api/send', { conv: activeId.value, text: '[贴图:' + id + ']' });
        await loadMessages(true);
        await loadConversations();
      } catch (error) {
        showToast(error.response ? String(error.response.data) : '发送失败');
      } finally {
        sending.value = false;
      }
    }

    const http = axios.create({ timeout: 20000 });
    http.interceptors.request.use((config) => {
      if (session.value) {
        config.headers.Authorization = 'Bearer ' + session.value;
      }
      return config;
    });
    http.interceptors.response.use(
      (response) => response,
      (error) => {
        if (error.response && error.response.status === 401) {
          logout();
        }
        return Promise.reject(error);
      }
    );

    const activeConv = computed(() => conversations.value.find((item) => item.id === activeId.value));
    const connectionClass = computed(() => {
      if (wsState.value === 'online') return 'online';
      if (health.value) return 'connecting';
      return 'offline';
    });
    const statusText = computed(() => {
      if (wsState.value === 'online') return '服务器已连接';
      if (wsState.value === 'connecting') return '连接中…';
      return health.value ? '正在重连…' : '服务器已断开';
    });
    const healthText = computed(() => (health.value ? '电脑服务在线' : '找不到电脑服务'));

    function showToast(message) {
      toast.value = message;
      clearTimeout(toastTimer);
      toastTimer = setTimeout(() => (toast.value = ''), 3200);
    }

    // ---------- 复制 ----------
    // 局域网是 http:// 开头，不是安全上下文：安卓 Chrome 里 navigator.clipboard 常常
    // 是 undefined，iOS 又要求必须在用户手势里同步执行。所以先试 Clipboard API，
    // 失败（或不存在）再退回 textarea + execCommand 这条老路。
    function legacyCopy(text) {
      try {
        const area = document.createElement('textarea');
        area.value = text;
        area.setAttribute('readonly', 'readonly');
        area.style.position = 'fixed';
        area.style.top = '-1000px';
        area.style.left = '0';
        area.style.opacity = '0';
        document.body.appendChild(area);
        area.select();
        area.setSelectionRange(0, text.length);
        const ok = document.execCommand('copy');
        document.body.removeChild(area);
        return ok;
      } catch (_) {
        return false;
      }
    }

    function copyText(value, okText) {
      const text = String(value == null ? '' : value);
      if (!text) return;
      const done = (ok) => showToast(ok ? okText || '已复制' : '复制失败，请长按文字选择后复制');
      if (navigator.clipboard && window.isSecureContext) {
        navigator.clipboard.writeText(text).then(
          () => done(true),
          () => done(legacyCopy(text))
        );
        return;
      }
      done(legacyCopy(text));
    }

    // knownKind 与桌面端 knownMsgKind 对齐：未知类型不渲染载荷，只提示升级。
    function knownKind(kind) {
      return ['text', 'note', 'file', 'image', 'dice'].includes(kind);
    }

    // plainText 与桌面端 copyMessage 一致：文本消息取原文（含表情标记），
    // 文件/图片消息退化成「类型 + 名称」，未知类型提示升级。
    function plainText(msg) {
      if (msg.kind === 'system') return msg.text || '';
      if (msg.revoked) return '消息已撤回';
      if (msg.kind === 'dice') return '骰子 ' + (msg.text || '') + ' 点';
      if (msg.file) {
        const name = msg.file.name || '文件';
        if (msg.kind === 'image') return '[图片] ' + name;
        const size = humanSize(msg.file.size);
        return '[文件] ' + name + (size ? ' (' + size + ')' : '');
      }
      if (!knownKind(msg.kind)) return '您的版本过低，请升级版本后查看该消息';
      return msg.text || '';
    }

    function copyMessage(msg) {
      copyText(plainText(msg), '已复制这条消息');
    }

    // copyAllMessages 把当前会话拼成「[时间] 昵称：内容」的纯文本，首行带会话名。
    function copyAllMessages() {
      if (!messages.value.length) {
        showToast('还没有可复制的消息');
        return;
      }
      const title = (activeConv.value && (activeConv.value.title || activeConv.value.id)) || '会话';
      const lines = messages.value.map((msg) => {
        const who = msg.kind === 'system' ? '系统' : (msg.own ? '我' : (msg.fromNick || '匿名'));
        const when = clock(msg.ts);
        return (when ? '[' + when + '] ' : '') + who + '：' + plainText(msg);
      });
      copyText(title + '\n' + lines.join('\n'), '已复制 ' + messages.value.length + ' 条消息');
    }

    async function checkHealth() {
      try {
        await axios.get('/api/health', { timeout: 4000 });
        health.value = true;
      } catch (_) {
        health.value = false;
      }
    }

    async function pair() {
      pairError.value = '';
      if (!pairToken.value.trim() && !pairCode.value.trim()) {
        pairError.value = '请输入配对码或扫码令牌';
        return;
      }
      pairing.value = true;
      try {
        const { data } = await axios.post('/api/pair', {
          token: pairToken.value.trim(),
          code: pairCode.value.trim(),
          name: pairName.value.trim(),
        });
        session.value = data.session;
        localStorage.setItem('devbox.session', data.session);
        if (pairName.value.trim()) {
          localStorage.setItem('devbox.phoneName', pairName.value.trim());
        }
        history.replaceState(null, '', location.pathname);
        await enterChat();
      } catch (error) {
        pairError.value = error.response ? String(error.response.data) : '连接失败，请重试';
      } finally {
        pairing.value = false;
      }
    }

    function logout() {
      session.value = '';
      localStorage.removeItem('devbox.session');
      localStorage.removeItem('devbox.conv');
      conversations.value = [];
      messages.value = [];
      diceStarts.clear();
      activeId.value = '';
      wsState.value = 'offline';
      if (ws) {
        ws.onclose = null;
        ws.close();
        ws = null;
      }
    }

    async function enterChat() {
      await loadConversations();
      if (!activeId.value && conversations.value.length) {
        activeId.value = conversations.value[0].id;
      }
      await loadMessages(true);
      connectWS();
    }

    async function loadConversations() {
      try {
        const { data } = await http.get('/api/conversations');
        conversations.value = Array.isArray(data) ? data : [];
      } catch (error) {
        if (!error.response || error.response.status !== 401) {
          showToast('会话列表加载失败');
        }
      }
    }

    // force 为真时强制滚到底部；否则仅当刷新前就在底部附近才跟随，
    // 避免看历史消息时被后台刷新强行拽回底部。
    async function loadMessages(force = false) {
      if (!activeId.value) {
        messages.value = [];
        return;
      }
      const stick = force || nearBottom();
      try {
        const { data } = await http.get('/api/messages', {
          params: { conv: activeId.value, limit: 300 },
        });
        const list = Array.isArray(data) ? data : [];
        noteDiceStarts(list);
        messages.value = list;
        if (stick) {
          nextTick(scrollBottom);
        }
      } catch (error) {
        if (!error.response || error.response.status !== 401) {
          showToast('消息加载失败');
        }
      }
    }

    // noteDiceStarts 给刚看到的骰子登记动画起点：只有时间在本地当前时刻附近（±15 秒）的
    // 新消息才播 3 秒翻滚，历史消息与离线补同步直接定格（与桌面端 diceRollWindow 同规则）。
    function noteDiceStarts(list) {
      if (diceStarts.size > 400) diceStarts.clear();
      const now = Date.now();
      for (const msg of list) {
        if (!msg || msg.kind !== 'dice' || diceStarts.has(msg.id)) continue;
        const ts = Number(msg.ts) || 0;
        const age = now - ts;
        diceStarts.set(msg.id, age >= -15000 && age <= 15000 ? now : 0);
      }
    }

    function diceStartAt(msg) {
      return (msg && diceStarts.get(msg.id)) || 0;
    }

    function nearBottom() {
      const el = messagesEl.value;
      if (!el) return true;
      return el.scrollHeight - el.scrollTop - el.clientHeight < 80;
    }

    function scrollBottom() {
      const el = messagesEl.value;
      if (el) el.scrollTop = el.scrollHeight;
    }

    async function selectConversation(id) {
      activeId.value = id;
      localStorage.setItem('devbox.conv', id);
      sidebarOpen.value = false;
      await loadMessages(true);
      await loadConversations();
    }

    async function sendText() {
      const body = text.value.trim();
      if (!body || !activeId.value || sending.value) return;
      sending.value = true;
      try {
        await http.post('/api/send', { conv: activeId.value, text: body });
        text.value = '';
        await loadMessages(true);
        await loadConversations();
      } catch (error) {
        showToast(error.response ? String(error.response.data) : '发送失败');
      } finally {
        sending.value = false;
      }
    }

    async function upload(event, isImage) {
      const file = event.target.files && event.target.files[0];
      event.target.value = '';
      if (!file || !activeId.value) return;
      const form = new FormData();
      form.append('file', file);
      form.append('image', isImage ? '1' : '0');
      showToast('正在上传…');
      try {
        await http.post('/api/upload', form, {
          params: { conv: activeId.value },
          headers: { 'Content-Type': 'multipart/form-data' },
          timeout: 0,
        });
        showToast('上传完成');
        await loadMessages(true);
        await loadConversations();
      } catch (error) {
        showToast(error.response ? String(error.response.data) : '上传失败');
      }
    }

    function fileURL(msgID) {
      return '/api/file?msg=' + encodeURIComponent(msgID) + '&session=' + encodeURIComponent(session.value);
    }

    function openViewer(msg) {
      if (!msg.file) return;
      let url = '';
      if (msg.file.local) {
        url = fileURL(msg.id);
      } else if (msg.file.thumb) {
        url = 'data:image/jpeg;base64,' + msg.file.thumb;
      }
      if (url) {
        viewer.value = { url, title: msg.file.name };
      }
    }

    function scheduleRefetch() {
      clearTimeout(refetchTimer);
      refetchTimer = setTimeout(async () => {
        await loadConversations();
        await loadMessages();
      }, 160);
    }

    function connectWS() {
      if (!session.value || ws) return;
      wsState.value = 'connecting';
      const scheme = location.protocol === 'https:' ? 'wss' : 'ws';
      const socket = new WebSocket(scheme + '://' + location.host + '/ws?session=' + encodeURIComponent(session.value));
      ws = socket;
      socket.onopen = () => {
        retry = 1000;
        wsState.value = 'online';
        checkHealth();
      };
      socket.onmessage = (event) => {
        try {
          const payload = JSON.parse(event.data);
          if (payload.type === 'changed' || payload.type === 'ready') {
            scheduleRefetch();
          }
        } catch (_) {
          scheduleRefetch();
        }
      };
      socket.onerror = () => {
        try { socket.close(); } catch (_) { /* ignore */ }
      };
      socket.onclose = () => {
        if (ws !== socket) return;
        ws = null;
        wsState.value = 'offline';
        if (!session.value) return;
        setTimeout(connectWS, retry);
        retry = Math.min(retry * 2, 15000);
      };
    }

    function shortTime(value) {
      if (!value) return '';
      const date = new Date(value);
      const now = new Date();
      if (date.toDateString() === now.toDateString()) {
        return date.toLocaleTimeString([], { hour: '2-digit', minute: '2-digit' });
      }
      return date.toLocaleDateString([], { month: '2-digit', day: '2-digit' });
    }

    function clock(value) {
      if (!value) return '';
      return new Date(value).toLocaleTimeString([], { hour: '2-digit', minute: '2-digit' });
    }

    function humanSize(size) {
      if (!size) return '';
      const units = ['B', 'KB', 'MB', 'GB'];
      let value = size;
      let index = 0;
      while (value >= 1024 && index < units.length - 1) {
        value /= 1024;
        index++;
      }
      return value.toFixed(index === 0 ? 0 : 1) + ' ' + units[index];
    }

    function initials(name) {
      const value = (name || '?').trim();
      return value.slice(0, 1).toUpperCase();
    }

    function kindLabel(kind) {
      if (kind === 'group') return '群聊';
      if (kind === 'device') return '与电脑互传';
      return '单聊';
    }

    onMounted(async () => {
      const hash = location.hash || '';
      if (hash.startsWith('#t=')) {
        pairToken.value = decodeURIComponent(hash.slice(3));
      }
      await checkHealth();
      setInterval(checkHealth, 8000);
      await loadCatalog();
      if (session.value) {
        await enterChat();
      }
    });

    return {
      session, pairToken, pairCode, pairName, pairing, pairError,
      conversations, activeId, messages, text, sending, sidebarOpen,
      messagesEl, toast, viewer, health, wsState,
      activeConv, connectionClass, statusText, healthText,
      pair, enterChat, selectConversation, sendText, upload,
      copyMessage, copyAllMessages,
      fileURL, openViewer, shortTime, clock, humanSize, initials, kindLabel,
      emojiOpen, emojiTab, emojiSub, visibleChars, subTabs, currentSub,
      visibleEmojis, visibleStickers, panelEmpty,
      segments, subLabel, toggleEmojiPanel, pickEmoji, pickChar, sendSticker,
      emojiSrc, stickerSrc, knownKind, diceStartAt,
    };
  },
});

if (window.DevBoxDice && window.DevBoxDice.component) {
  app.component('dice-3d', window.DevBoxDice.component);
}

app.mount('#app');
