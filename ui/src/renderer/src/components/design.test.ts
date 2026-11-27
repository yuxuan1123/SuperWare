// 令牌纪律 grep 测试（§12.6 U1 / §12.15 机器可查；H 段 uicheck 的 D 段先行版）：
// 组件源码不得出现色值字面量（#hex / rgb / rgba / hsl）；tokens.ts 为生成物豁免。
import { describe, expect, it } from 'vitest'
import fs from 'node:fs'
import path from 'node:path'

const COMPONENTS_DIR = path.resolve(process.cwd(), 'src/renderer/src/components')

function collectTsx(dir: string, acc: string[] = []): string[] {
  for (const entry of fs.readdirSync(dir, { withFileTypes: true })) {
    const p = path.join(dir, entry.name)
    if (entry.isDirectory()) collectTsx(p, acc)
    else if (entry.name.endsWith('.tsx')) acc.push(p)
  }
  return acc
}

describe('组件层禁散写色值（tokens 白名单外）', () => {
  it('全部组件 .tsx 无 #hex/rgb/rgba/hsl 字面量', () => {
    const colorRe = /#[0-9a-fA-F]{3,8}\b|rgba?\(|hsla?\(/
    const offenders: string[] = []
    for (const file of collectTsx(COMPONENTS_DIR)) {
      const lines = fs.readFileSync(file, 'utf8').split('\n')
      lines.forEach((line, i) => {
        if (colorRe.test(line)) offenders.push(`${path.relative(COMPONENTS_DIR, file)}:${i + 1}: ${line.trim()}`)
      })
    }
    expect(offenders, `以下组件散写色值（应引用 schema/ui-tokens.json 令牌）：\n${offenders.join('\n')}`).toEqual([])
  })
})
