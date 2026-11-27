// frame.test.ts（Vitest）：会话签发、白名单过滤（精确/前缀通配/未声明/
// 未知会话拒绝）、loadUiDecl 读取、审计落盘内容断言。
import { existsSync, mkdirSync, readFileSync, rmSync, writeFileSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { join } from 'node:path'
import { afterEach, beforeEach, describe, expect, it } from 'vitest'
import { initAudit, type AuditRecord } from './audit'
import { compileWhitelist, FrameRegistry, loadUiDecl } from './frame'

let root: string

beforeEach(() => {
  root = join(tmpdir(), `superware-frame-${Date.now()}-${Math.random().toString(36).slice(2)}`)
  mkdirSync(join(root, 'plugins', 'oct.demo'), { recursive: true })
  mkdirSync(join(root, 'plugins', 'oct.wide'), { recursive: true })
  writeFileSync(
    join(root, 'plugins', 'oct.demo', 'manifest.json'),
    JSON.stringify({
      id: 'oct.demo',
      ui: { entry: 'ui/index.html', bridgeMethods: ['plugin.call', 'plugin.list'] },
    }),
  )
  writeFileSync(
    join(root, 'plugins', 'oct.wide', 'manifest.json'),
    JSON.stringify({
      id: 'oct.wide',
      ui: { entry: 'ui/w.html', bridgeMethods: ['plugin.*'], sandbox: { allowSameOrigin: true } },
    }),
  )
})

afterEach(() => {
  rmSync(root, { recursive: true, force: true })
})

function makeRegistry(): FrameRegistry {
  return new FrameRegistry(root, () => 'http://127.0.0.1:51917')
}

describe('compileWhitelist（对齐 oct-frame）', () => {
  it('精确命中 / 前缀通配 / 未声明拒绝 / 空规则跳过', () => {
    const exact = compileWhitelist(['plugin.call', ''])
    expect(exact('plugin.call')).toBe(true)
    expect(exact('plugin.call.deep')).toBe(false) // 精确规则不含前缀语义
    expect(exact('kernel.stats')).toBe(false)
    const prefix = compileWhitelist(['plugin.*'])
    expect(prefix('plugin.anything')).toBe(true)
    expect(prefix('plugin.call.deep')).toBe(true) // 前缀通配
    expect(prefix('kernel.stats')).toBe(false)
  })
})

describe('FrameRegistry', () => {
  it('issueSession：子 token 24B hex（48 字符）且唯一', () => {
    const reg = makeRegistry()
    const a = reg.issueSession('oct.demo')
    const b = reg.issueSession('oct.demo')
    if ('error' in a || 'error' in b) throw new Error('issueSession 失败')
    expect(a.session.sessionId).toMatch(/^[0-9a-f]{48}$/)
    expect(a.session.sessionId).not.toBe(b.session.sessionId)
    expect(a.src).toBe('http://127.0.0.1:51917/plugin/oct.demo/index.html')
  })

  it('filter：精确命中 / 前缀通配 / 未声明拒绝 / 未知会话拒绝', () => {
    const reg = makeRegistry()
    const a = reg.issueSession('oct.demo')
    const w = reg.issueSession('oct.wide')
    if ('error' in a || 'error' in w) throw new Error('issueSession 失败')
    expect(reg.filter(a.session.sessionId, 'plugin.call').ok).toBe(true)
    expect(reg.filter(a.session.sessionId, 'plugin.list').ok).toBe(true)
    const denied = reg.filter(a.session.sessionId, 'kernel.stats')
    expect(denied.ok).toBe(false)
    if (!denied.ok) expect(denied.reason).toBe('method-not-in-whitelist')
    expect(reg.filter(w.session.sessionId, 'plugin.start').ok).toBe(true) // plugin.* 通配
    const unknown = reg.filter('deadbeef', 'plugin.call')
    expect(unknown.ok).toBe(false)
    if (!unknown.ok) expect(unknown.reason).toBe('unknown-session')
  })

  it('drop 后会话不可用', () => {
    const reg = makeRegistry()
    const a = reg.issueSession('oct.demo')
    if ('error' in a) throw new Error('issueSession 失败')
    reg.drop(a.session.sessionId)
    expect(reg.filter(a.session.sessionId, 'plugin.call').ok).toBe(false)
  })

  it('loadUiDecl：缺 ui 声明 → 保守默认（全禁 + 默认 entry）', () => {
    mkdirSync(join(root, 'plugins', 'oct.noui'), { recursive: true })
    writeFileSync(
      join(root, 'plugins', 'oct.noui', 'manifest.json'),
      JSON.stringify({ id: 'oct.noui' }),
    )
    const decl = loadUiDecl(root, 'oct.noui')
    expect(decl.bridgeMethods).toEqual([])
    expect(decl.entry).toBe('ui/index.html')
    expect(decl.allowSameOrigin).toBe(false)
  })
})

describe('audit（§14.1 host-audit.jsonl）', () => {
  it('追加写：ok/denied/unknown-session 三行落盘', () => {
    const audit = initAudit(root)
    const rec: AuditRecord = {
      ts: Date.now(),
      pluginId: 'oct.demo',
      sessionId: 's1',
      method: 'plugin.call',
      result: 'ok',
    }
    audit(rec)
    audit({ ...rec, method: 'kernel.stats', result: 'denied' })
    audit({ ...rec, sessionId: 'x', result: 'unknown-session' })
    const file = join(root, 'state', 'logs', 'host-audit.jsonl')
    expect(existsSync(file)).toBe(true)
    const lines = readFileSync(file, 'utf-8').trim().split('\n')
    expect(lines).toHaveLength(3)
    expect(JSON.parse(lines[1]!).result).toBe('denied')
    expect(JSON.parse(lines[1]!).method).toBe('kernel.stats')
  })
})
