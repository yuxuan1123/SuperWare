// store/kernel.ts：内核状态镜像（§2.3 第 5 条：UI 状态以内核广播为准，
// UI 不自行推断进程状态；§12.5 末行：UI 只发意图）。
// 数据来源：主进程转发的内核事件 + 重连后的 state-resync 重放。
import { create } from 'zustand'

export interface KernelState {
  connected: boolean
  port: number | null
  plugins: unknown[]
  stats: unknown | null
  init: () => () => void
}

export const useKernelStore = create<KernelState>((set) => ({
  connected: false,
  port: null,
  plugins: [],
  stats: null,
  init: () => {
    const off = window.octHost.onEvent((ev) => {
      if (ev.source === 'host' && ev.type === 'kernel.status') {
        const d = ev.data as { connected: boolean; port: number }
        set({ connected: d.connected, port: d.port })
        return
      }
      if (ev.source === 'host' && ev.type === 'state-resync') {
        const d = ev.data as { plugins: unknown[]; stats: unknown }
        set({ plugins: d.plugins ?? [], stats: d.stats ?? null, connected: true })
        return
      }
      if (ev.type === 'plugin.state' || ev.type === 'plugin.health') {
        // 状态以广播为准：事件到达即触发重拉（B 段最小实现）。
        void window.octHost
          .rpc('plugin.list')
          .then((plugins) => set({ plugins: plugins as unknown[] }))
          .catch(() => {})
      }
    })
    void window.octHost
      .rpc('plugin.list')
      .then((plugins) => set({ plugins: plugins as unknown[] }))
      .catch(() => {})
    void window.octHost
      .rpc('kernel.stats')
      .then((stats) => set({ stats }))
      .catch(() => {})
    return off
  },
}))
