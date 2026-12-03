// Palette.test.tsx：浮层层叠契约（U-1 b，2026-12-03 拍板）。
// 打开 → .palette-mask + .palette-pop 同时在 DOM（浮层覆盖内容区 iframe 层，
// z 数值契约由 z-tokens.test.ts 保证：palette 100 > content 0）；
// 关闭（Esc）→ 浮层卸载，iframe 层恢复可见。
// @vitest-environment jsdom
import { describe, expect, it, beforeEach, type Mock } from 'vitest'
import { render, act } from '@testing-library/react'
import { Palette } from './Palette'

beforeEach(() => {
  ;(window as unknown as { octHost: unknown }).octHost = {
    palette: { list: ((): Promise<never[]> => Promise.resolve([])) as Mock },
  }
})

describe('Palette 浮层（U-1 b：palette 打开遮内容、关闭恢复）', () => {
  it('打开时 mask 与 pop 同时在 DOM（盖住内容区 iframe）', async () => {
    let r!: ReturnType<typeof render>
    await act(async () => {
      r = render(<Palette onClose={() => {}} />)
    })
    expect(r.container.querySelector('.palette-mask')).toBeTruthy()
    expect(r.container.querySelector('.palette-pop')).toBeTruthy()
    await act(async () => {
      r.unmount()
    })
  })

  it('Esc 关闭后浮层卸载（iframe 层恢复可见，DOM 无残留）', async () => {
    let r!: ReturnType<typeof render>
    await act(async () => {
      r = render(
        <Palette
          onClose={() => {
            r.unmount()
          }}
        />,
      )
    })
    expect(r.container.querySelector('.palette-pop')).toBeTruthy()
    await act(async () => {
      // 原生 KeyboardEvent 派发到 document，冒泡至 window（Palette 原生监听 keydown）。
      document.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true }))
    })
    expect(r.container.querySelector('.palette-pop')).toBeNull()
    expect(r.container.querySelector('.palette-mask')).toBeNull()
  })
})
