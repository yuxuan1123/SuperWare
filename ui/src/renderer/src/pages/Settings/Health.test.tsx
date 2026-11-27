// Health 面板契约测试（§12.4 J + §6.5-3）：三源结构——
// kernel.stats 概览数值、plugin.list 明细表、busy 合规诊断；
// E_BUSY_UNDECLARED（busy_undeclared 事件）必须标红可见（用户三点盯紧②）。
// @vitest-environment jsdom
import { describe, expect, it, beforeEach, afterEach } from 'vitest'
import { render, screen, cleanup } from '@testing-library/react'
import { Health } from './panels/Health'
import { useKernelStore } from '../../store/kernel'

afterEach(cleanup)

describe('Health 面板（§12.4 J）', () => {
  beforeEach(() => {
    useKernelStore.setState({
      stats: null,
      plugins: [],
      healthEvents: [],
    })
  })

  it('内核概览：kernel.stats 四数值渲染', () => {
    useKernelStore.setState({
      stats: { plugins: 3, running: 2, crashes24h: 1, memBytes: 8 * 1024 * 1024 },
    })
    render(<Health />)
    expect(screen.getByText('3')).toBeTruthy() // 登记插件
    expect(screen.getByText('2')).toBeTruthy() // 运行中
    expect(screen.getByText('1')).toBeTruthy() // 24h 崩溃
    expect(screen.getByText('8.0 MB')).toBeTruthy() // 内核内存
  })

  it('插件明细：plugin.list 的 state/loadMode/depsState 入表', () => {
    useKernelStore.setState({
      plugins: [
        { id: 'hello-go', name: 'hello-go', state: 'running', loadMode: 'lazy', depsState: 'ok' },
        { id: 'demo', name: 'demo', state: 'stopped', loadMode: 'auto', depsState: 'missing' },
      ],
    })
    render(<Health />)
    expect(screen.getAllByRole('columnheader').map((h) => h.textContent)).toContain('loadMode')
    expect(screen.getByText('running')).toBeTruthy()
    expect(screen.getByText('missing')).toBeTruthy()
  })

  it('busy 合规诊断：busy_undeclared 事件标红可见（.health-violation + warn Tag）', () => {
    useKernelStore.setState({
      healthEvents: [
        {
          pluginId: 'hello-go',
          status: 'busy_undeclared',
          method: 'hello.slow',
          inflightMs: 3210,
          thresholdMs: 1000,
        },
      ],
    })
    const { container } = render(<Health />)
    expect(screen.getByText('busy_undeclared')).toBeTruthy()
    expect(screen.getByText('hello-go')).toBeTruthy()
    expect(screen.getByText('3210 ms')).toBeTruthy()
    expect(screen.getByText('1000 ms')).toBeTruthy()
    const violationRows = container.querySelectorAll('.health-violation')
    expect(violationRows.length).toBeGreaterThanOrEqual(1)
  })

  it('无违规：显示空态文案而非标红行', () => {
    useKernelStore.setState({
      healthEvents: [{ pluginId: 'x', status: 'heartbeat_ok' }],
    })
    const { container } = render(<Health />)
    expect(screen.getByText('无违规：所有在途调用均声明 busy 或未超阈值')).toBeTruthy()
    expect(container.querySelectorAll('.health-violation')).toHaveLength(0)
  })
})
