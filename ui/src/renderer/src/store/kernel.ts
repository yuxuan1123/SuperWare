// store/kernel.ts：内核状态镜像（§2.3 第 5 条：UI 状态以内核广播为准，
// UI 不自行推断进程状态；§12.5 末行：UI 只发意图）。
// 数据来源：主进程转发的内核事件 + 重连后的 state-resync 重放。
import { create } from 'zustand'

/** plugin.health 事件（§6.5-3：busy_undeclared 等诊断，E 段 J 面板数据源）。 */
export interface HealthEvent {
  pluginId: string
  status: string
  method?: string
  inflightMs?: number
  thresholdMs?: number
}

/** 热键冲突（§12.5 E_HOTKEY_CONFLICT；F 段 L 面板标红数据源）。 */
export interface HotkeyConflict {
  pluginId: string
  hotkeyId: string
  combo: string
  reason: string
}

/** plugin.list 摘要（§5.6：id,name,kind,type,state,loadMode；depsState 为
 *  registry.list 聚合面字段，部分面板兼容使用，可选）。 */
export interface PluginSummary {
  id: string
  name: string
  kind?: string
  type?: string
  state?: string
  loadMode?: string
  depsState?: string
}

/**
 * U-2 分类口径（2026-12-03 拍板，1.0 旧项目同源）：
 * - 侧边栏 = 仅 kind==='app'（apps）；
 * - 设置「工具」分组 = 仅 kind==='tool'（tools）；
 * - overlay 不进侧栏与工具分组，只在管理面（E/H 面板，plugins 全量）可见。
 * 过滤在 store 层派生，渲染层禁止再撒 if（用户拍板）。
 */
export function classify(list: PluginSummary[]): { apps: PluginSummary[]; tools: PluginSummary[] } {
  return {
    apps: list.filter((p) => p.kind === 'app'),
    tools: list.filter((p) => p.kind === 'tool'),
  }
}

export interface KernelState {
  connected: boolean
  port: number | null
  /** plugin.list 全量镜像（管理面 E/H 面板数据源，含 overlay）。 */
  plugins: PluginSummary[]
  /** 侧边栏可见集：kind==='app'（U-2 拍板）。 */
  apps: PluginSummary[]
  /** 设置「工具」分组：kind==='tool'（U-2 拍板）。 */
  tools: PluginSummary[]
  stats: unknown | null
  /** 最近 plugin.health 事件（≤50 条，新在前；J 面板诊断源）。 */
  healthEvents: HealthEvent[]
  /** 最近一次热键注册冲突清单（§12.5；L 面板标红）。 */
  hotkeyConflicts: HotkeyConflict[]
  init: () => () => void
  /** 重拉 plugin.list 镜像（安装/卸载等意图后手动刷新，M4 G 段）。 */
  refreshPlugins: () => void
  /** 写热键冲突清单（L 面板编辑后主进程广播；M4 G 段）。 */
  setHotkeyConflicts: (c: HotkeyConflict[]) => void
}

/** 落库统一入口：plugins 全量 + apps/tools 派生（U-2 拍板，禁止渲染层散写 if）。 */
export function pluginSlice(raw: unknown[]): Pick<KernelState, 'plugins' | 'apps' | 'tools'> {
  const plugins = raw as PluginSummary[]
  return { plugins, ...classify(plugins) }
}

export const useKernelStore = create<KernelState>((set) => ({
  connected: false,
  port: null,
  plugins: [],
  apps: [],
  tools: [],
  stats: null,
  healthEvents: [],
  hotkeyConflicts: [],
  init: () => {
    const off = window.octHost.onEvent((ev) => {
      if (ev.source === 'host' && ev.type === 'kernel.status') {
        const d = ev.data as { connected: boolean; port: number }
        set({ connected: d.connected, port: d.port })
        return
      }
      if (ev.source === 'host' && ev.type === 'state-resync') {
        const d = ev.data as { plugins: unknown[]; stats: unknown }
        set(pluginSlice(d.plugins ?? []))
        set({ connected: true, stats: d.stats ?? null })
        return
      }
      if (ev.source === 'host' && ev.type === 'hotkeys.conflicts') {
        set({ hotkeyConflicts: (ev.data as HotkeyConflict[]) ?? [] })
        return
      }
      if (ev.type === 'plugin.health') {
        const d = ev.data as HealthEvent
        set((s) => ({ healthEvents: [d, ...s.healthEvents].slice(0, 50) }))
        return
      }
      if (ev.type === 'plugin.state') {
        // 状态以广播为准：事件到达即触发重拉（B 段最小实现）。
        void window.octHost
          .rpc('plugin.list')
          .then((plugins) => set(pluginSlice(plugins as unknown[])))
          .catch(() => {})
      }
    })
    void window.octHost
      .rpc('plugin.list')
      .then((plugins) => set(pluginSlice(plugins as unknown[])))
      .catch(() => {})
    void window.octHost
      .rpc('kernel.stats')
      .then((stats) => set({ stats }))
      .catch(() => {})
    // M4 H 段修复：主动查询连接状态（事件可能早于本订阅而错过）。
    void window.octHost
      .status()
      .then((s) => set({ connected: s.connected, port: s.port }))
      .catch(() => {})
    return off
  },
  refreshPlugins: () => {
    void window.octHost
      .rpc('plugin.list')
      .then((plugins) => set(pluginSlice(plugins as unknown[])))
      .catch(() => {})
  },
  setHotkeyConflicts: (c) => set({ hotkeyConflicts: c }),
}))
