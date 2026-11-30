// Icon：§12.13 图标集渲染组件。69 枚图标均为 currentColor 描边 SVG
// （1.5px 描边、无内嵌 fill 色），以 ?raw 导入源码内联渲染，随文字色继承
// （img 方式 currentColor 会解析为黑，暗色主题下不可见，故内联）。
// 插件页用法（§12.13）：<img src="/res/icons/<name>.svg">，不经本组件。
import React from 'react'

export interface IconProps {
  /** 图标名（resources/icons/<name>.svg，不带扩展名）。 */
  name: string
  /** 尺寸 px（§12.13 尺寸阶：16/20/32/128）。 */
  size?: number
  className?: string
}

// vite 构建期全量内联 69 枚（eager glob），运行期零请求、currentColor 继承。
// glob 必须相对路径（vite 8 不接受别名开头）；6 级到仓库根 resources/。
const GLOB: Record<string, string> = import.meta.glob('../../../../../../resources/icons/*.svg', {
  eager: true,
  query: '?raw',
  import: 'default',
}) as Record<string, string>

function rawOf(name: string): string | null {
  return GLOB[`../../../../../../resources/icons/${name}.svg`] ?? null
}

export function Icon({ name, size = 16, className }: IconProps): React.JSX.Element {
  const raw = rawOf(name)
  if (!raw) return <span className={className} aria-hidden="true" />
  return (
    <span
      className={`icon${className ? ' ' + className : ''}`}
      aria-hidden="true"
      style={{ width: size, height: size, display: 'inline-flex' }}
      dangerouslySetInnerHTML={{ __html: raw }}
    />
  )
}
