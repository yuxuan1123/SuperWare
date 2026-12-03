// smoke.ts：B/C 段冒烟（--smoke）——CSP 精确匹配下 renderer 的 WS 连接
// 未被拦截（§12.2 用户验收点：connect-src ws://127.0.0.1:* 在部分 Chromium
// 对 ws scheme 生效有限，被拦则显式补 http://127.0.0.1:* 双 scheme），
// 以及 C 段 iframe 桥（§12.3 方式 1：demo 插件经桥调 plugin.list 白名单
// 通过、未声明方法被拒、审计落盘）。
//
// CSP 判定矩阵（Chromium 行为）：
//  - CSP 放行 WS：连接到达内核，无 token → 内核 403 → ws error 事件，
//    console 无 CSP violation 记录。
//  - CSP 拦截 WS：连接被浏览器阻止 → ws error 事件，console 报
//    "Refused to connect ... violates ... connect-src"。
//  - 反向验证 CSP 生效：fetch http://127.0.0.1:* 不在 connect-src → 必拦。
import { readFileSync } from 'node:fs'
import { get } from 'node:http'
import { join } from 'node:path'
import { app, BrowserWindow } from 'electron'
import type { KernelClient } from './kernel'
import { openPluginWindow } from './win-proxy'
import { closeOverlay, getOverlayWindow, overlaySessionOf, phaseOf, setOverlayTimeout } from './overlay'

/** 主进程直连内核 /res/*（不经 CSP），返回 HTTP 状态码（0=失败）。 */
function httpStatus(port: number, path: string): Promise<number> {
  return new Promise((resolve) => {
    const req = get({ host: '127.0.0.1', port, path, timeout: 5000 }, (res) => {
      res.resume()
      resolve(res.statusCode ?? 0)
    })
    req.on('error', () => resolve(0))
    req.on('timeout', () => {
      req.destroy()
      resolve(0)
    })
  })
}

export interface SmokeCtx {
  root: string
  /** 冒烟前置条件：plugins/oct.demo 临时 fixture 是否已就位（由外部准备）。 */
  demoPluginReady: boolean
  /** E 段：plugins/oct.busy-go 临时 fixture（echo 挂 15s 不声明 busy，
   * request_timeout_ms=2000 → 阈值 1s）是否已就位。 */
  busyPluginReady: boolean
  /** F 段：plugins/oct.overlay-demo 临时 fixture（kind:overlay + 桥回显）是否已就位。 */
  overlayPluginReady: boolean
}

export async function runSmoke(
  win: BrowserWindow,
  kernel: KernelClient,
  ctx: SmokeCtx,
): Promise<boolean> {
  const port = kernel.port
  if (port === null) {
    console.error('SMOKE: FAIL - 内核端口未知（auth 行未到）')
    return false
  }
  const violations: string[] = []
  const consoleLog: string[] = []
  win.webContents.on('console-message', ({ message }) => {
    consoleLog.push(message)
    if (/Content Security Policy|content-security-policy/i.test(message)) {
      violations.push(message)
    }
  })
  await new Promise<void>((resolve) => {
    if (!win.webContents.isLoading()) resolve()
    else win.webContents.once('did-finish-load', () => resolve())
  })
  // —— CSP 探测（B 段）——
  const wsProbe = await win.webContents.executeJavaScript(
    `new Promise((res) => {
      try {
        const ws = new WebSocket('ws://127.0.0.1:${port}/ws');
        ws.addEventListener('open', () => { ws.close(); res('OPEN'); });
        ws.addEventListener('error', () => res('ERROR'));
      } catch (e) { res('THROW: ' + (e && e.message)); }
    })`,
  )
  const fetchProbe = await win.webContents.executeJavaScript(
    `new Promise((res) => {
      fetch('http://127.0.0.1:${port}/res/__smoke__')
        .then(() => res('FETCH_OK'))
        .catch(() => res('FETCH_BLOCKED'));
    })`,
  )
  const cspBlocked = violations.some((m) => /connect-src/i.test(m))
  // WS 被 CSP 拦：拒绝消息必须点名 ws:// 目标；fetch 探针的拒绝不算。
  const wsBlockedByCsp = violations.some(
    (m) => /Refused to connect/i.test(m) && /ws:\/\/127\.0\.0\.1/i.test(m),
  )
  console.log(`SMOKE: ws-probe=${wsProbe}`)
  console.log(`SMOKE: fetch-probe=${fetchProbe}`)
  const wsPass = !wsBlockedByCsp
  const cspActive = fetchProbe === 'FETCH_BLOCKED' || cspBlocked

  // —— G 段：静态资产（§12.1 仓库根 resources/：logo/图标/字体/shanhe12）——
  let gPass = false
  {
    const probe = (await win.webContents.executeJavaScript(
      `(async () => {
        const out = {};
        // 字体（font-display swap 异步加载）等 1.5s 后 check。
        await new Promise((r) => setTimeout(r, 1500));
        out.fontLxgw = document.fonts.check("14px 'LXGW WenKai'");
        out.fontsStatus = document.fonts.status;
        out.fontsList = [...document.fonts].map((f) => f.family + '/' + f.status + '/' + f.weight);
        // TitleBar logo（§12.13 PNG 16px 档）与 Home 背景（shanhe12）。
        const logo = document.querySelector('.titlebar-logo');
        out.logoLoaded = !!logo && logo.naturalWidth > 0;
        const bg = document.querySelector('.home-bg');
        out.homeBg = !!bg && bg.naturalWidth > 0;
        // 设置导航 12 图标（A–L 面板一一对应）+ 图标规格（§12.13）。
        const setBtn = [...document.querySelectorAll('.sidebar-foot button')]
          .find((b) => (b.textContent || '').includes('设置'));
        if (setBtn) setBtn.click();
        for (let i = 0; i < 30; i++) {
          if (document.querySelectorAll('.sett-nav-item').length === 12) break;
          await new Promise((r) => setTimeout(r, 200));
        }
        const svgs = [...document.querySelectorAll('.sett-nav-item .icon svg')];
        out.navIcons = svgs.length;
        out.iconStroke = svgs.length > 0 ? svgs[0].getAttribute('stroke') : null;
        out.iconViewBox = svgs.length > 0 ? svgs[0].getAttribute('viewBox') : null;
        return out;
      })()`,
    )) as { fontLxgw?: boolean; fontsStatus?: string; fontsList?: string[]; logoLoaded?: boolean; homeBg?: boolean; navIcons?: number; iconStroke?: string | null; iconViewBox?: string | null }
    console.log(`SMOKE: g-assets=${JSON.stringify(probe)}`)
    // 主进程直连 /res/* 四类资产（不经 CSP；插件页同路径）。
    const resProbe: Record<string, number> = {}
    for (const p of [
      '/res/logo/logo-16.png',
      '/res/icons/plugin-default.svg',
      '/res/fonts/LXGWWenKai-subset.woff2',
      '/res/shanhe12/shanhe-01.svg',
      '/res/theme/plugin.css',
    ]) {
      resProbe[p] = await httpStatus(port, p)
    }
    console.log(`SMOKE: g-res=${JSON.stringify(resProbe)}`)
    gPass =
      probe.fontLxgw === true &&
      probe.logoLoaded === true &&
      probe.homeBg === true &&
      probe.navIcons === 12 &&
      probe.iconStroke === 'currentColor' &&
      probe.iconViewBox === '0 0 24 24' &&
      Object.values(resProbe).every((s) => s === 200)
    if (!gPass) {
      console.error('SMOKE: FAIL - G 段静态资产断言未满足（logo/图标/字体/shanhe12）')
    }
  }

  // —— iframe 桥探测（C 段，§12.3 方式 1）——
  let framePass = false
  if (ctx.demoPluginReady) {
    const openResult = await win.webContents.executeJavaScript(
      `(async () => {
        window.__smokeResult = null;
        window.__smokeMsgs = [];
        window.addEventListener('message', (ev) => {
          window.__smokeMsgs.push({ origin: String(ev.origin), t: ev.data && ev.data.t });
          if (ev.data && ev.data.t === 'smoke-result') window.__smokeResult = ev.data;
        });
        // 走真实 UI 链路：侧栏点击 oct.demo → PluginHost → openFrame + wire。
        for (let i = 0; i < 20; i++) {
          const btn = [...document.querySelectorAll('.plugin-card')].find(
            (b) => (b.textContent || '').includes('Oct Demo'),
          );
          if (btn) { btn.click(); return 'CLICKED'; }
          await new Promise((r) => setTimeout(r, 200));
        }
        return 'NO_PLUGIN_BTN';
      })()`,
    )
    console.log(`SMOKE: frame-open=${openResult}`)
    await new Promise((r) => setTimeout(r, 4000))
    const result = (await win.webContents.executeJavaScript(
      'window.__smokeResult',
    )) as { listOk?: boolean; denied?: boolean; error?: string } | null
    const msgs = (await win.webContents.executeJavaScript('window.__smokeMsgs')) as unknown[]
    console.log(`SMOKE: frame-msgs=${JSON.stringify(msgs)}`)
    console.log(`SMOKE: frame-result=${JSON.stringify(result)}`)
    console.log(`SMOKE: renderer-console=${JSON.stringify(consoleLog.slice(-8))}`)
    // 审计落盘：plugin.list ok + kernel.stats denied 两行（§14.1）。
    try {
      const lines = readFileSync(
        join(ctx.root, 'state', 'logs', 'host-audit.jsonl'),
        'utf-8',
      )
        .trim()
        .split('\n')
        .filter((l) => l.length > 0)
      const okLine = lines.some((l) => JSON.parse(l).method === 'plugin.list' && JSON.parse(l).result === 'ok')
      const deniedLine = lines.some(
        (l) => JSON.parse(l).method === 'kernel.stats' && JSON.parse(l).result === 'denied',
      )
      console.log(`SMOKE: audit-ok=${okLine} audit-denied=${deniedLine} lines=${lines.length}`)
      framePass = result?.listOk === true && result?.denied === true && okLine && deniedLine
    } catch (err) {
      console.error(`SMOKE: audit 读取失败: ${String(err)}`)
    }
  }

  // —— E 段：busy 合规诊断（§6.5-3 → J 面板标红，用户验收点②）——
  let busyPass = false
  if (ctx.busyPluginReady) {
    // 内核现状：plugin.call 不自动拉起 lazy 插件（E_PLUGIN_DOWN），先 start。
    const startResult = (await win.webContents.executeJavaScript(
      `window.octHost.rpc('plugin.start', { pluginId: 'oct.busy-go' })
        .then(() => 'START_OK').catch((e) => 'START_ERR:' + String(e))`,
    )) as string
    console.log(`SMOKE: busy-start=${startResult}`)
    await new Promise((r) => setTimeout(r, 1500))
    // 触发：宿主桥 rpc plugin.call echo（fixture 挂 15s 不声明 busy；
    // 阈值 = request_timeout_ms/2 = 1s）。不 await 结果，保持在途。
    await win.webContents.executeJavaScript(
      `(window.__busyCallResult = null,
        window.octHost.rpc('plugin.call', { pluginId: 'oct.busy-go', method: 'echo', params: { text: 'smoke' } })
          .then((r) => { window.__busyCallResult = 'OK:' + JSON.stringify(r); })
          .catch((e) => { window.__busyCallResult = 'ERR:' + String(e); }), 'FIRED')`,
    )
    console.log('SMOKE: busy-call-fired')
    // 等 heartbeat 巡检（5s 周期 + 余量；在途 15s 必覆盖至少一次巡检窗口）。
    await new Promise((r) => setTimeout(r, 8000))
    // UI 走查：点「设置」→「插件健康」→ 查 .health-violation 标红行。
    const uiProbe = (await win.webContents.executeJavaScript(
      `(async () => {
        const setBtn = [...document.querySelectorAll('.sidebar-foot button')]
          .find((b) => (b.textContent || '').includes('设置'));
        if (setBtn) setBtn.click();
        for (let i = 0; i < 30; i++) {
          const j = [...document.querySelectorAll('.sett-nav-item')]
            .find((b) => (b.textContent || '').includes('插件健康'));
          if (j) { j.click(); break; }
          await new Promise((r) => setTimeout(r, 200));
        }
        for (let i = 0; i < 30; i++) {
          const rows = document.querySelectorAll('.health-violation');
          if (rows.length > 0) return { found: rows.length, text: rows[0].textContent || '' };
          await new Promise((r) => setTimeout(r, 300));
        }
        const stats = document.querySelector('[data-sec="sett-j"]');
        return { found: 0, text: stats ? (stats.textContent || '').slice(0, 400) : 'NO_PANEL' };
      })()`,
    )) as { found?: number; text?: string }
    console.log(`SMOKE: busy-ui=${JSON.stringify(uiProbe)}`)
    const text = uiProbe?.text ?? ''
    busyPass =
      (uiProbe?.found ?? 0) > 0 &&
      text.includes('busy_undeclared') &&
      text.includes('oct.busy-go')
    if (!busyPass) {
      console.error('SMOKE: FAIL - busy_undeclared 未在 J 面板标红可见（E_BUSY_UNDECLARED）')
    }
  }

  // —— F 段：overlay 窗（§12.3 方式 3：kind 校验 → 开窗 → 桥协议回显 →
  // 超时自动回收）——
  let overlayPass = false
  if (ctx.overlayPluginReady) {
    setOverlayTimeout(3000)
    const openResult = (await win.webContents.executeJavaScript(
      `window.octHost.win.openOverlay('oct.overlay-demo')
        .then(() => 'OPEN_OK').catch((e) => 'OPEN_ERR:' + String(e))`,
    )) as string
    console.log(`SMOKE: overlay-open=${openResult}`)
    // 超时前（3s）查询 active 相位 + 桥回显（1.5s 足够握手 + plugin.list）。
    await new Promise((r) => setTimeout(r, 1500))
    const phase = phaseOf('oct.overlay-demo')
    const ovWin = getOverlayWindow('oct.overlay-demo')
    const session = ovWin ? overlaySessionOf(ovWin.webContents) : undefined
    const bridgeOk = ovWin
      ? ((await ovWin.webContents.executeJavaScript(
          'window.__overlayBridgeOk',
        ).catch(() => null)) as string | null)
      : null
    console.log(
      `SMOKE: overlay-phase=${phase} session=${session ? session.sessionId.slice(0, 8) : 'NONE'} bridge=${bridgeOk}`,
    )
    // 桥协议断言：overlay 页经 injected 桥（同一 FrameRegistry 会话）调
    // plugin.list 回显成功 = 无私有通道。
    const bridgePass =
      openResult === 'OPEN_OK' &&
      phase === 'active' &&
      session !== undefined &&
      session.pluginId === 'oct.overlay-demo' &&
      bridgeOk === 'OK'
    // 超时回收断言（§12.3）：3s 超时 → closing → destroy → idle。
    await new Promise((r) => setTimeout(r, 3500))
    const phaseAfter = phaseOf('oct.overlay-demo')
    const winGone = getOverlayWindow('oct.overlay-demo') === undefined
    console.log(`SMOKE: overlay-recycle=${phaseAfter}/${winGone ? 'destroyed' : 'ALIVE'}`)
    overlayPass = bridgePass && phaseAfter === 'idle' && winGone
    // 恢复默认超时（30s）。
    setOverlayTimeout(30_000)
    await closeOverlay('oct.overlay-demo').catch(() => {})
    if (!overlayPass) {
      console.error('SMOKE: FAIL - overlay 桥协议回显或超时回收未满足')
    }
  }

  // —— U-1：窗口层级抬升（2026-12-03 拍板：后开窗置前；复用已开窗
  // restore→show→moveTop→focus 置前，不被主窗/先开窗压住）——
  // 经 win-proxy 开 translate 两个 singleton 子窗（真实窗口），断言焦点状态；
  // 渲染层层叠（palette 遮 iframe）由 z-tokens.test.ts + Palette.test.tsx 覆盖。
  let zPass = false
  {
    // 无用户交互启动时 Windows 前台锁会否决 focus（getFocusedWindow=NONE），
    // 与「用户点击已有窗」语义不符；先 app.focus({steal:true}) 取回前台权，
    // 再验证 raiseWindow 的 show/moveTop/focus 序列。
    app.focus({ steal: true })
    await new Promise((r) => setTimeout(r, 800))
    const origin = `http://127.0.0.1:${port}`
    const base = {
      pluginId: 'translate',
      origin,
      singleton: true,
    } as const
    const w1 = openPluginWindow({ ...base, page: 'result_win', title: 'U1-z1' })
    w1.setTitle('U1-z1')
    const w2 = openPluginWindow({ ...base, page: 'sub_win', title: 'U1-z2' })
    w2.setTitle('U1-z2')
    await new Promise((r) => setTimeout(r, 1500))
    const w2FocusedAfterOpen = w2.isFocused()
    const visAfterOpen = { w1: w1.isVisible(), w2: w2.isVisible(), focused: BrowserWindow.getFocusedWindow()?.getTitle() ?? 'NONE' }
    // 复用 w1（singleton 同 key）：raiseWindow 必须把它提回最前。
    const w1Reuse = openPluginWindow({ ...base, page: 'result_win', title: 'U1-z1' })
    await new Promise((r) => setTimeout(r, 1500))
    const w1FocusedAfterReuse = w1.isFocused()
    const w2StillFocused = w2.isFocused()
    const visAfterReuse = { w1: w1.isVisible(), w2: w2.isVisible(), focused: BrowserWindow.getFocusedWindow()?.getTitle() ?? 'NONE' }
    console.log(
      `SMOKE: z-order sameWin=${w1Reuse === w1} newFocus=${w2FocusedAfterOpen} ` +
        `reuseFocus=${w1FocusedAfterReuse} prevWinFocused=${w2StillFocused} ` +
        `visOpen=${JSON.stringify(visAfterOpen)} visReuse=${JSON.stringify(visAfterReuse)}`,
    )
    zPass = w1Reuse === w1 && w2FocusedAfterOpen && w1FocusedAfterReuse && !w2StillFocused
    if (!zPass) {
      console.error('SMOKE: FAIL - U-1 窗口抬升：后开窗未置前，或复用已开窗未提回最前')
    }
    for (const w of [w1, w2]) {
      if (!w.isDestroyed()) w.destroy()
    }
  }

  const ok =
    wsPass &&
    cspActive &&
    gPass &&
    zPass &&
    (!ctx.demoPluginReady || framePass) &&
    (!ctx.busyPluginReady || busyPass) &&
    (!ctx.overlayPluginReady || overlayPass)
  if (!wsPass) {
    console.error('SMOKE: FAIL - renderer WS 被 CSP 拦（connect-src 需补 http://127.0.0.1:* 双 scheme）')
  }
  if (!cspActive) {
    console.error('SMOKE: FAIL - CSP 未生效（http fetch 未被拦）')
  }
  if (ctx.demoPluginReady && !framePass) {
    console.error('SMOKE: FAIL - iframe 桥：白名单调用/拒绝透传/审计至少一项未满足')
  }
  console.log(`SMOKE: ${ok ? 'PASS' : 'FAIL'}`)
  return ok
}
