// smoke.ts：B 段冒烟（--smoke）——验证 CSP 精确匹配下 renderer 的 WS 连接
// 未被拦截（§12.2 用户验收点：connect-src ws://127.0.0.1:* 在部分 Chromium
// 对 ws scheme 生效有限，被拦则显式补 http://127.0.0.1:* 双 scheme）。
//
// 判定矩阵（Chromium 行为）：
//  - CSP 放行 WS：连接到达内核，无 token → 内核 403 → ws error 事件，
//    console 无 CSP violation 记录。
//  - CSP 拦截 WS：连接被浏览器阻止 → ws error 事件，console 报
//    "Refused to connect ... violates ... connect-src"。
//  - 反向验证 CSP 生效：fetch http://127.0.0.1:* 不在 connect-src → 必拦。
// 两条件同时满足 = 冒烟 PASS。
import type { BrowserWindow } from 'electron'
import type { KernelClient } from './kernel'

export async function runSmoke(
  win: BrowserWindow,
  kernel: KernelClient,
): Promise<boolean> {
  const port = kernel.port
  if (port === null) {
    console.error('SMOKE: FAIL - 内核端口未知（auth 行未到）')
    return false
  }
  const violations: string[] = []
  win.webContents.on('console-message', ({ message }) => {
    if (/Content Security Policy|content-security-policy/i.test(message)) {
      violations.push(message)
    }
  })
  await new Promise<void>((resolve) => {
    if (!win.webContents.isLoading()) resolve()
    else win.webContents.once('did-finish-load', () => resolve())
  })
  // 探测：构造 WS（无 token，预期 403；CSP 层面只要构造不被拦即可）。
  const wsProbe = await win.webContents.executeJavaScript(
    `new Promise((res) => {
      try {
        const ws = new WebSocket('ws://127.0.0.1:${port}/ws');
        ws.addEventListener('open', () => { ws.close(); res('OPEN'); });
        ws.addEventListener('error', () => res('ERROR'));
      } catch (e) { res('THROW: ' + (e && e.message)); }
    })`,
  )
  // 反向探测：http fetch 应被 CSP 拦（证明 CSP 注入生效）。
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
  console.log(`SMOKE: console-violations=${violations.length} (${violations.join(' | ').slice(0, 400)})`)

  const wsPass = !wsBlockedByCsp
  const cspActive = fetchProbe === 'FETCH_BLOCKED' || cspBlocked
  const ok = wsPass && cspActive
  if (!wsPass) {
    console.error('SMOKE: FAIL - renderer WS 被 CSP 拦（connect-src 需补 http://127.0.0.1:* 双 scheme）')
  }
  if (!cspActive) {
    console.error('SMOKE: FAIL - CSP 未生效（http fetch 未被拦）')
  }
  console.log(`SMOKE: ${ok ? 'PASS' : 'FAIL'}`)
  return ok
}
