// kernel.test.ts：store 层插件分类派生（U-2，2026-12-03 拍板）。
// 侧边栏 = kind==='app'（apps）；设置工具分组 = kind==='tool'（tools）；
// overlay 不进两者（只在 plugins 全量管理面）。
import { describe, expect, it } from 'vitest'
import { classify, pluginSlice, type PluginSummary } from './kernel'

const sample: PluginSummary[] = [
  { id: 'conversion', name: '格式转换', kind: 'app' },
  { id: 'translate', name: '翻译', kind: 'app', state: 'idle' },
  { id: 'capability-gateway', name: '能力网关', kind: 'tool', state: 'running' },
  { id: 'data-convert', name: '数据转换', kind: 'tool', state: 'idle' },
  { id: 'doc-convert', name: '文档转换', kind: 'tool' },
  { id: 'hy-mt-server', name: 'hy-mt', kind: 'tool', state: 'disabled' },
  { id: 'image-convert', name: '图像转换', kind: 'tool' },
  { id: 'media-convert', name: '媒体转换', kind: 'tool' },
  { id: 'rapidocr-onnx', name: 'OCR', kind: 'tool' },
  { id: 'oct.hello-go', name: 'hello', kind: 'tool' },
  { id: 'overlay-demo', name: 'overlay', kind: 'overlay' },
]

describe('U-2 分类口径（store 层派生）', () => {
  it('apps 只含 kind==="app"（装齐 8+1 后侧边栏只 conversion/translate）', () => {
    const { apps } = classify(sample)
    expect(apps.map((p) => p.id)).toEqual(['conversion', 'translate'])
  })

  it('tools 只含 kind==="tool"（8 个全进设置工具分组）', () => {
    const { tools } = classify(sample)
    expect(tools.map((p) => p.id)).toEqual([
      'capability-gateway',
      'data-convert',
      'doc-convert',
      'hy-mt-server',
      'image-convert',
      'media-convert',
      'rapidocr-onnx',
      'oct.hello-go',
    ])
  })

  it('overlay 不进 apps 与 tools，只在 plugins 全量（管理面）', () => {
    const slice = pluginSlice(sample)
    expect(slice.plugins).toHaveLength(11)
    expect(slice.apps.some((p) => p.kind === 'overlay')).toBe(false)
    expect(slice.tools.some((p) => p.kind === 'overlay')).toBe(false)
    expect(slice.plugins.some((p) => p.kind === 'overlay')).toBe(true)
  })

  it('无 kind 字段（老插件/未声明）不进 apps 与 tools', () => {
    const { apps, tools } = classify([{ id: 'x', name: 'X' }])
    expect(apps).toEqual([])
    expect(tools).toEqual([])
  })
})
