// 三维骰子（H5）：与桌面端 dice3d.go 同一套六面体、透视投影与翻滚姿态。
//
// 用 Canvas 2D 直接画投影后的多边形：六个面按「对面点数和为 7」固定分配，
// 每面自带 (u, v) 面内基；面向观察者的面按深度排序后依次填充，点数圆片沿面内基
// 生成多个顶点再透视投影成椭圆。颜色只从页面 CSS 变量派生（见 readPalette），
// 深/浅色主题自动切换，不写死色值。
(function (global) {
  'use strict';

  const DURATION = 3000; // 与桌面端 diceRollDuration 一致
  const SIZE = 88; // 与桌面端 diceSize 一致（逻辑像素）
  const CAMERA_DIST = 7.5;
  const RADIUS_RATIO = 0.192;
  const HOP_HEIGHT = 0.16;
  const TILT_PITCH = (17 * Math.PI) / 180;
  const TILT_YAW = (-19 * Math.PI) / 180;
  const FACE_CORNER = 0.1;
  const PIP_SPREAD = 0.56;
  const PIP_RADIUS = 0.15;
  const PIP_PIT = 0.185;

  // ---------- 最小向量/矩阵工具 ----------

  function add(a, b) { return [a[0] + b[0], a[1] + b[1], a[2] + b[2]]; }
  function scale(v, s) { return [v[0] * s, v[1] * s, v[2] * s]; }
  function dot(a, b) { return a[0] * b[0] + a[1] * b[1] + a[2] * b[2]; }
  function normalize(v) {
    const length = Math.sqrt(v[0] * v[0] + v[1] * v[1] + v[2] * v[2]);
    if (length < 1e-6) return [0, 0, 1];
    return [v[0] / length, v[1] / length, v[2] / length];
  }

  function matApply(m, v) {
    return [
      m[0][0] * v[0] + m[0][1] * v[1] + m[0][2] * v[2],
      m[1][0] * v[0] + m[1][1] * v[1] + m[1][2] * v[2],
      m[2][0] * v[0] + m[2][1] * v[1] + m[2][2] * v[2],
    ];
  }

  function matMul(a, b) {
    const out = [[0, 0, 0], [0, 0, 0], [0, 0, 0]];
    for (let row = 0; row < 3; row++) {
      for (let col = 0; col < 3; col++) {
        out[row][col] = a[row][0] * b[0][col] + a[row][1] * b[1][col] + a[row][2] * b[2][col];
      }
    }
    return out;
  }

  function rotX(angle) {
    const c = Math.cos(angle), s = Math.sin(angle);
    return [[1, 0, 0], [0, c, -s], [0, s, c]];
  }

  function rotY(angle) {
    const c = Math.cos(angle), s = Math.sin(angle);
    return [[c, 0, s], [0, 1, 0], [-s, 0, c]];
  }

  function rotAxis(axis, angle) {
    const a = normalize(axis);
    const c = Math.cos(angle), s = Math.sin(angle), t = 1 - c;
    const x = a[0], y = a[1], z = a[2];
    return [
      [t * x * x + c, t * x * y - s * z, t * x * z + s * y],
      [t * x * y + s * z, t * y * y + c, t * y * z - s * x],
      [t * x * z - s * y, t * y * z + s * x, t * z * z + c],
    ];
  }

  // ---------- 骰面与点数 ----------

  // u × v = normal：该面正对观察者时点数方向与普通平面骰子一致。
  const FACES = [
    { value: 1, normal: [0, 0, 1], u: [1, 0, 0], v: [0, 1, 0] },
    { value: 6, normal: [0, 0, -1], u: [-1, 0, 0], v: [0, 1, 0] },
    { value: 2, normal: [1, 0, 0], u: [0, 0, -1], v: [0, 1, 0] },
    { value: 5, normal: [-1, 0, 0], u: [0, 0, 1], v: [0, 1, 0] },
    { value: 3, normal: [0, 1, 0], u: [1, 0, 0], v: [0, 0, -1] },
    { value: 4, normal: [0, -1, 0], u: [1, 0, 0], v: [0, 0, 1] },
  ];

  const PIPS_GRID = {
    1: [[0.5, 0.5]],
    2: [[0, 0], [1, 1]],
    3: [[0, 0], [0.5, 0.5], [1, 1]],
    4: [[0, 0], [1, 0], [0, 1], [1, 1]],
    5: [[0, 0], [1, 0], [0.5, 0.5], [0, 1], [1, 1]],
    6: [[0, 0], [1, 0], [0, 0.5], [1, 0.5], [0, 1], [1, 1]],
  };

  // 九宫格点位换算到面内坐标（中心为原点、y 向上）。
  const PIPS_BY_FACE = [];
  for (let value = 1; value <= 6; value++) {
    PIPS_BY_FACE[value] = PIPS_GRID[value].map((p) => ({
      x: (p[0] - 0.5) * 2 * PIP_SPREAD,
      y: (0.5 - p[1]) * 2 * PIP_SPREAD,
    }));
  }

  // 圆角方形轮廓（顶点绕一圈）。
  function roundRectOutline(half, radius, segments) {
    const inner = half - radius;
    const corners = [[inner, inner], [-inner, inner], [-inner, -inner], [inner, -inner]];
    const starts = [0, Math.PI / 2, Math.PI, (3 * Math.PI) / 2];
    const points = [];
    for (let index = 0; index < 4; index++) {
      for (let step = 0; step <= segments; step++) {
        const angle = starts[index] + ((Math.PI / 2) * step) / segments;
        points.push({
          x: corners[index][0] + radius * Math.cos(angle),
          y: corners[index][1] + radius * Math.sin(angle),
        });
      }
    }
    return points;
  }

  const FACE_OUTLINE = roundRectOutline(1, FACE_CORNER, 4);
  const CIRCLE = Array.from({ length: 14 }, (_, i) => {
    const angle = (i / 14) * Math.PI * 2;
    return { x: Math.cos(angle), y: Math.sin(angle) };
  });

  // ---------- 姿态 ----------

  // 每个点数定格时的朝向：该面正对观察者后整体加一点侧倾。
  const SETTLED_ROTATION = (function () {
    const table = [];
    const tilt = matMul(rotX(TILT_PITCH), rotY(TILT_YAW));
    for (const face of FACES) {
      const faceRotation = [face.u, face.v, face.normal];
      table[face.value] = matMul(tilt, faceRotation);
    }
    return table;
  })();

  function diceValue(raw) {
    const value = parseInt(String(raw == null ? '' : raw), 10);
    if (!Number.isFinite(value) || value < 1 || value > 6) return 1;
    return value;
  }

  function fixedRotation(value) {
    return SETTLED_ROTATION[diceValue(value)];
  }

  // 两条视空间转轴：一根偏水平（前翻）、一根偏竖直（侧翻）。
  const AXIS_A = normalize([1, 0.35, 0.2]);
  const AXIS_B = normalize([0.25, 1, 0.15]);

  // 由消息 ID 散列出起始圈数，与桌面端算法一致（FNV-1a）。
  function rollSpin(id) {
    const text = String(id || '');
    let hash = 2166136261;
    for (let i = 0; i < text.length; i++) {
      hash ^= text.charCodeAt(i);
      hash = Math.imul(hash, 16777619);
    }
    hash >>>= 0;
    const a = ((hash >>> 9) & 0x7fff) / 32768;
    const b = (hash & 0x7fff) / 32768;
    const direction = hash & 1 ? -1 : 1;
    return [direction * (2.1 + a * 0.9), direction * (1.2 + b * 0.8)];
  }

  // 两段抛物线跳起：前高后低，起落都在地面。
  function rollHop(progress) {
    if (progress <= 0 || progress >= 1) return 0;
    const arc = Math.abs(Math.sin(Math.PI * 2 * progress));
    return HOP_HEIGHT * arc * (1 - 0.45 * progress);
  }

  // 由已滚动时长推出姿态；到点返回 static 朝向（与桌面端 diceRollPose 一致）。
  function rollPose(id, elapsedMs, finalValue) {
    const base = fixedRotation(finalValue);
    if (elapsedMs >= DURATION) return { rot: base, lift: 0, settled: true };
    const progress = Math.max(0, elapsedMs) / DURATION;
    const decay = (1 - progress) * (1 - progress);
    const spins = rollSpin(id);
    const angleA = spins[0] * 2 * Math.PI * decay;
    const angleB = spins[1] * 2 * Math.PI * decay;
    const rot = matMul(matMul(rotAxis(AXIS_A, angleA), rotAxis(AXIS_B, angleB)), base);
    return { rot, lift: rollHop(progress), settled: false };
  }

  // ---------- 颜色 ----------

  function parseColor(value) {
    const text = String(value || '').trim();
    if (!text) return null;
    let m = /^#([0-9a-f]{6})$/i.exec(text);
    if (m) {
      const n = parseInt(m[1], 16);
      return [(n >> 16) & 255, (n >> 8) & 255, n & 255, 1];
    }
    m = /^#([0-9a-f]{3})$/i.exec(text);
    if (m) {
      return [
        parseInt(m[1][0] + m[1][0], 16),
        parseInt(m[1][1] + m[1][1], 16),
        parseInt(m[1][2] + m[1][2], 16),
        1,
      ];
    }
    m = /^rgba?\(([^)]+)\)$/i.exec(text);
    if (m) {
      const parts = m[1].split(/[\s,\/]+/).filter(Boolean).map(Number);
      if (parts.length >= 3 && parts.slice(0, 3).every(Number.isFinite)) {
        return [parts[0], parts[1], parts[2], parts.length >= 4 ? parts[3] : 1];
      }
    }
    return null;
  }

  // mix 在 RGB 上线性插值并保留 base 的透明度（与桌面端 diceMix 同语义）。
  function mix(base, tint, t) {
    const k = Math.max(0, Math.min(1, t));
    return [
      base[0] + (tint[0] - base[0]) * k,
      base[1] + (tint[1] - base[1]) * k,
      base[2] + (tint[2] - base[2]) * k,
      base[3],
    ];
  }

  function rgba(c) {
    return 'rgba(' + Math.round(c[0]) + ',' + Math.round(c[1]) + ',' + Math.round(c[2]) + ',' + c[3] + ')';
  }

  function luminance(c) {
    return (0.2126 * c[0] + 0.7152 * c[1] + 0.0722 * c[2]) / 255;
  }

  // 从页面 CSS 变量派生骰面配色，与桌面端 dicePalette 同一套公式。
  function paletteFromColors(card, bg, text, border) {
    const dark = luminance(card) < 0.5;
    let hi, lo, edge, pip;
    if (dark) {
      hi = mix(card, text, 0.52);
      lo = mix(card, text, 0.14);
      edge = mix(border, text, 0.25);
      pip = bg;
    } else {
      hi = mix(card, bg, 0.9);
      lo = mix(card, text, 0.2);
      edge = mix(border, text, 0.28);
      pip = text;
    }
    return { hi, lo, edge, pip, dark };
  }

  function readPalette() {
    if (typeof document === 'undefined' || typeof getComputedStyle !== 'function') {
      return paletteFromColors([28, 33, 48, 1], [11, 13, 18, 1], [233, 237, 245, 1], [148, 163, 184, 0.18]);
    }
    const style = getComputedStyle(document.documentElement);
    const card = parseColor(style.getPropertyValue('--card')) || [28, 33, 48, 1];
    const bg = parseColor(style.getPropertyValue('--bg')) || [11, 13, 18, 1];
    const text = parseColor(style.getPropertyValue('--text')) || [233, 237, 245, 1];
    const border = parseColor(style.getPropertyValue('--border')) || [148, 163, 184, 0.18];
    return paletteFromColors(card, bg, text, border);
  }

  // ---------- 透视投影与绘制 ----------

  function createCamera(size) {
    return { cx: size / 2, cy: size * 0.5, scale: size * RADIUS_RATIO, dist: CAMERA_DIST };
  }

  function project(cam, p) {
    const depth = Math.max(cam.dist - p[2], 0.2);
    const k = (cam.scale * cam.dist) / depth;
    return [cam.cx + p[0] * k, cam.cy - p[1] * k];
  }

  // 面内坐标 (pu, pv) → 视图空间点（含跳起高度）。
  function facePoint(pose, face, pu, pv) {
    const local = [
      face.normal[0] + face.u[0] * pu + face.v[0] * pv,
      face.normal[1] + face.u[1] * pu + face.v[1] * pv,
      face.normal[2] + face.u[2] * pu + face.v[2] * pv,
    ];
    const point = matApply(pose.rot, local);
    point[1] += pose.lift;
    return point;
  }

  function tracePolygon(ctx, points) {
    ctx.beginPath();
    for (let i = 0; i < points.length; i++) {
      if (i === 0) ctx.moveTo(points[i][0], points[i][1]);
      else ctx.lineTo(points[i][0], points[i][1]);
    }
    ctx.closePath();
  }

  function drawShadow(ctx, size, cam, palette, lift) {
    const ground = project(cam, [0, -1.12, 0]);
    const shrink = Math.max(1 - lift * 1.6, 0.62);
    const fade = Math.max(1 - lift * 2.2, 0.35);
    const strength = palette.dark ? 1.6 : 1;
    const layers = [
      { scale: 1.25, alpha: 0.08 },
      { scale: 0.96, alpha: 0.1 },
      { scale: 0.64, alpha: 0.14 },
    ];
    for (const layer of layers) {
      const rx = cam.scale * 0.92 * shrink * layer.scale;
      const ry = cam.scale * 0.3 * shrink * layer.scale;
      const points = CIRCLE.map((unit) => [ground[0] + unit.x * rx, ground[1] + unit.y * ry]);
      tracePolygon(ctx, points);
      ctx.fillStyle = 'rgba(0,0,0,' + Math.min(layer.alpha * fade * strength, 1) + ')';
      ctx.fill();
    }
  }

  function drawPipLayer(ctx, cam, pose, face, pips, radius, color) {
    ctx.beginPath();
    for (const center of pips) {
      for (let i = 0; i < CIRCLE.length; i++) {
        const unit = CIRCLE[i];
        const point = facePoint(pose, face, center.x + unit.x * radius, center.y + unit.y * radius);
        const screen = project(cam, point);
        if (i === 0) ctx.moveTo(screen[0], screen[1]);
        else ctx.lineTo(screen[0], screen[1]);
      }
      ctx.closePath();
    }
    ctx.fillStyle = rgba(color);
    ctx.fill();
  }

  function drawFace(ctx, size, cam, palette, pose, face, normal, light) {
    const poly = FACE_OUTLINE.map((pt) => project(cam, facePoint(pose, face, pt.x, pt.y)));
    let minX = poly[0][0], maxX = poly[0][0], minY = poly[0][1], maxY = poly[0][1];
    for (let i = 1; i < poly.length; i++) {
      minX = Math.min(minX, poly[i][0]);
      maxX = Math.max(maxX, poly[i][0]);
      minY = Math.min(minY, poly[i][1]);
      maxY = Math.max(maxY, poly[i][1]);
    }
    const lit = Math.max(0, Math.min(1, dot(normal, light)));
    const base = mix(palette.lo, palette.hi, 0.24 + 0.76 * lit);
    const from = mix(base, palette.hi, 0.2);
    const to = mix(base, palette.lo, 0.18);
    const border = mix(palette.edge, [0, 0, 0, 1], 0.15);
    border[3] = 0.6;

    const gradient = ctx.createLinearGradient(minX, minY, maxX, maxY);
    gradient.addColorStop(0, rgba(from));
    gradient.addColorStop(1, rgba(to));
    tracePolygon(ctx, poly);
    ctx.fillStyle = gradient;
    ctx.fill();
    ctx.lineJoin = 'round';
    ctx.lineWidth = Math.max(size * 0.012, 1);
    ctx.strokeStyle = rgba(border);
    ctx.stroke();

    const pips = PIPS_BY_FACE[face.value];
    if (pips && pips.length) {
      drawPipLayer(ctx, cam, pose, face, pips, PIP_PIT, mix(base, [0, 0, 0, 1], 0.3));
      // 点数色沿用主题派生色；在面被压暗时点仍保持同样的对比关系。
      drawPipLayer(ctx, cam, pose, face, pips, PIP_RADIUS, palette.pip);
    }
  }

  // renderDice 画一帧三维骰子（逻辑坐标 0..size，ctx 已按 DPR 缩放）。
  function renderDice(ctx, size, palette, pose) {
    const cam = createCamera(size);
    drawShadow(ctx, size, cam, palette, pose.lift);
    const light = normalize([-0.42, 0.8, 0.55]);
    const cameraPos = [0, 0, cam.dist];
    const visible = [];
    for (const face of FACES) {
      const normal = matApply(pose.rot, face.normal);
      const center = [normal[0], normal[1] + pose.lift, normal[2]];
      const toCamera = [cameraPos[0] - center[0], cameraPos[1] - center[1], cameraPos[2] - center[2]];
      if (dot(normal, toCamera) <= 0) continue;
      visible.push({ face, normal, depth: normal[2] });
    }
    visible.sort((a, b) => a.depth - b.depth);
    for (const item of visible) {
      drawFace(ctx, size, cam, palette, pose, item.face, item.normal, light);
    }
  }

  // ---------- Canvas 控制器 ----------

  // createDiceController 管理一枚骰子的画布、动画循环与主题切换。
  // options: { getValue(), msgId, getStart() }；getStart 返回开始动画的本地毫秒时间戳，
  // 0 表示历史消息直接定格；onRolling(bool) 用于切换「掷骰中… / N 点」文案。
  function createDiceController(canvas, options) {
    const ctx = canvas.getContext('2d');
    const dpr = Math.min(global.devicePixelRatio || 1, 2);
    canvas.width = Math.round(SIZE * dpr);
    canvas.height = Math.round(SIZE * dpr);
    if (ctx) ctx.setTransform(dpr, 0, 0, dpr, 0, 0);

    let palette = readPalette();
    let raf = 0;
    let destroyed = false;
    let rollingState = false;

    function tick() {
      if (destroyed || !ctx) return;
      raf = 0;
      const value = diceValue(options.getValue ? options.getValue() : options.value);
      const start = Number(options.getStart ? options.getStart() : 0) || 0;
      const elapsed = start > 0 ? Date.now() - start : DURATION;
      const pose = rollPose(options.msgId, elapsed, value);
      ctx.clearRect(0, 0, SIZE, SIZE);
      renderDice(ctx, SIZE, palette, pose);
      const rolling = start > 0 && elapsed < DURATION;
      if (rolling !== rollingState) {
        rollingState = rolling;
        if (options.onRolling) options.onRolling(rolling);
      }
      if (rolling) raf = global.requestAnimationFrame(tick);
    }

    function restart() {
      if (raf) {
        global.cancelAnimationFrame(raf);
        raf = 0;
      }
      tick();
    }

    const scheme = typeof global.matchMedia === 'function'
      ? global.matchMedia('(prefers-color-scheme: light)')
      : null;
    function onSchemeChange() {
      palette = readPalette();
      restart();
    }
    if (scheme && scheme.addEventListener) scheme.addEventListener('change', onSchemeChange);

    return {
      restart,
      destroy() {
        destroyed = true;
        if (raf) {
          global.cancelAnimationFrame(raf);
          raf = 0;
        }
        if (scheme && scheme.removeEventListener) scheme.removeEventListener('change', onSchemeChange);
      },
    };
  }

  // ---------- Vue 组件 ----------

  const component = {
    name: 'Dice3D',
    props: {
      value: { type: [String, Number], default: '1' },
      msgId: { type: String, default: '' },
      // 0 = 已定格；>0 = 开始翻滚的本地毫秒时间戳。
      start: { type: Number, default: 0 },
    },
    data() {
      return { rolling: false };
    },
    computed: {
      finalValue() {
        return diceValue(this.value);
      },
      label() {
        return this.rolling ? '掷骰中…' : this.finalValue + ' 点';
      },
    },
    template:
      '<div class="dice-msg"><canvas ref="canvas" class="dice-canvas"></canvas>' +
      '<div class="dice-info"><strong>{{ label }}</strong>' +
      '<span class="dice-hint">随机骰子</span></div></div>',
    mounted() {
      const canvas = this.$refs.canvas;
      if (!canvas) return;
      canvas.__diceCtl = createDiceController(canvas, {
        getValue: () => this.value,
        msgId: this.msgId,
        getStart: () => this.start,
        onRolling: (rolling) => {
          this.rolling = rolling;
        },
      });
      canvas.__diceCtl.restart();
    },
    beforeUnmount() {
      const canvas = this.$refs.canvas;
      if (canvas && canvas.__diceCtl) {
        canvas.__diceCtl.destroy();
        canvas.__diceCtl = null;
      }
    },
    watch: {
      start() {
        const canvas = this.$refs.canvas;
        if (canvas && canvas.__diceCtl) canvas.__diceCtl.restart();
      },
      value() {
        const canvas = this.$refs.canvas;
        if (canvas && canvas.__diceCtl) canvas.__diceCtl.restart();
      },
    },
  };

  const api = {
    component,
    DURATION,
    SIZE,
    diceValue,
    rollPose,
    rollSpin,
    fixedRotation,
    paletteFromColors,
    parseColor,
    createDiceController,
    renderDice,
    // 供单测核对投影边界。
    projectForTest(pose, point, size) {
      const cam = createCamera(size);
      const p = matApply(pose.rot, point);
      p[1] += pose.lift;
      return project(cam, p);
    },
  };

  if (typeof module !== 'undefined' && module.exports) module.exports = api;
  if (global) global.DevBoxDice = api;
})(typeof window !== 'undefined' ? window : globalThis);
