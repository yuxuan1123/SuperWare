// Home.test.tsx：shanhe12 背景轮换逻辑（按日取模 12，同日稳定）。
// SHANHE 由 import.meta.glob 在构建期拉平，vitest 下同样生效（fs.allow 已放开
// 仓库根），断言只针对轮换映射，不依赖具体图片内容。
// @vitest-environment jsdom
import { describe, expect, it } from 'vitest'
import { render, screen } from '@testing-library/react'
import { Home, pickShanhe } from './Home'

describe('pickShanhe 按日轮换', () => {
  it('12 天映射到 12 张且循环稳定', () => {
    const got = Array.from({ length: 24 }, (_, i) => pickShanhe(i + 1))
    expect(got.every((g) => g !== null)).toBe(true)
    // 每 12 天一个循环。
    for (let d = 1; d <= 12; d++) {
      expect(got[d - 1]).toBe(got[d + 11])
    }
  })
})

describe('Home 渲染', () => {
  it('标题 + 引导 + 快捷入口就位', () => {
    render(<Home onOpenSettings={() => {}} onOpenPalette={() => {}} />)
    expect(screen.getByText('SuperWare 宿主')).toBeTruthy()
    expect(screen.getByText(/选中左侧插件/)).toBeTruthy()
    expect(screen.getByText('打开设置')).toBeTruthy()
    expect(screen.getByText('命令面板 Ctrl+K')).toBeTruthy()
  })
})
