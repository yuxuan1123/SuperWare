// SettingsPage 契约测试（§12.4；M6 A2 授权扩为 A–M 13 项）：导航、data-sec 锚点、hash 路由、
// 四处派生与 sections.ts 单源一致（E 段三点盯紧①的 renderer 侧断言）。
// @vitest-environment jsdom
import { describe, expect, it, vi, beforeAll, afterEach } from 'vitest'
import { render, fireEvent, waitFor, screen, cleanup } from '@testing-library/react'
import { SettingsPage } from './SettingsPage'
import {
  DATASEC,
  NAV_ITEMS,
  ROUTES,
  SECTIONS,
  deriveMainTitle,
  deriveSubWindowTitle,
} from '../../../generated/sections-derived'

// 预载 12 面板模块（进入模块缓存）：lazy(() => import(...)) 在渲染时同步
// resolve，避免模块在 vitest 环境 teardown 之后才开始加载的竞态。
import './panels/Deps'
import './panels/GlobalPolicy'
import './panels/PerPluginPolicy'
import './panels/SidebarOrder'
import './panels/PluginList'
import './panels/PluginSettings'
import './panels/PluginDeps'
import './panels/InstalledLibs'
import './panels/Functions'
import './panels/Health'
import './panels/ModelsMemory'
import './panels/Hotkeys'
import './panels/Credentials'

afterEach(cleanup)

beforeAll(() => {
  Object.assign(window, {
    octHost: {
      settings: {
        get: vi.fn(async () => ''),
        set: vi.fn(async () => true),
      },
      manifest: { read: vi.fn(async () => null) },
      rpc: vi.fn(async () => ({})),
      onEvent: vi.fn(() => () => {}),
    },
  })
})

describe('SettingsPage 导航壳', () => {
  it('sections.ts 单源：13 项 A–M，四处派生一致', () => {
    expect(SECTIONS).toHaveLength(13)
    expect(NAV_ITEMS).toHaveLength(13)
    expect(Object.keys(ROUTES)).toHaveLength(13)
    expect(Object.keys(DATASEC)).toHaveLength(13)
    for (const s of SECTIONS) {
      expect(ROUTES[s.route]).toBe(s.panel)
      expect(DATASEC[s.id]).toBe(`sett-${s.id.toLowerCase()}`)
    }
  })

  it('导航渲染 13 项，默认路由 A（Deps），data-sec=sett-a', async () => {
    window.location.hash = ''
    render(<SettingsPage />)
    await waitFor(() => {
      expect(screen.getByRole('button', { name: '插件健康' })).toBeTruthy()
    })
    for (const item of NAV_ITEMS) {
      expect(screen.getByRole('button', { name: item.nav })).toBeTruthy()
    }
    await waitFor(() => {
      expect(document.querySelector('[data-sec="sett-a"]')).toBeTruthy()
    })
  })

  it('点击「插件健康」→ data-sec=sett-j + hash=#/settings/j', async () => {
    render(<SettingsPage />)
    fireEvent.click(screen.getByRole('button', { name: '插件健康' }))
    await waitFor(() => {
      expect(window.location.hash).toBe('#/settings/j')
    })
    await waitFor(() => {
      expect(document.querySelector('[data-sec="sett-j"]')).toBeTruthy()
    })
  })

  it('hashchange 反向驱动路由（浏览器前进/后退）', async () => {
    window.location.hash = '#/settings/e'
    render(<SettingsPage />)
    await waitFor(() => {
      expect(document.querySelector('[data-sec="sett-e"]')).toBeTruthy()
    })
  })

  it('主窗标题派生：默认 + 面板标题后缀；子窗标题按 section id', () => {
    expect(deriveMainTitle()).toContain('SuperWare')
    expect(deriveMainTitle('插件健康')).toContain('插件健康')
    expect(deriveSubWindowTitle('J')).toContain('插件健康')
    expect(deriveSubWindowTitle('')).toBe(deriveMainTitle())
  })
})
