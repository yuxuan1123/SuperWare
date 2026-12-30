#!/usr/bin/env node
// tools/env-check/main.mjs：外部环境验收脚本（M6 D2；零第三方依赖，Node 22+）。
//
// 覆盖 M5/M6 未验项 251 / 242 / 243 / 244 / 255：
//   251 三 provider 真实推理（AVX2 / 权重 / venv 依赖 / OCTRUN_PYTHON）
//   242 oim 真实 TSF + librime/oimd
//   243 proxy 真实 Mihomo + 系统代理注册表
//   244 napi_rs_tool 真实业务 .node
//   255 人工 GUI 复验步骤（只打印步骤，不冒充自动 PASS）
//
// 规则：环境满足 → 跑验收 PASS/FAIL；环境缺失 → 显式 SKIP 并打印缺什么（绝不静默通过）；
// 退出码分层：0 = 全部 PASS（含 MANUAL 步骤打印）/ 1 = 有 FAIL / 2 = 有 SKIP（无 FAIL）。
// 用法：node tools/env-check/main.mjs [251|242|243|244|255|all] [--json]
import { spawnSync } from 'node:child_process'
import fs from 'node:fs'
import net from 'node:net'
import path from 'node:path'
import { fileURLToPath } from 'node:url'

const REPO = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..', '..')
const args = process.argv.slice(2)
const jsonOut = args.includes('--json')
const cmdArg = args.find((a) => !a.startsWith('-')) || 'all'

const rows = []
function row(item, status, detail, command) {
  rows.push({ item, status, detail, command })
}

function runCmd(file, argv, opts = {}) {
  const r = spawnSync(file, argv, {
    cwd: REPO,
    encoding: 'utf8',
    timeout: opts.timeout ?? 120000,
    env: { ...process.env, ...(opts.env || {}) },
    shell: opts.shell ?? false,
  })
  return { code: r.status ?? -1, out: `${r.stdout || ''}${r.stderr || ''}`.trim() }
}

function ps(script, timeout = 20000) {
  return runCmd('powershell', ['-NoProfile', '-NonInteractive', '-Command', script], { timeout })
}

function hasAvx2() {
  const r = ps(
    "Add-Type -TypeDefinition 'using System;using System.Runtime.InteropServices;public class CPUProbe{[DllImport(\"kernel32.dll\")]public static extern bool IsProcessorFeaturePresent(int f);}'; [CPUProbe]::IsProcessorFeaturePresent(40)",
  )
  return /True/i.test(r.out)
}

function findExe(names) {
  const exts = ['', '.exe', '.cmd', '.bat']
  for (const d of (process.env['PATH'] || '').split(path.delimiter)) {
    for (const n of names) {
      for (const e of exts) {
        const p = path.join(d, n + e)
        try {
          if (fs.existsSync(p) && fs.statSync(p).isFile()) return p
        } catch {
          /* ignore */
        }
      }
    }
  }
  return ''
}

function tcpReachable(host, port, ms = 800) {
  return new Promise((resolve) => {
    const s = net.connect({ host, port })
    const done = (ok) => {
      try {
        s.destroy()
      } catch {
        /* ignore */
      }
      resolve(ok)
    }
    s.setTimeout(ms, () => done(false))
    s.once('connect', () => done(true))
    s.once('error', () => done(false))
  })
}

// ---------- 251：三 provider 真实推理 ----------
function check251() {
  const missing = []
  const cmd = 'go test ./test/harness -run "TestOpusMt|TestSherpa|TestMossTts" -count=1'
  if (!hasAvx2()) missing.push('CPU AVX2（当前 CPU 不支持/未检测到）')
  const modelsRoot = (process.env['OCT_MODELS_ROOT'] || '').trim()
  if (!modelsRoot || !fs.existsSync(modelsRoot) || !fs.statSync(modelsRoot).isDirectory()) {
    missing.push('OCT_MODELS_ROOT 指向真实模型权重目录（本机与 CI 禁止加载 Hy-MT2 权重；三 provider 权重需自备）')
  }
  const py = (process.env['OCTRUN_PYTHON'] || '').trim()
  if (!py) {
    missing.push('OCTRUN_PYTHON（自备 venv 解释器路径；一见 USER-GUIDE §4.1）')
  } else if (!fs.existsSync(py)) {
    missing.push(`OCTRUN_PYTHON 指向的解释器不存在: ${py}`)
  } else {
    const deps = 'ctranslate2,sentencepiece,sherpa_onnx,numpy,soundfile,onnxruntime'
    const r = runCmd(py, ['-c', `import ${deps}`], { timeout: 60000 })
    if (r.code !== 0) missing.push(`venv 依赖缺失（需要 ${deps}；import 失败: ${r.out.slice(0, 240)}）`)
  }
  if (missing.length > 0) {
    row('251 三 provider 真实推理', 'SKIP', `缺: ${missing.join('；')}`, `$env:OCT_ENSURER_STUB='0'; ${cmd}`)
    return
  }
  const r = runCmd('go', cmd.split(' ').slice(2), { timeout: 600000, env: { OCT_ENSURER_STUB: '0' } })
  row('251 三 provider 真实推理', r.code === 0 ? 'PASS' : 'FAIL', r.code === 0 ? '真实推理验收命令通过' : r.out.slice(-400), `$env:OCT_ENSURER_STUB='0'; ${cmd}`)
}

// ---------- 242：oim 真实 TSF + librime/oimd ----------
async function check242() {
  const missing = []
  const exe = (process.env['OCT_OIMD_BIN'] || '').trim() || findExe(['oimd'])
  if (!exe || !fs.existsSync(exe)) missing.push('OCT_OIMD_BIN / PATH 中的 oimd（librime 输入法服务进程）')
  const dll = (process.env['OCT_TSF_DLL'] || '').trim()
  if (!dll || !fs.existsSync(dll)) missing.push('OCT_TSF_DLL（真实 TSF 输入法 DLL 路径）')
  const addr = (process.env['OCT_OIMD_ADDR'] || '127.0.0.1:7474').split(':')
  const up = await tcpReachable(addr[0], Number(addr[1] || 7474))
  if (!up) missing.push(`oimd 未监听 ${addr[0]}:${addr[1] || 7474}`)
  const cmd = 'go test ./test/harness -run "TestOim" -count=1'
  if (missing.length > 0) {
    row('242 oim 真实 TSF + librime', 'SKIP', `缺: ${missing.join('；')}`, cmd)
    return
  }
  const r = runCmd('go', ['test', './test/harness', '-run', 'TestOim', '-count=1'], { timeout: 300000 })
  row('242 oim 真实 TSF + librime', r.code === 0 ? 'PASS' : 'FAIL', r.code === 0 ? 'oim 验收链路通过' : r.out.slice(-400), cmd)
}

// ---------- 243：proxy 真实 Mihomo + 系统代理注册表 ----------
function check243() {
  const missing = []
  const mihomo = (process.env['OCT_MIHOMO_BIN'] || '').trim() || findExe(['mihomo'])
  if (!mihomo || !fs.existsSync(mihomo)) missing.push('OCT_MIHOMO_BIN / PATH 中的真实 mihomo 二进制')
  const reg = ps(
    "$p='HKCU:\\Software\\Microsoft\\Windows\\CurrentVersion\\Internet Settings'; if (Test-Path $p) { (Get-ItemProperty $p -ErrorAction Stop).ProxyEnable -ne $null } else { $false }",
  )
  if (reg.code !== 0 || !/True/i.test(reg.out)) {
    missing.push('HKCU 系统代理注册表读写权限（被本机安全策略拦截或非 Windows）')
  }
  const cmd = 'go test ./test/harness -run "TestProxy" -count=1'
  if (missing.length > 0) {
    row('243 proxy 真实 Mihomo + 注册表', 'SKIP', `缺: ${missing.join('；')}`, cmd)
    return
  }
  const r = runCmd('go', ['test', './test/harness', '-run', 'TestProxy', '-count=1'], { timeout: 300000 })
  row('243 proxy 真实 Mihomo + 注册表', r.code === 0 ? 'PASS' : 'FAIL', r.code === 0 ? 'proxy 验收链路通过' : r.out.slice(-400), cmd)
}

// ---------- 244：napi_rs_tool 真实业务 .node ----------
function check244() {
  const missing = []
  const mod = (process.env['OCT_REAL_NODE_MODULE'] || '').trim()
  if (!mod || !fs.existsSync(mod)) missing.push('OCT_REAL_NODE_MODULE（真实业务 .node 模块路径）')
  else if (!mod.toLowerCase().endsWith('.node')) missing.push(`OCT_REAL_NODE_MODULE 非 .node 文件: ${mod}`)
  const cmd = 'go test ./test/harness -run "TestNapiRsTool" -count=1'
  if (missing.length > 0) {
    row('244 napi_rs_tool 真实 .node', 'SKIP', `缺: ${missing.join('；')}`, cmd)
    return
  }
  const r = runCmd('go', ['test', './test/harness', '-run', 'TestNapiRsTool', '-count=1'], { timeout: 300000 })
  row('244 napi_rs_tool 真实 .node', r.code === 0 ? 'PASS' : 'FAIL', r.code === 0 ? '真实 .node 验收链路通过' : r.out.slice(-400), cmd)
}

// ---------- 255：人工 GUI 复验（打印步骤，不冒充自动 PASS） ----------
function check255() {
  const steps = [
    '1) 自动化回归：$env:ELECTRON_RUN_AS_NODE=$null; just host-smoke（期望 7/7 PASS）',
    '2) 真实鼠标拖拽框选：node tools\\host-smoke\\cdp-smoke.mjs --manual，随后在 overlay 覆盖层拖拽框选，回车退出',
    '3) 跨屏真实取色：启动宿主后触发 translate_overlay/colorpicker 取样，在副屏点击取样点并核对颜色',
    '4) 真实锁屏：screenlock lock {dryRun:false} 后确认可解锁（注意会锁定当前桌面会话）',
    '5) 多窗口 z 序视觉层级：检查 overlay/topmost/面板与主窗层级（U-1）',
  ]
  row('255 人工 GUI 复验', 'MANUAL', steps.join(' | '), 'node tools\\host-smoke\\cdp-smoke.mjs --manual')
}

async function main() {
  const want = (k) => cmdArg === 'all' || cmdArg === k
  if (want('251')) check251()
  if (want('242')) await check242()
  if (want('243')) check243()
  if (want('244')) check244()
  if (want('255')) check255()

  if (jsonOut) {
    console.log(JSON.stringify({ rows }, null, 2))
  } else {
    console.log('item\tstatus\tdetail')
    for (const r of rows) {
      console.log(`${r.item}\t${r.status}\t${r.detail}`)
    }
    console.log('\n可复制复验命令：')
    for (const r of rows) {
      if (r.command) console.log(`  [${r.item}] ${r.command}`)
    }
  }
  const hasFail = rows.some((r) => r.status === 'FAIL')
  const hasSkip = rows.some((r) => r.status === 'SKIP')
  process.exit(hasFail ? 1 : hasSkip ? 2 : 0)
}

main().catch((e) => {
  console.error('env-check 内部错误:', e)
  process.exit(1)
})
