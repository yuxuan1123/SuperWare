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
import { join } from 'node:path'
import type { BrowserWindow } from 'electron'
import type { KernelClient } from './kernel'

export interface SmokeCtx {
  root: string
  /** 冒烟前置条件：plugins/oct.demo 临时 fixture 是否已就位（由外部准备）。 */
  demoPluginReady: boolean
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

  const ok = wsPass && cspActive && (!ctx.demoPluginReady || framePass)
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
