// Credentials.test.tsx：M6 A2 凭据面板行为——列表/设置不回显/提交清空/删除。
// @vitest-environment jsdom
import { afterEach, beforeAll, describe, expect, it, vi } from 'vitest'
import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react'
import { Credentials } from './Credentials'

interface Row {
  pluginId: string
  key: string
  set: boolean
  updatedAt?: string
}
const rows: Row[] = [
  { pluginId: 'home', key: 'CHECKIN_TOKEN', set: true, updatedAt: '2026-12-30T00:00:00Z' },
]
let listData: Row[] = [...rows]
const calls: Array<{ method: string; params?: unknown }> = []

beforeAll(() => {
  Object.assign(window, {
    octHost: {
      rpc: vi.fn(async (method: string, params?: unknown) => {
        calls.push({ method, params })
        if (method === 'host.secrets.list') return listData
        if (method === 'host.secrets.set') {
          const p = params as { pluginId: string; key: string }
          listData = [...listData, { pluginId: p.pluginId, key: p.key, set: true }]
          return { pluginId: p.pluginId, key: p.key, set: true }
        }
        if (method === 'host.secrets.remove') {
          const p = params as { pluginId: string; key: string }
          listData = listData.filter((r) => !(r.pluginId === p.pluginId && r.key === p.key))
          return { pluginId: p.pluginId, key: p.key, set: false }
        }
        return null
      }),
    },
  })
})

afterEach(() => {
  cleanup()
  calls.length = 0
  listData = [...rows]
})

describe('Credentials 面板（M6 A2 / E1）', () => {
  it('列出键名与已设置，不显示值；设置后清空输入且提示不回显；删除生效', async () => {
    render(<Credentials />)
    await waitFor(() => expect(screen.getByText('CHECKIN_TOKEN')).toBeTruthy())
    expect(screen.getByText('已设置')).toBeTruthy()

    const pluginInput = screen.getByPlaceholderText('插件 ID（如 home）') as HTMLInputElement
    const keyInput = screen.getByPlaceholderText('键名（如 CHECKIN_TOKEN）') as HTMLInputElement
    const valueInput = screen.getByPlaceholderText('凭据值（不回显）') as HTMLInputElement
    expect(valueInput.type).toBe('password')

    fireEvent.change(pluginInput, { target: { value: 'proxy' } })
    fireEvent.change(keyInput, { target: { value: 'NODE_SECRET' } })
    fireEvent.change(valueInput, { target: { value: 'PLAINTEXT-SHOULD-NEVER-SHOW' } })
    fireEvent.click(screen.getByRole('button', { name: '设置' }))

    await waitFor(() => expect(screen.getByText(/已保存：proxy\/NODE_SECRET/)).toBeTruthy())
    expect(valueInput.value).toBe('')
    expect(document.body.textContent).not.toContain('PLAINTEXT-SHOULD-NEVER-SHOW')
    expect(calls.some((c) => c.method === 'host.secrets.set')).toBe(true)

    // 删除新增行。
    const delButtons = screen.getAllByRole('button', { name: '删除' })
    const lastDel = delButtons[delButtons.length - 1]
    if (!lastDel) throw new Error('缺少删除按钮')
    fireEvent.click(lastDel)
    await waitFor(() => expect(screen.getByText(/已删除：proxy\/NODE_SECRET/)).toBeTruthy())
    expect(calls.some((c) => c.method === 'host.secrets.remove')).toBe(true)
    expect(screen.queryByText('NODE_SECRET')).toBeNull()
  })
})
