// z-tokens.test.ts：层叠令牌测试（U-1 b，2026-12-03 拍板）。
// 五档显式令牌：内容 0 / titlebar 10 / sidebar 10 / palette 100 / dialog 200，
// 写进 schema/ui-tokens.json primitive.z；component 层与 theme.css 禁散写
// 数字 z-index，只允许引用 --z-*。
import { describe, expect, it } from 'vitest'
import fs from 'node:fs'
import path from 'node:path'

// vitest 以 ui/ 为 cwd（justfile ui test 接线）。
const REPO = path.resolve(process.cwd(), '..')
const TOKENS_PATH = path.join(REPO, 'schema', 'ui-tokens.json')
const THEME_PATH = path.join(process.cwd(), 'src/design/theme.css')

describe('U-1 b 层叠令牌（五档显式）', () => {
  it('primitive.z 五档精确（content 0 / titlebar 10 / sidebar 10 / palette 100 / dialog 200）', () => {
    const raw = JSON.parse(fs.readFileSync(TOKENS_PATH, 'utf8')) as {
      primitive: { z: Record<string, string> }
    }
    expect(raw.primitive.z).toEqual({
      content: '0',
      titlebar: '10',
      sidebar: '10',
      palette: '100',
      dialog: '200',
    })
  })

  it('component 层禁散写数字 zIndex，只允许 --z-* 引用', () => {
    const raw = JSON.parse(fs.readFileSync(TOKENS_PATH, 'utf8')) as {
      component: Record<string, { base?: Record<string, string>; variants?: Record<string, Record<string, string>>; states?: Record<string, Record<string, string>> }>
    }
    const offenders: string[] = []
    for (const [name, c] of Object.entries(raw.component)) {
      const groups = [c.base ?? {}, ...Object.values(c.variants ?? {}), ...Object.values(c.states ?? {})]
      for (const [slot, props] of groups.entries()) {
        for (const [prop, val] of Object.entries(props)) {
          if (prop === 'zIndex' && !String(val).startsWith('--z-')) {
            offenders.push(`${name}[${slot}].${prop}=${val}`)
          }
        }
      }
    }
    expect(offenders, `component 层 zIndex 散写数值（应引用 --z-*）：\n${offenders.join('\n')}`).toEqual([])
  })

  it('theme.css：palette-pop / palette-mask 引用 var(--z-palette)，布局四区引用对应档', () => {
    const css = fs.readFileSync(THEME_PATH, 'utf8')
    const pop = css.match(/\.palette-pop \{([^}]*)\}/s)?.[1] ?? ''
    const mask = css.match(/\.palette-mask \{([^}]*)\}/s)?.[1] ?? ''
    expect(pop).toContain('z-index: var(--z-palette)')
    expect(mask).toContain('z-index: var(--z-palette)')
    expect(css).toContain('var(--z-titlebar)')
    expect(css).toContain('var(--z-sidebar)')
    expect(css).toContain('var(--z-content)')
  })
})
