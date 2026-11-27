// app 组件契约测试（§12.10 C 表：PluginCard/SettingsSection/StatusBar/
// HotkeyEditor/PaletteItem/OverlayFrame）。
// @vitest-environment jsdom
import React from 'react'
import { describe, expect, it, vi } from 'vitest'
import { render, fireEvent } from '@testing-library/react'
import {
  PluginCard,
  SettingsSection,
  SettingsRow,
  StatusBar,
  HotkeyEditor,
  normalizeCombo,
  PaletteItem,
  OverlayFrame,
} from './index'

describe('PluginCard（侧栏项）', () => {
  it('icon+名称+状态 Tag+悬停操作按钮', () => {
    const onStart = vi.fn()
    const { container } = render(<PluginCard name="Oct Demo" status="on" onStart={onStart} />)
    expect(container.querySelector('.plugin-card-name')?.textContent).toBe('Oct Demo')
    expect(container.querySelector('.tag-on')).toBeTruthy()
    fireEvent.click(container.querySelector('.plugin-actions button')!)
    expect(onStart).toHaveBeenCalledTimes(1)
  })
})

describe('SettingsSection（sett-head/sett-row/sett-btn）', () => {
  it('骨架类名契约', () => {
    const { container } = render(
      <SettingsSection title="依赖源">
        <SettingsRow name="镜像地址" desc="npm/pypi 镜像">
          <button className="sett-ctl">修改</button>
        </SettingsRow>
      </SettingsSection>,
    )
    expect(container.querySelector('.sett-head')?.textContent).toBe('依赖源')
    expect(container.querySelector('.sett-title')?.textContent).toBe('镜像地址')
    expect(container.querySelector('.sett-desc')?.textContent).toBe('npm/pypi 镜像')
    expect(container.querySelector('.sett-btn .sett-ctl')).toBeTruthy()
  })
})

describe('StatusBar（三格 + 内核状态点）', () => {
  it('健康/异常状态点与三格', () => {
    const ok = render(<StatusBar kernelHealthy pluginSummary="2/3 运行中" version="2.0.0" />)
    expect(ok.container.querySelector('.status-dot.is-healthy')).toBeTruthy()
    expect(ok.container.querySelector('.tag-on')).toBeTruthy()
    expect(ok.container.querySelector('.statusbar-center')?.textContent).toBe('2/3 运行中')
    expect(ok.container.querySelector('.statusbar-right')?.textContent).toBe('2.0.0')
    ok.unmount()
    const bad = render(<StatusBar kernelHealthy={false} pluginSummary="内核离线" version="2.0.0" />)
    expect(bad.container.querySelector('.status-dot.is-error')).toBeTruthy()
    expect(bad.container.querySelector('.tag-warn')).toBeTruthy()
    bad.unmount()
  })
})

describe('HotkeyEditor（捕获归一化 + 冲突标红）', () => {
  it('normalizeCombo 归一化顺序 Ctrl>Alt>Shift', () => {
    const e = {
      ctrlKey: true,
      altKey: true,
      shiftKey: false,
      key: 'k',
    } as React.KeyboardEvent
    expect(normalizeCombo(e)).toBe('Ctrl+Alt+K')
    expect(normalizeCombo({ shiftKey: true, ctrlKey: false, altKey: false, key: ' ' } as React.KeyboardEvent)).toBe(
      'Shift+Space',
    )
  })
  it('捕获按键回填；conflict 挂 is-conflict + E_HOTKEY_CONFLICT 文案', () => {
    const onChange = vi.fn()
    const { container } = render(<HotkeyEditor value="Ctrl+K" onChange={onChange} />)
    const box = container.querySelector('.hotkey-editor')!
    fireEvent.keyDown(box, { key: 'j', ctrlKey: true })
    expect(onChange).toHaveBeenCalledWith('Ctrl+J')
    const r = render(<HotkeyEditor value="Ctrl+K" conflict />)
    expect(r.container.querySelector('.hotkey-editor.is-conflict')).toBeTruthy()
    expect(r.container.querySelector('.field-hint.is-error')?.textContent).toContain('E_HOTKEY_CONFLICT')
    r.unmount()
  })
})

describe('PaletteItem（命令面板项）', () => {
  it('命令名+插件名+快捷键徽', () => {
    const onSelect = vi.fn()
    const { container } = render(
      <PaletteItem command="打开面板" pluginId="oct.demo" shortcut="Ctrl+K" onSelect={onSelect} />,
    )
    expect(container.querySelector('.palette-command')?.textContent).toBe('打开面板')
    expect(container.querySelector('.palette-plugin')?.textContent).toBe('oct.demo')
    expect(container.querySelector('.palette-shortcut')?.textContent).toBe('Ctrl+K')
    fireEvent.click(container.querySelector('.palette-item')!)
    expect(onSelect).toHaveBeenCalledTimes(1)
  })
})

describe('OverlayFrame（相位状态）', () => {
  it('phase 类名枚举', () => {
    const { container, rerender } = render(<OverlayFrame phase="mounting" />)
    expect(container.querySelector('.overlay-frame.phase-mounting')).toBeTruthy()
    rerender(<OverlayFrame phase="ready" />)
    expect(container.querySelector('.overlay-frame.phase-ready')).toBeTruthy()
    rerender(<OverlayFrame phase="closing" />)
    expect(container.querySelector('.overlay-frame.phase-closing')).toBeTruthy()
  })
})
