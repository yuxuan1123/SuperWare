// netwatch —— 网络维护插件：每秒 ping 一次默认网关，记录断连时段，滚动保留一周。
//
// 设计要点：
//   1) 插件进程常驻（manifest load_mode=always + recycle.background_tasks=true），
//      setInterval 每秒异步 spawn 一次系统 ping；ping 走子进程不阻塞 SDK 的 stdin 读循环，
//      心跳（ping/pong 快路径）不受影响。
//   2) 网关优先用用户覆盖（state 内 config.json），否则自动探测：
//      Windows 依次试 `route print 0.0.0.0` / `ipconfig`，Unix 试 `route -n get default`。
//   3) 状态机 unknown → online/offline。连续 CONSEC_FAIL 次失败才判断连（避免单次丢包误报），
//      断连开始时间取第一次失败时刻；恢复时补全 end/durationMs。
//   4) 记录落 OCT_PLUGIN_DATA/events.json，写前顺带 prune 掉一周前的事件；
//      另有 10 分钟定时 prune，保证即使长期无断连也会清理。
//   5) stdout 只走 NDJSON（官方 SDK 接管，§11.3），诊断一律走 stderr + 文件日志。
//   6) M6 D1：协议重接官方 SDK（require('./oct-sdk')，零协议帧）；状态翻转时
//      经 channel.emit("netwatch.event") 广播 down/up 事件（宿主/其他插件可订阅）。
'use strict';

const fs = require('fs');
const path = require('path');
const { spawn, execFile } = require('child_process');
const sdk = require('./oct-sdk');

const DATA = process.env.OCT_PLUGIN_DATA || path.join(__dirname, 'data');
const CONFIG_PATH = path.join(DATA, 'config.json');
const EVENTS_PATH = path.join(DATA, 'events.json');
const STATUS_PATH = path.join(DATA, 'status.json');
const LOG_PATH = path.join(DATA, 'netwatch.log');
const BOOT_PATH = path.join(DATA, 'boot.log');

const INTERVAL_MS = 1000;          // 每秒 ping 一次
const PING_TIMEOUT_MS = 2500;      // 单次 ping 硬超时（防挂起）
const PING_ARGS_WIN = ['-n', '1', '-w', '1500'];
const PING_ARGS_UNIX = ['-c', '1', '-W', '1'];
const CONSEC_FAIL = 2;             // 连续失败次数阈值
const KEEP_DAYS = 7;               // 记录保留一周
const PRUNE_TICK_MS = 10 * 60 * 1000;
const WIN = process.platform === 'win32';

// ---- 启动留痕 ------------------------------------------------------------
try {
  fs.mkdirSync(DATA, { recursive: true });
  fs.appendFileSync(BOOT_PATH,
    `${new Date().toISOString()} boot pid=${process.pid} node=${process.version} data=${DATA}\n`);
} catch (e) { /* 数据目录不可写时不影响主流程 */ }

function log(msg) {
  try { fs.appendFileSync(LOG_PATH, `${new Date().toISOString()} ${msg}\n`); } catch (e) {}
  try { process.stderr.write(`[netwatch] ${msg}\n`); } catch (e) {}
}
function emitEvent(type, data) {
  try { Promise.resolve(sdk.channel.emit(type, data || {})).catch(() => {}); } catch (e) {}
}
function logTail(lines = 6) {
  try {
    const rows = fs.readFileSync(LOG_PATH, 'utf8').trim().split(/\r?\n/);
    return rows.slice(-lines).join(' | ');
  } catch (e) { return ''; }
}
function writeJsonAtomic(p, obj) {
  const tmp = p + '.tmp';
  fs.writeFileSync(tmp, JSON.stringify(obj, null, 2), 'utf8');
  fs.renameSync(tmp, p);
}
function readJson(p, fallback) {
  try { return JSON.parse(fs.readFileSync(p, 'utf8')); } catch (e) { return fallback; }
}

// ---- 配置（网关覆盖） ----------------------------------------------------
let config = readJson(CONFIG_PATH, { gateway: '' });
function saveConfig() {
  try { writeJsonAtomic(CONFIG_PATH, config); } catch (e) { log('saveConfig failed: ' + e.message); }
}

// ---- 事件存储 ------------------------------------------------------------
let store = readJson(EVENTS_PATH, { version: 1, events: [] });
if (!store || !Array.isArray(store.events)) store = { version: 1, events: [] };

const WEEK_MS = KEEP_DAYS * 24 * 3600 * 1000;
function prune() {
  const cutoff = Date.now() - WEEK_MS;
  const before = store.events.length;
  // 未闭合事件（end=null）用 start 判断是否过期；过期的一并丢弃。
  store.events = store.events.filter(e => (e.start || 0) >= cutoff);
  if (store.events.length !== before) saveEvents();
}
function saveEvents() {
  try {
    pruneInPlace();
    writeJsonAtomic(EVENTS_PATH, store);
  } catch (e) { log('saveEvents failed: ' + e.message); }
}
function pruneInPlace() {
  const cutoff = Date.now() - WEEK_MS;
  store.events = store.events.filter(e => (e.start || 0) >= cutoff);
}

// ---- 运行时状态 ----------------------------------------------------------
const rt = {
  gateway: '',        // 当前生效网关
  gatewaySource: '',  // 'config' | 'auto' | ''
  state: 'unknown',   // 'unknown' | 'online' | 'offline'
  since: Date.now(),  // 当前状态起始时刻
  failStreak: 0,
  downSince: 0,       // 第一次失败的时刻（断连事件 start）
  openEvent: null,    // 当前未闭合的断连事件（重启后从 store 载入）
  probes: 0,
  fails: 0,
  lastCheck: 0,
  lastRtt: null,
  inFlight: false,
  detecting: false,
};

// 重启后若存在未闭合事件，接回它（恢复时补 end，而不是新建一条）。
(function loadOpenEvent() {
  for (let i = store.events.length - 1; i >= 0; i--) {
    if (store.events[i].end == null) { rt.openEvent = store.events[i]; rt.state = 'offline'; rt.since = rt.openEvent.start || Date.now(); break; }
  }
})();

// ---- 网关探测 ------------------------------------------------------------
function validIp(s) { return /^(\d{1,3}\.){3}\d{1,3}$/.test(s || ''); }

function run(cmd, args, timeout = 5000) {
  return new Promise((resolve) => {
    let child;
    try { child = execFile(cmd, args, { windowsHide: true, timeout, maxBuffer: 1 << 20 }); }
    catch (e) { return resolve(''); }
    let out = '';
    try { child.stdout.on('data', d => { out += d.toString('utf8'); }); } catch (e) {}
    child.on('error', () => resolve(''));
    child.on('close', () => resolve(out));
  });
}

function parseGateway(out) {
  if (!out) return '';
  const lines = out.split(/\r?\n/);
  // route print / netstat -rn：0.0.0.0 0.0.0.0 <gw> ...
  for (const line of lines) {
    const m = line.match(/^\s*0\.0\.0\.0\s+0\.0\.0\.0\s+(\d+\.\d+\.\d+\.\d+)\s+/);
    if (m && validIp(m[1]) && !/^0\.0\.0\.0$/.test(m[1])) return m[1];
  }
  // ipconfig：默认网关 / Default Gateway 后跟 IP
  const m2 = out.match(/(?:默认网关|Default Gateway)[^\r\n:]*[:：]\s*(\d+\.\d+\.\d+\.\d+)/i);
  if (m2 && validIp(m2[1]) && !/^0\.0\.0\.0$/.test(m2[1])) return m2[1];
  // 兜住 route print 的其它版式（网关列不一定紧邻掩码）
  for (const line of lines) {
    const m3 = line.match(/^\s*0\.0\.0\.0\s+.*?\s+(\d+\.\d+\.\d+\.\d+)\s+/);
    if (m3 && validIp(m3[1]) && !/^0\.0\.0\.0$/.test(m3[1])) return m3[1];
  }
  return '';
}

// configEpoch：用户覆盖（set_gateway）递增；并发自动探测完成后若 epoch 已变
// 则丢弃本次结果，避免早期 set_gateway 被在途自动探测覆盖（M6 D1 竞态修复）。
let configEpoch = 0;

async function detectGateway() {
  const epoch = configEpoch;
  if (config.gateway && validIp(config.gateway)) {
    rt.gateway = config.gateway; rt.gatewaySource = 'config';
    return rt.gateway;
  }
  const candidates = WIN
    ? [['route', ['print', '0.0.0.0']], ['ipconfig', []]]
    : [['route', ['-n', 'get', 'default']], ['netstat', ['-rn']]];
  for (const [cmd, args] of candidates) {
    const gw = parseGateway(await run(cmd, args));
    if (configEpoch !== epoch) {
      if (config.gateway && validIp(config.gateway)) {
        rt.gateway = config.gateway; rt.gatewaySource = 'config';
        return rt.gateway;
      }
      return '';
    }
    if (gw) {
      rt.gateway = gw; rt.gatewaySource = 'auto';
      log(`gateway detected: ${gw} (via ${cmd})`);
      return gw;
    }
  }
  if (configEpoch === epoch) { rt.gateway = ''; rt.gatewaySource = ''; }
  log('gateway detection failed');
  return '';
}

// ---- ping ---------------------------------------------------------------
function doPing(gw) {
  return new Promise((resolve) => {
    const args = (WIN ? PING_ARGS_WIN : PING_ARGS_UNIX).concat([gw]);
    let child;
    try { child = spawn('ping', args, { stdio: ['ignore', 'pipe', 'ignore'], windowsHide: true }); }
    catch (e) { return resolve({ online: false, rtt: null }); }
    let out = '';
    let done = false;
    const finish = (online, rtt) => {
      if (done) return; done = true;
      try { clearTimeout(timer); } catch (e) {}
      resolve({ online, rtt });
    };
    try { child.stdout.on('data', d => { if (out.length < 8192) out += d.toString('latin1'); }); } catch (e) {}
    child.on('error', () => finish(false, null));
    child.on('close', (code) => {
      const m = out.match(/(?:时间|time)[=<]\s*(\d+)\s*ms/i);
      const rtt = m ? Number(m[1]) : null;
      finish(code === 0, rtt);
    });
    const timer = setTimeout(() => { try { child.kill(); } catch (e) {} finish(false, null); }, PING_TIMEOUT_MS);
  });
}

async function probeOnce() {
  if (rt.inFlight) return null;
  rt.inFlight = true;
  try {
    let gw = rt.gateway;
    if (!gw) gw = await detectGateway();
    if (!gw) { log('no gateway, skip probe'); return null; }
    const r = await doPing(gw);
    rt.probes++;
    rt.lastCheck = Date.now();
    if (r.online) rt.lastRtt = r.rtt;
    if (!r.online) rt.fails++;
    applyResult(r.online, r.rtt);
    return { ok: true, gateway: gw, online: r.online, rttMs: r.rtt, at: rt.lastCheck };
  } finally { rt.inFlight = false; }
}

// ---- 状态机：只在翻转时记事件 -------------------------------------------
function openDown(at) {
  const ev = { id: `${at}-${rt.gateway}`, start: at, end: null, durationMs: 0, gateway: rt.gateway };
  store.events.push(ev);
  rt.openEvent = ev;
  rt.state = 'offline';
  rt.since = at;
  saveEvents();
  log(`DOWN gateway=${rt.gateway} at=${new Date(at).toISOString()}`);
  emitEvent('netwatch.event', { kind: 'down', gateway: rt.gateway, at });
}
function closeDown(at) {
  const ev = rt.openEvent;
  if (ev) {
    ev.end = at;
    ev.durationMs = Math.max(0, at - (ev.start || at));
    saveEvents();
    log(`UP gateway=${rt.gateway} at=${new Date(at).toISOString()} durationMs=${ev.durationMs}`);
    emitEvent('netwatch.event', { kind: 'up', gateway: rt.gateway, at, durationMs: ev.durationMs });
  }
  rt.openEvent = null;
  rt.state = 'online';
  rt.since = at;
  saveStatus();
}

function applyResult(online, rtt) {
  const now = Date.now();
  if (online) {
    rt.failStreak = 0;
    if (rt.state === 'offline') { closeDown(now); return; }
    if (rt.state === 'unknown') { rt.state = 'online'; rt.since = now; saveStatus(); }
    return;
  }
  rt.failStreak++;
  if (rt.state === 'offline') return;            // 已断连，事件开着，不重复记
  if (rt.failStreak === 1) { rt.downSince = now; return; }  // 第一次失败只记时刻
  if (rt.failStreak >= CONSEC_FAIL) { openDown(rt.downSince || now); rt.downSince = 0; }
}

function saveStatus() {
  const snap = {
    gateway: rt.gateway, gatewaySource: rt.gatewaySource,
    state: rt.state, since: rt.since,
    probes: rt.probes, fails: rt.fails,
    lastCheck: rt.lastCheck, lastRtt: rt.lastRtt,
    updatedAt: Date.now(),
  };
  try { writeJsonAtomic(STATUS_PATH, snap); } catch (e) {}
}

// ---- RPC ----------------------------------------------------------------
function stats() {
  const now = Date.now();
  const cutoff = now - WEEK_MS;
  const week = store.events.filter(e => (e.start || 0) >= cutoff);
  let downMs = 0;
  for (const e of week) {
    const start = e.start || now;
    const end = e.end == null ? now : e.end;
    downMs += Math.max(0, end - start);
  }
  const longest = week.reduce((mx, e) => {
    const start = e.start || now;
    const end = e.end == null ? now : e.end;
    return Math.max(mx, Math.max(0, end - start));
  }, 0);
  return {
    weekEvents: week.length,
    weekDownMs: downMs,
    weekLongestMs: longest,
    sinceMs: now - rt.since,
  };
}

function statusPayload() {
  const s = stats();
  return {
    ok: true,
    gateway: rt.gateway,
    gatewaySource: rt.gatewaySource,
    state: rt.state,
    stateSince: rt.since,
    stateForMs: s.sinceMs,
    lastCheck: rt.lastCheck,
    lastRttMs: rt.lastRtt,
    probes: rt.probes,
    fails: rt.fails,
    keepDays: KEEP_DAYS,
    intervalMs: INTERVAL_MS,
    week: { events: s.weekEvents, downMs: s.weekDownMs, longestMs: s.weekLongestMs },
    recent: store.events.slice(-8).map(e => ({
      id: e.id, start: e.start, end: e.end,
      durationMs: e.end == null ? Math.max(0, Date.now() - (e.start || Date.now())) : e.durationMs,
      gateway: e.gateway, ongoing: e.end == null,
    })),
  };
}

const methods = {
  async status() { return statusPayload(); },

  events(params) {
    const p = params || {};
    const days = Math.max(1, Math.min(KEEP_DAYS, Number(p.days) > 0 ? Number(p.days) : KEEP_DAYS));
    const limit = Math.max(1, Math.min(500, Number(p.limit) > 0 ? Number(p.limit) : 100));
    const cutoff = Date.now() - days * 24 * 3600 * 1000;
    const list = store.events.filter(e => (e.start || 0) >= cutoff).slice(-limit).map(e => ({
      id: e.id, start: e.start, end: e.end,
      durationMs: e.end == null ? Math.max(0, Date.now() - (e.start || Date.now())) : e.durationMs,
      gateway: e.gateway, ongoing: e.end == null,
    }));
    return { ok: true, days, count: list.length, events: list };
  },

  async set_gateway(params) {
    const gw = String((params && params.gateway) || '').trim();
    if (gw && !validIp(gw)) return { ok: false, error: '网关需为 IPv4 地址，如 192.168.1.1' };
    config.gateway = gw;
    configEpoch++;
    saveConfig();
    rt.gateway = ''; rt.gatewaySource = '';
    const detected = await detectGateway();
    const r = detected ? await doPing(detected) : { online: false, rtt: null };
    return { ok: !!detected, gateway: detected, online: r.online, rttMs: r.rtt, auto: !gw };
  },

  async ping_now() {
    const r = await probeOnce();
    if (!r) return { ok: false, error: '网关未就绪，请稍后重试', log: logTail() };
    return r;
  },

  clear() {
    store.events = [];
    rt.openEvent = null;
    saveEvents();
    return { ok: true, cleared: true };
  },

  ping() { return { ok: true, pong: true }; },
};

// ---- 启动 ---------------------------------------------------------------
(async function start() {
  await detectGateway();
  // 先探一次，尽快确定初始状态
  await probeOnce();
  setInterval(() => { void probeOnce(); }, INTERVAL_MS);
  setInterval(prune, PRUNE_TICK_MS);
  log('started gateway=' + (rt.gateway || '(none)') + ' keepDays=' + KEEP_DAYS);
})();

for (const [method, fn] of Object.entries(methods)) {
  sdk.register(method, (params) => fn(params));
}
sdk.run({}, () => {});
