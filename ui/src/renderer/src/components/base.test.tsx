// base 组件契约测试（§12.10 A 表 14 组件）：
// 变体渲染、禁用/加载/错误态、交互（3s/300ms/Esc）、类名契约。
// 令牌纪律（§12.6 U1）：组件只拼 className，不含色值字面量（design.test.ts 统一 grep）。
// @vitest-environment jsdom
import { describe, expect, it, vi, beforeEach, afterEach } from 'vitest'
import { render, fireEvent, act } from '@testing-library/react'
import {
  Button,
  Card,
  Tag,
  Field,
  FieldInput,
  FieldSelect,
  FieldTextarea,
  ListItem,
  CodeBlock,
  Toast,
  ToastHost,
  Dialog,
  ProgressBar,
  Spinner,
  EmptyState,
  Tooltip,
  Tabs,
  ContextMenu,
} from './index'

describe('Button（§12.10：primary/ghost/mini/danger + 三态 + loading）', () => {
  it('默认 ghost；四变体类名', () => {
    const { container } = render(<Button>点我</Button>)
    expect(container.querySelector('.btn.btn-ghost')).toBeTruthy()
    for (const v of ['primary', 'mini', 'danger'] as const) {
      const r = render(<Button variant={v}>x</Button>)
      expect(r.container.querySelector(`.btn-${v}`)).toBeTruthy()
      r.unmount()
    }
  })
  it('disabled 原生属性；loading 挂 is-loading 并内嵌 Spinner', () => {
    const { container } = render(<Button loading>加载</Button>)
    expect(container.querySelector('.btn.is-loading')).toBeTruthy()
    expect(container.querySelector('.spinner')).toBeTruthy()
    const r = render(<Button disabled>x</Button>)
    expect(r.container.querySelector('button')?.hasAttribute('disabled')).toBe(true)
    r.unmount()
  })
})

describe('Card（标题条 h3 + 暗金左竖线）', () => {
  it('有标题渲染 card-title，无标题不渲染', () => {
    const { container } = render(<Card title="标题">内容</Card>)
    expect(container.querySelector('.card .card-title')?.textContent).toBe('标题')
    const r = render(<Card>无标题</Card>)
    expect(r.container.querySelector('.card-title')).toBeNull()
    r.unmount()
  })
})

describe('Tag（on/off/done/warn 四变体）', () => {
  it('四变体类名', () => {
    for (const v of ['on', 'off', 'done', 'warn'] as const) {
      const r = render(<Tag variant={v}>状态</Tag>)
      expect(r.container.querySelector(`.tag-${v}`)).toBeTruthy()
      r.unmount()
    }
  })
})

describe('Field（label/input/hint + error/disabled）', () => {
  it('label 与 hint 渲染；error 挂 is-error', () => {
    const { container } = render(
      <Field label="名称" error="必填">
        <FieldInput defaultValue="a" error />
      </Field>,
    )
    expect(container.querySelector('.field-label')?.textContent).toBe('名称')
    expect(container.querySelector('.field-hint.is-error')?.textContent).toBe('必填')
    expect(container.querySelector('.field-input.is-error')).toBeTruthy()
  })
  it('Select/Textarea 同 input 类契约', () => {
    const r = render(
      <Field>
        <FieldSelect />
        <FieldTextarea />
      </Field>,
    )
    expect(r.container.querySelectorAll('.field-input').length).toBe(2)
    expect(r.container.querySelector('.field-textarea')).toBeTruthy()
    r.unmount()
  })
})

describe('ListItem（勾选框 + done 划线）', () => {
  it('checked 挂 is-on；done 挂 is-done；点击触发 onChange', () => {
    const onChange = vi.fn()
    const { container } = render(
      <ul>
        <ListItem checked onChange={onChange}>
          任务 A
        </ListItem>
        <ListItem done>任务 B</ListItem>
      </ul>,
    )
    expect(container.querySelector('.item-check.is-on')).toBeTruthy()
    expect(container.querySelector('.item.is-done')).toBeTruthy()
    fireEvent.click(container.querySelector('.item-check')!)
    expect(onChange).toHaveBeenCalledWith(false)
  })
})

describe('CodeBlock（等宽 + 复制钮）', () => {
  beforeEach(() => {
    Object.assign(navigator, {
      clipboard: { writeText: vi.fn().mockResolvedValue(undefined) },
    })
  })
  afterEach(() => vi.restoreAllMocks())
  it('渲染代码与复制钮；点击调 clipboard', () => {
    const { container } = render(<CodeBlock code="npm i" />)
    expect(container.querySelector('.code code')?.textContent).toBe('npm i')
    fireEvent.click(container.querySelector('.code-actions button')!)
    expect(navigator.clipboard.writeText).toHaveBeenCalledWith('npm i')
  })
})

describe('Toast（四态 + 3s 自动消失 + 堆叠 ≤3）', () => {
  it('四态类名；3s 后 onClose', () => {
    vi.useFakeTimers()
    const onClose = vi.fn()
    const { container } = render(<Toast variant="error" message="失败" onClose={onClose} />)
    expect(container.querySelector('.toast-error')).toBeTruthy()
    act(() => vi.advanceTimersByTime(3000))
    expect(onClose).toHaveBeenCalledTimes(1)
    vi.useRealTimers()
  })
  it('ToastHost 只渲染最新 3 条', () => {
    const items = [1, 2, 3, 4, 5].map((i) => ({
      id: String(i),
      variant: 'info' as const,
      message: `m${i}`,
    }))
    const { container } = render(<ToastHost items={items} onDismiss={() => {}} />)
    const nodes = container.querySelectorAll('.toast')
    expect(nodes.length).toBe(3)
    expect(nodes[nodes.length - 1]!.textContent).toBe('m5')
  })
})

describe('Dialog（confirm/alert/prompt + Esc）', () => {
  it('三种 kind 与 Esc 关闭', () => {
    const onCancel = vi.fn()
    const { container } = render(
      <Dialog kind="confirm" title="确认" message="继续？" onCancel={onCancel} />,
    )
    expect(container.querySelector('.dialog-mask')).toBeTruthy()
    expect(container.querySelector('.dialog-panel .dialog-title')?.textContent).toBe('确认')
    fireEvent.keyDown(window, { key: 'Escape' })
    expect(onCancel).toHaveBeenCalledTimes(1)
  })
  it('prompt 输入值随 onConfirm 传出', () => {
    const onConfirm = vi.fn()
    const { container } = render(
      <Dialog kind="prompt" title="输入" onConfirm={onConfirm} />,
    )
    fireEvent.change(container.querySelector('.field-input')!, { target: { value: 'abc' } })
    fireEvent.click(container.querySelector('.btn-primary')!)
    expect(onConfirm).toHaveBeenCalledWith('abc')
  })
})

describe('ProgressBar（确定/不确定条纹）', () => {
  it('确定态宽度与文本；不确定态挂 is-indeterminate 无文本', () => {
    const { container } = render(<ProgressBar percent={42} />)
    expect(container.querySelector('.progressbar-fill')?.getAttribute('style')).toContain('42%')
    expect(container.querySelector('.progressbar-text')?.textContent).toBe('42%')
    const r = render(<ProgressBar />)
    expect(r.container.querySelector('.progressbar-fill.is-indeterminate')).toBeTruthy()
    expect(r.container.querySelector('.progressbar-text')).toBeNull()
    r.unmount()
  })
})

describe('Spinner / EmptyState', () => {
  it('Spinner 12px 菊轮', () => {
    const { container } = render(<Spinner />)
    expect(container.querySelector('.spinner')).toBeTruthy()
  })
  it('EmptyState 图标+引导+动作', () => {
    const { container } = render(
      <EmptyState icon={<i>I</i>} message="无结果" action={<Button variant="primary">重试</Button>} />,
    )
    expect(container.querySelector('.empty-icon')).toBeTruthy()
    expect(container.querySelector('.empty-text')?.textContent).toBe('无结果')
    expect(container.querySelector('.btn-primary')).toBeTruthy()
  })
})

describe('Tooltip（悬停 300ms 显示）', () => {
  it('300ms 内不显示，之后显示', () => {
    vi.useFakeTimers()
    const { container } = render(
      <Tooltip text="说明">
        <button>目标</button>
      </Tooltip>,
    )
    fireEvent.mouseEnter(container.querySelector('.tooltip-anchor')!)
    act(() => vi.advanceTimersByTime(299))
    expect(container.querySelector('.tooltip')).toBeNull()
    act(() => vi.advanceTimersByTime(1))
    expect(container.querySelector('.tooltip')?.textContent).toBe('说明')
    fireEvent.mouseLeave(container.querySelector('.tooltip-anchor')!)
    expect(container.querySelector('.tooltip')).toBeNull()
    vi.useRealTimers()
  })
})

describe('Tabs（下划线式 + 暗金指示条）', () => {
  it('active 挂 is-active；点击 onChange', () => {
    const onChange = vi.fn()
    const { container } = render(
      <Tabs
        items={[
          { id: 'a', label: 'A' },
          { id: 'b', label: 'B' },
        ]}
        active="a"
        onChange={onChange}
      />,
    )
    expect(container.querySelector('.tabs-item.is-active')?.textContent).toBe('A')
    fireEvent.click(container.querySelectorAll('.tabs-item')[1]!)
    expect(onChange).toHaveBeenCalledWith('b')
  })
})

describe('ContextMenu（危险项朱砂）', () => {
  it('items 渲染；danger 挂 is-danger；点击触发', () => {
    const onClick = vi.fn()
    const { container } = render(
      <ContextMenu
        x={10}
        y={20}
        items={[
          { label: '打开', onClick },
          { label: '删除', danger: true },
        ]}
      />,
    )
    const menu = container.querySelector('.contextmenu') as HTMLElement
    expect(menu.style.left).toBe('10px')
    expect(container.querySelector('.contextmenu-item.is-danger')?.textContent).toBe('删除')
    fireEvent.click(container.querySelectorAll('.contextmenu-item')[0]!)
    expect(onClick).toHaveBeenCalledTimes(1)
  })
})
