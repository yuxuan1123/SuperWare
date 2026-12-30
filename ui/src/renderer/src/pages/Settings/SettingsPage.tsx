// SettingsPage：设置导航壳（§12.4 末行：导航、data-sec 锚点、路由全部由
// sections.ts 经 sectionsgen 派生，禁止手写第二份清单）。
// 导航项图标：§12.13 导航 12 枚（A–L 一一对应，G 段接线）+ M6 A2 的 M「凭据」（lock）。
// 路由：#/settings/{a..m}（hash 与内部 state 双同步）；面板懒加载。
import React, { lazy, useEffect, useState } from 'react'
import {
  DATASEC,
  DEFAULT_ROUTE,
  NAV_ITEMS,
  ROUTES,
  SECTIONS,
} from '../../../generated/sections-derived'
import { Icon } from '../../components'

const PANEL_LAZY: Record<string, React.LazyExoticComponent<React.ComponentType>> = {
  Deps: lazy(() => import('./panels/Deps').then((m) => ({ default: m.Deps }))),
  GlobalPolicy: lazy(() => import('./panels/GlobalPolicy').then((m) => ({ default: m.GlobalPolicy }))),
  PerPluginPolicy: lazy(() => import('./panels/PerPluginPolicy').then((m) => ({ default: m.PerPluginPolicy }))),
  SidebarOrder: lazy(() => import('./panels/SidebarOrder').then((m) => ({ default: m.SidebarOrder }))),
  PluginList: lazy(() => import('./panels/PluginList').then((m) => ({ default: m.PluginList }))),
  PluginSettings: lazy(() => import('./panels/PluginSettings').then((m) => ({ default: m.PluginSettings }))),
  PluginDeps: lazy(() => import('./panels/PluginDeps').then((m) => ({ default: m.PluginDeps }))),
  InstalledLibs: lazy(() => import('./panels/InstalledLibs').then((m) => ({ default: m.InstalledLibs }))),
  Functions: lazy(() => import('./panels/Functions').then((m) => ({ default: m.Functions }))),
  Health: lazy(() => import('./panels/Health').then((m) => ({ default: m.Health }))),
  ModelsMemory: lazy(() => import('./panels/ModelsMemory').then((m) => ({ default: m.ModelsMemory }))),
  Hotkeys: lazy(() => import('./panels/Hotkeys').then((m) => ({ default: m.Hotkeys }))),
  Credentials: lazy(() => import('./panels/Credentials').then((m) => ({ default: m.Credentials }))),
}

function routeFromHash(): string {
  const hash = window.location.hash.replace(/^#/, '')
  return ROUTES[hash] ? hash : DEFAULT_ROUTE
}

export function SettingsPage(): React.JSX.Element {
  const [route, setRoute] = useState<string>(routeFromHash)
  useEffect(() => {
    const onHash = (): void => setRoute(routeFromHash())
    window.addEventListener('hashchange', onHash)
    return () => window.removeEventListener('hashchange', onHash)
  }, [])

  const navigate = (r: string): void => {
    setRoute(r)
    window.location.hash = r
  }

  const active = SECTIONS.find((s) => s.route === route)
  const Panel = PANEL_LAZY[ROUTES[route] ?? '']
  return (
    <div className="sett-layout">
      <nav className="sett-nav" aria-label="设置面板">
        {NAV_ITEMS.map((item) => (
          <button
            key={item.id}
            type="button"
            className={`sett-nav-item${item.route === route ? ' is-active' : ''}`}
            onClick={() => navigate(item.route)}
          >
            <Icon name={item.icon} size={16} />
            <span>{item.nav}</span>
          </button>
        ))}
      </nav>
      <section className="sett-panel" data-sec={active ? DATASEC[active.id] : undefined}>
        <React.Suspense fallback={<p className="welcome-text">加载面板…</p>}>
          {Panel ? <Panel /> : <p className="welcome-text">未知面板</p>}
        </React.Suspense>
      </section>
    </div>
  )
}
