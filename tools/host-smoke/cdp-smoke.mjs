#!/usr/bin/env node
// tools/host-smoke/cdp-smoke.mjs（M6 A3）：Electron 宿主 CDP 自动化冒烟脚本。
// 零第三方依赖（Node 22+ 内置 WebSocket/fetch；Windows 窗口样式经 PowerShell+User32）。
// 覆盖：宿主启动 → plugin.list=28 → 设置 13 面板（含 M 凭据）→ E1 凭据 RPC 正负例
//       + 明文零泄露扫描 → A1 openOverlay→begin→(穿透关闭)→select→result→(穿透恢复)→reset
//       + OS 窗口样式（WS_EX_LAYERED/WS_EX_TOPMOST/WS_EX_TRANSPARENT）。
// 用法：
//   just host-smoke  （= just octd + just dev-build + just ui-build + node 本脚本）
//   或：node tools/host-smoke/cdp-smoke.mjs --out build/h-logs/m6-smoke.json
// 可选：--root <stagedRoot>（默认 build/tmp-host-root-m6，脚本自行装配 28 插件）
//       --keep（保留 staged root）
//       --manual（自动化跑完后切回选区交互态并暂停，人工真实鼠标拖拽框选后回车退出）
// 真锁屏 / 跨屏真实取色 / 真实鼠标拖拽仍为人工项（见 docs/USER-GUIDE.md 复验步骤）。
// 环境坑（M6 停点 7 红项 R1）：宿主子进程环境会剔除继承的 ELECTRON_RUN_AS_NODE——
// 否则在 ELECTRON_RUN_AS_NODE=1 的终端里 Electron 退化为纯 Node，CDP 连不上。
import { spawn, spawnSync } from 'node:child_process'
import fs from 'node:fs'
import net from 'node:net'
import path from 'node:path'
import { fileURLToPath } from 'node:url'

const REPO = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..', '..')
const args = process.argv.slice(2)
function argOf(name, def = '') {
  const i = args.indexOf(name)
  return i >= 0 && args[i + 1] ? args[i + 1] : def
}
if (args.includes('--help') || args.includes('-h')) {
  console.log(`用法：node tools/host-smoke/cdp-smoke.mjs [--out <json>] [--root <dir>] [--keep]
前置：just octd && just dev-build && just ui-build
输出：PASS/FAIL JSON 摘要；退出码 0=全过 1=有失败 2=前置缺失`)
  process.exit(0)
}
const OUT = argOf('--out', '')
const STAGE = path.resolve(REPO, argOf('--root', 'build/tmp-host-root-m6'))
const KEEP = args.includes('--keep')
const MANUAL = args.includes('--manual')
const sleep = (ms) => new Promise((r) => setTimeout(r, ms))

const results = []
function record(name, ok, detail) {
  results.push({ name, ok: !!ok, detail })
  console.log(`${ok ? 'PASS' : 'FAIL'} ${name}${detail !== undefined ? ' :: ' + JSON.stringify(detail) : ''}`)
}

// ---------- 1. 前置与 staging ----------
const electronExe = path.join(REPO, 'ui', 'node_modules', 'electron', 'dist', 'electron.exe')
const mainJs = path.join(REPO, 'ui', 'out', 'main', 'index.js')
const octdExe = path.join(REPO, 'build', 'kernel', 'octd.exe')
const pluginsSrc = path.join(REPO, 'build', 'plugins')
const resourcesSrc = path.join(REPO, 'resources')
for (const [label, p] of [
  ['electron.exe', electronExe],
  ['ui/out/main/index.js', mainJs],
  ['build/kernel/octd.exe', octdExe],
  ['build/plugins', pluginsSrc],
  ['resources', resourcesSrc],
]) {
  if (!fs.existsSync(p)) {
    console.error(`前置缺失：${label}（${p}）。请先执行 just octd && just dev-build && just ui-build`)
    process.exit(2)
  }
}

function stageRoot() {
  fs.rmSync(STAGE, { recursive: true, force: true })
  fs.mkdirSync(path.join(STAGE, 'kernel'), { recursive: true })
  fs.mkdirSync(path.join(STAGE, 'plugins'), { recursive: true })
  fs.copyFileSync(octdExe, path.join(STAGE, 'kernel', 'octd.exe'))
  fs.cpSync(resourcesSrc, path.join(STAGE, 'resources'), { recursive: true })
  const ids = []
  for (const ent of fs.readdirSync(pluginsSrc, { withFileTypes: true })) {
    if (!ent.isDirectory() || ent.name === 'oct.hello-go') continue // 示例插件不进产品 staged root
    fs.cpSync(path.join(pluginsSrc, ent.name), path.join(STAGE, 'plugins', ent.name), { recursive: true })
    ids.push(ent.name)
  }
  return ids
}

// ---------- 2. 工具：端口 / CDP / Win32 ----------
function freePort() {
  return new Promise((resolve, reject) => {
    const s = net.createServer()
    s.once('error', reject)
    s.listen(0, '127.0.0.1', () => {
      const p = s.address().port
      s.close(() => resolve(p))
    })
  })
}

class CDP {
  constructor(wsUrl) {
    this.wsUrl = wsUrl
    this.nextId = 1
    this.pending = new Map()
  }
  async connect() {
    this.ws = new WebSocket(this.wsUrl)
    await new Promise((resolve, reject) => {
      this.ws.addEventListener('open', resolve, { once: true })
      this.ws.addEventListener('error', (e) => reject(new Error('CDP WS 连接失败: ' + (e?.message ?? e))), { once: true })
    })
    this.ws.addEventListener('message', (e) => {
      let msg
      try {
        msg = JSON.parse(String(e.data))
      } catch {
        return
      }
      if (msg.id && this.pending.has(msg.id)) {
        const { resolve, reject } = this.pending.get(msg.id)
        this.pending.delete(msg.id)
        if (msg.error) reject(new Error(msg.error.message || JSON.stringify(msg.error)))
        else resolve(msg.result)
      }
    })
  }
  send(method, params = {}) {
    const id = this.nextId++
    return new Promise((resolve, reject) => {
      this.pending.set(id, { resolve, reject })
      this.ws.send(JSON.stringify({ id, method, params }))
    })
  }
  async eval(expression) {
    const r = await this.send('Runtime.evaluate', {
      expression,
      awaitPromise: true,
      returnByValue: true,
      userGesture: true,
    })
    if (r.exceptionDetails) {
      const d = r.exceptionDetails
      throw new Error('Runtime.evaluate 异常: ' + (d.exception?.description || d.text || JSON.stringify(d)))
    }
    return r.result?.value
  }
  async waitFor(expression, timeoutMs = 20000, intervalMs = 200) {
    const deadline = Date.now() + timeoutMs
    let last
    while (Date.now() < deadline) {
      try {
        const v = await this.eval(expression)
        if (v) return v
        last = v
      } catch (e) {
        last = String(e?.message ?? e)
      }
      await sleep(intervalMs)
    }
    throw new Error(`等待超时（${timeoutMs}ms）: ${expression}；最后值=${JSON.stringify(last)}`)
  }
  close() {
    try {
      this.ws?.close()
    } catch {
      /* ignore */
    }
  }
}

async function cdpTargets(port) {
  const res = await fetch(`http://127.0.0.1:${port}/json/list`)
  if (!res.ok) throw new Error('CDP /json/list HTTP ' + res.status)
  return await res.json()
}

async function waitTarget(port, predicate, timeoutMs = 25000) {
  const deadline = Date.now() + timeoutMs
  while (Date.now() < deadline) {
    try {
      const list = await cdpTargets(port)
      const t = list.find(predicate)
      if (t?.webSocketDebuggerUrl) return t
    } catch {
      /* not ready */
    }
    await sleep(250)
  }
  throw new Error('等待 CDP 目标超时')
}

/** 用 PowerShell + User32 枚举目标进程可见窗口样式（独立于页面自报状态）。 */
function windowStyles(pid) {
  const ps = `
[Console]::OutputEncoding = [Text.Encoding]::UTF8
Add-Type @"
using System;
using System.Text;
using System.Runtime.InteropServices;
public class W {
  public struct RECT { public int L, T, R, B; }
  public delegate bool EnumProc(IntPtr h, IntPtr l);
  [DllImport("user32.dll")] public static extern bool EnumWindows(EnumProc cb, IntPtr l);
  [DllImport("user32.dll")] public static extern uint GetWindowThreadProcessId(IntPtr h, out uint pid);
  [DllImport("user32.dll")] public static extern bool IsWindowVisible(IntPtr h);
  [DllImport("user32.dll", CharSet=CharSet.Unicode)] public static extern int GetWindowText(IntPtr h, StringBuilder sb, int n);
  [DllImport("user32.dll", EntryPoint="GetWindowLongPtrW")] public static extern IntPtr GetWindowLongPtr(IntPtr h, int idx);
  [DllImport("user32.dll")] public static extern bool GetWindowRect(IntPtr h, out RECT r);
  public static string List(uint target) {
    var sb = new StringBuilder();
    EnumWindows(delegate(IntPtr h, IntPtr l) {
      uint p; GetWindowThreadProcessId(h, out p);
      if (p == target && IsWindowVisible(h)) {
        var t = new StringBuilder(256); GetWindowText(h, t, 256);
        RECT r; GetWindowRect(h, out r);
        long style = (long)GetWindowLongPtr(h, -16);
        long ex = (long)GetWindowLongPtr(h, -20);
        string title = t.ToString().Replace("\\\\", "\\\\\\\\").Replace("\\"", "\\\\\\"");
        sb.AppendFormat("{{\\"title\\":\\"{0}\\",\\"style\\":{1},\\"exStyle\\":{2},\\"l\\":{3},\\"t\\":{4},\\"r\\":{5},\\"b\\":{6}}},", title, style, ex, r.L, r.T, r.R, r.B);
      }
      return true;
    }, IntPtr.Zero);
    return "[" + sb.ToString().TrimEnd(',') + "]";
  }
}
"@
[W]::List(${pid})
`
  const r = spawnSync('powershell.exe', ['-NoProfile', '-NonInteractive', '-Command', ps], {
    encoding: 'utf8',
    windowsHide: true,
    timeout: 15000,
  })
  if (r.status !== 0) throw new Error('窗口样式枚举失败: ' + (r.stderr || r.stdout || '').slice(0, 400))
  const txt = (r.stdout || '').trim()
  try {
    return JSON.parse(txt)
  } catch (e) {
    throw new Error('窗口样式 JSON 解析失败: ' + txt.slice(0, 400))
  }
}

function overlayWindowInfo(pid) {
  const wins = windowStyles(pid)
  const ov = wins.find((w) => String(w.title).includes('翻译选区')) || wins.find((w) => (w.r - w.l) >= 1000 && (w.b - w.t) >= 700 && !String(w.title).includes('SuperWare'))
  return { wins, overlay: ov || null }
}

// ---------- 3. 主流程 ----------
let child = null
let stage = null
let exitCode = 1
let hostLogs = ''
try {
  stage = stageRoot()
  record('staging 28 首方插件 + kernel + resources', stage.length === 28, { count: stage.length, root: STAGE })

  const port = await freePort()
  const childEnv = {
    ...process.env,
    OCT_ROOT: STAGE,
    OCT_OCTD_PATH: path.join(STAGE, 'kernel', 'octd.exe'),
    OCT_ENSURER_STUB: '1',
  }
  // R1（M6 停点 7 红项）：父进程若带 ELECTRON_RUN_AS_NODE（VS Code / 某些 IDE
  // 终端默认注入），Electron 会退化为纯 Node 模式、不起 GUI 且不暴露 CDP，
  // 冒烟必败。派生宿主前显式剔除，保证 ELECTRON_RUN_AS_NODE=1 环境下 7/7 PASS。
  delete childEnv.ELECTRON_RUN_AS_NODE
  child = spawn(electronExe, [`--remote-debugging-port=${port}`, mainJs], {
    cwd: REPO,
    env: childEnv,
    stdio: ['ignore', 'pipe', 'pipe'],
    windowsHide: false,
  })
  const cap = (d) => {
    hostLogs = (hostLogs + String(d)).slice(-8000)
  }
  child.stdout.on('data', cap)
  child.stderr.on('data', cap)

  const mainTarget = await waitTarget(port, (t) => t.type === 'page' && String(t.url).startsWith('file:'))
  const main = new CDP(mainTarget.webSocketDebuggerUrl)
  await main.connect()
  record('host 启动 + CDP 连接', true, { port, url: mainTarget.url })

  await main.waitFor("typeof window.octHost === 'object' && typeof window.octHost.rpc === 'function'", 20000)
  const status = await main.waitFor(
    "(async()=>{try{const s=await window.octHost.status();return s&&s.connected?s:null}catch{return null}})()",
    25000,
  )
  record('kernel 连接就绪（status.connected）', status?.connected === true, status)

  // plugin.list = 28（app 15 / tool 11 / overlay 2；M6 D1 纳入 netwatch）
  const plist = await main.waitFor(
    "(async()=>{try{const r=await window.octHost.rpc('plugin.list');const a=Array.isArray(r)?r:(r&&r.plugins)||[];return a.length>=28?{n:a.length,kinds:a.reduce((m,p)=>{m[p.kind]=(m[p.kind]||0)+1;return m},{})}:null}catch{return null}})()",
    20000,
  )
  record('plugin.list = 28（app 15 / tool 11 / overlay 2）', plist.n === 28 && plist.kinds?.app === 15 && plist.kinds?.tool === 11 && plist.kinds?.overlay === 2, plist)

  // 设置 13 面板（含 M 凭据）
  const panel = await main.eval(`(async()=>{
    location.hash = '#/settings/m';
    await new Promise(r=>setTimeout(r,300));
    const sec = document.querySelector('[data-sec="sett-m"]');
    return { hasPanel: !!sec, navCount: document.querySelectorAll('.sett-nav-item').length, text: document.body.innerText.includes('凭据列表') && document.body.innerText.includes('设置凭据') };
  })()`)
  record('设置面板 M「凭据」可开启（13 导航项）', panel.hasPanel && panel.navCount === 13 && panel.text, panel)

  // A2/E1：凭据 RPC 正负例 + 明文零泄露
  const secret = 'M6-SMOKE-PLAINTEXT-4c9e2b71'
  const secRes = await main.eval(`(async()=>{
    const secret=${JSON.stringify(secret)};
    const set = await window.octHost.rpc('host.secrets.set',{pluginId:'home',key:'SMOKE_TOKEN',value:secret});
    const list1 = await window.octHost.rpc('host.secrets.list',{});
    const rm = await window.octHost.rpc('host.secrets.remove',{pluginId:'home',key:'SMOKE_TOKEN'});
    const list2 = await window.octHost.rpc('host.secrets.list',{pluginId:'home'});
    let neg=null; try{await window.octHost.rpc('host.secrets.set',{pluginId:'home',key:'../bad',value:'v'})}catch(e){neg={code:e&&e.code,message:String(e&&e.message)}}
    // iframe/overlay 桥面必须拒绝宿主专属方法（即使 manifest 声明也不可越权）
    let frameDenied=null; let meta=null;
    try {
      meta = await window.octHost.frame.open('translate_overlay');
      try { await window.octHost.frame.rpc(meta.sessionId,'host.secrets.list',{}); } catch(e) { frameDenied={code:e&&e.code,message:String(e&&e.message)} }
    } finally { if (meta&&meta.sessionId) { try{await window.octHost.frame.close(meta.sessionId)}catch{} } }
    return { set, list1, rm, list2, neg, frameDenied, secret };
  })()`)
  await sleep(300)
  const leakedFiles = []
  const walk = (dir) => {
    for (const ent of fs.readdirSync(dir, { withFileTypes: true })) {
      if (ent.name === 'plugins' || ent.name === 'node_modules') continue
      const fp = path.join(dir, ent.name)
      if (ent.isDirectory()) walk(fp)
      else {
        try {
          if (fs.readFileSync(fp).includes(secret)) leakedFiles.push(fp)
        } catch {
          /* ignore */
        }
      }
    }
  }
  walk(STAGE)
  const secChecks = {
    setNoEcho: !JSON.stringify(secRes.set ?? '').includes(secret) && secRes.set?.set === true,
    listOnlyKey: Array.isArray(secRes.list1) && secRes.list1.some((r) => r.pluginId === 'home' && r.key === 'SMOKE_TOKEN' && r.set === true) && !JSON.stringify(secRes.list1).includes(secret),
    removed: secRes.rm?.set === false && Array.isArray(secRes.list2) && secRes.list2.length === 0,
    negRejected: !!secRes.neg,
    frameDenied:
      secRes.frameDenied?.code === -32005 ||
      /host-only-method|E_PERMISSION_DENIED/.test(String(secRes.frameDenied?.message ?? '')),
    noPlaintextOnDisk: leakedFiles.length === 0,
  }
  record('E1 凭据 RPC set→list(仅键名)→remove + 明文不回显/不落盘', Object.values(secChecks).every(Boolean), { checks: secChecks, frameDenied: secRes.frameDenied, leakedFiles })

  // A1：overlay 事件转发 + 选区显隐穿透链路
  const mainPid = child.pid
  await main.eval("window.octHost.win.closeOverlay('translate_overlay').catch(()=>{})")
  await sleep(700)
  await main.eval("window.octHost.win.openOverlay('translate_overlay')")
  const ovTarget = await waitTarget(port, (t) => t.type === 'page' && String(t.url).includes('/plugin/translate_overlay/'))
  const ov = new CDP(ovTarget.webSocketDebuggerUrl)
  await ov.connect()
  await ov.waitFor("typeof window.octOverlay === 'object' && typeof window.octOverlay.isInteractive === 'function'", 15000)
  // 页面加载后 sel.js 自动 begin：事件转发→选区交互→关闭穿透。
  await ov.waitFor("window.octOverlay.isInteractive().then(v=>v===true)", 12000)
  const snap = async (label) => {
    const interactive = await ov.eval('window.octOverlay.isInteractive()')
    const phase = await ov.eval('window.octOverlay.phase()')
    const styles = overlayWindowInfo(mainPid)
    const o = styles.overlay || {}
    return {
      label,
      interactive,
      phase,
      win: o
        ? {
            title: o.title,
            style: '0x' + (o.style >>> 0).toString(16),
            exStyle: '0x' + (o.exStyle >>> 0).toString(16),
            layered: ((o.exStyle >>> 0) & 0x80000) !== 0,
            topmost: ((o.exStyle >>> 0) & 0x8) !== 0,
            transparent: ((o.exStyle >>> 0) & 0x20) !== 0,
            rect: { l: o.l, t: o.t, r: o.r, b: o.b },
          }
        : null,
    }
  }
  const call = (method, params) =>
    main.eval(`window.octHost.rpc('plugin.call',{pluginId:'translate_overlay',method:${JSON.stringify(method)},params:${JSON.stringify(params ?? {})}})`)

  const sOpen = await snap('afterOpen(openOverlay+页面自动begin)')
  await call('begin', {})
  await sleep(150)
  const sBegin = await snap('afterBegin')
  await call('select', { rect: { x: 100, y: 120, w: 320, h: 160 } })
  await ov.waitFor("window.octOverlay.isInteractive().then(v=>v===false)", 6000)
  await sleep(150)
  const sSelect = await snap('afterSelect')
  const resState = await call('result', { text: 'hello', translation: '你好' })
  await sleep(200)
  const sResult = await snap('afterResult')
  const resetState = await call('reset', {})
  await sleep(250)
  const sReset = await snap('afterReset')
  if (MANUAL) {
    // 人工项：真实鼠标拖拽框选。进入选区交互态后暂停，等待用户真实拖拽并回车。
    await call('begin', {})
    await ov.waitFor("window.octOverlay.isInteractive().then(v=>v===true)", 6000)
    console.log('【人工复验】浮层已打开并切到可接收鼠标（穿透关闭）；请用真实鼠标左键拖拽框选 >4px，')
    console.log('  观察：拖拽时点击落窗、出现选区矩形；松开后浮层进入结果面板并恢复固定穿透。')
    const rl = await import('node:readline/promises')
    const q = rl.createInterface({ input: process.stdin, output: process.stdout })
    await q.question('完成真实拖拽后按回车结束并关闭宿主…')
    q.close()
  }
  await main.eval("window.octHost.win.closeOverlay('translate_overlay')")
  await sleep(800)
  let phaseAfterClose = 'unknown'
  try {
    phaseAfterClose = await main.eval("window.octHost.win.overlayPhase('translate_overlay')")
  } catch {
    /* ignore */
  }

  const ovChecks = {
    openPassthroughOff: sOpen.interactive === true,
    beginPassthroughOff: sBegin.interactive === true,
    selectPassthroughOn: sSelect.interactive === false,
    resultPassthroughOn: sResult.interactive === false && resState?.phase === 'result' && resState?.translation === '你好',
    resetPassthroughOn: sReset.interactive === false && resetState?.phase === 'idle',
    closePhaseIdle: phaseAfterClose === 'idle',
    // OS 级独立证据：交互期无 WS_EX_TRANSPARENT，恢复穿透后置位；置顶始终为真。
    overlayWindowTopmost: !!sOpen.win && sOpen.win.topmost === true,
    osTransparentToggles:
      sOpen.win?.transparent === false &&
      sBegin.win?.transparent === false &&
      sSelect.win?.transparent === true &&
      sResult.win?.transparent === true &&
      sReset.win?.transparent === true,
  }
  record('A1 overlay open→begin→(穿透关闭)→select→result→(穿透恢复)→reset', Object.values(ovChecks).every(Boolean), {
    checks: ovChecks,
    snapshots: [sOpen, sBegin, sSelect, sResult, sReset],
    phaseAfterClose,
  })
  main.close()
  ov.close()

  if (OUT) {
    fs.mkdirSync(path.dirname(path.resolve(REPO, OUT)), { recursive: true })
    fs.writeFileSync(path.resolve(REPO, OUT), JSON.stringify({ when: new Date().toISOString(), results }, null, 2))
    console.log(`证据 JSON: ${OUT}`)
  }
  exitCode = results.every((r) => r.ok) ? 0 : 1
} catch (err) {
  record('脚本执行异常', false, { error: String(err?.stack || err), hostLogsTail: hostLogs.slice(-1500) })
  exitCode = 1
} finally {
  try {
    if (child?.pid) {
      if (process.platform === 'win32') spawnSync('taskkill', ['/PID', String(child.pid), '/T', '/F'], { windowsHide: true })
      else child.kill('SIGKILL')
    }
  } catch {
    /* ignore */
  }
  if (!KEEP) {
    try {
      fs.rmSync(STAGE, { recursive: true, force: true })
    } catch {
      /* ignore */
    }
  }
  process.exit(exitCode)
}
