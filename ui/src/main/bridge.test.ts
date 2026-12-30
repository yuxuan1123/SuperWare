// bridge.test.ts：M6 A1/A2 行为用例——事件归属过滤 + 宿主凭据面隔离。
import { describe, expect, it, vi } from 'vitest'

vi.mock('electron', () => ({
  dialog: { showOpenDialog: vi.fn() },
  ipcMain: { handle: vi.fn() },
}))
vi.mock('./tray', () => ({ touchRecent: vi.fn() }))

import { dispatchFrameRpc, HOST_ONLY_RPC, pluginEventFrame, RPC_WHITELIST } from './bridge'

describe('pluginEventFrame：按插件归属过滤内核事件（M6 A1）', () => {
  const evOwn = { source: 'translate_overlay', type: 'translate.select.begin', data: { phase: 'selecting' } }
  const evOther = { source: 'home', type: 'translate.select.begin', data: {} }
  const evKernel = { source: 'kernel', type: 'kernel.notice', data: {} }

  it('本插件事件转为标准桥 evt 帧', () => {
    expect(pluginEventFrame(evOwn, 'translate_overlay')).toEqual({
      t: 'evt',
      name: 'translate.select.begin',
      data: { phase: 'selecting' },
    })
  })

  it('其他插件/内核事件一律丢弃（不广播越权）', () => {
    expect(pluginEventFrame(evOther, 'translate_overlay')).toBeNull()
    expect(pluginEventFrame(evKernel, 'translate_overlay')).toBeNull()
    expect(pluginEventFrame(evOwn, 'home')).toBeNull()
  })

  it('空 type 丢弃', () => {
    expect(pluginEventFrame({ source: 'translate_overlay', type: '', data: null }, 'translate_overlay')).toBeNull()
  })
})

describe('宿主凭据 RPC 面隔离（M6 E1/A2）', () => {
  it('宿主专属方法不进 RPC_WHITELIST（win:rpc 插件子窗不可用）', () => {
    for (const m of HOST_ONLY_RPC) expect(RPC_WHITELIST.has(m)).toBe(false)
    expect([...HOST_ONLY_RPC].sort()).toEqual([
      'host.secrets.list',
      'host.secrets.remove',
      'host.secrets.set',
    ])
  })

  it('iframe/overlay 桥即使白名单放行也拒绝，审计只落键名不含 value', async () => {
    const audit = vi.fn()
    const deps = {
      frames: {
        get: () => ({ pluginId: 'translate_overlay', sessionId: 's1' }),
        filter: () => ({ ok: true }),
        drop: vi.fn(),
      },
      audit,
      kernel: { rpc: vi.fn() },
    } as never
    await expect(
      dispatchFrameRpc(deps, 's1', 'host.secrets.set', {
        pluginId: 'home',
        key: 'CHECKIN_TOKEN',
        value: 'TOP-SECRET-VALUE',
      }),
    ).rejects.toMatchObject({ code: -32_005 })
    expect(audit).toHaveBeenCalledTimes(1)
    const rec = audit.mock.calls[0]?.[0] as { result?: string; detail?: { key?: string } }
    expect(rec.result).toBe('denied')
    expect(JSON.stringify(rec)).not.toContain('TOP-SECRET-VALUE')
    expect(rec.detail?.key).toBe('CHECKIN_TOKEN')
  })
})
