// Home：默认页（§12.12 背景资产：resources/shanhe12/ 山河十二山水画卷序列
// 供 home 氛围，经 @res 别名引入——宿主渲染层勿写 /res/ 相对路径，file:// 下会错；
// 插件页经 /res/shanhe12/ 引用）。前景 = 标题 + EmptyState 引导 + 快捷入口。
// 轮换：按「日」取模 12 稳定换图（同日不变，测试可测），自设计，PROBLEMS 登记。
import React from 'react'
import { EmptyState, Icon } from '../components'

// 12 张全量（eager，构建期内联 URL，运行期零请求）。
// glob 必须相对路径（vite 8 不接受别名开头）；5 级到仓库根 resources/。
const SHANHE = Object.values(
  import.meta.glob('../../../../../resources/shanhe12/shanhe-*.svg', {
    eager: true,
    import: 'default',
  }),
) as string[]

/** 按日轮换（1–31 稳定映射到 12 张；day 参数便于测试）。 */
export function pickShanhe(day: number): string | null {
  if (SHANHE.length === 0) return null
  return SHANHE[((day - 1) % SHANHE.length + SHANHE.length) % SHANHE.length] ?? null
}

export interface HomeProps {
  onOpenSettings: () => void
  onOpenPalette: () => void
}

export function Home({ onOpenSettings, onOpenPalette }: HomeProps): React.JSX.Element {
  const bg = pickShanhe(new Date().getDate())
  return (
    <div className="home">
      {bg && <img className="home-bg" src={bg} alt="" draggable={false} />}
      <div className="home-panel">
        <h2 className="welcome-title">SuperWare 宿主</h2>
        <EmptyState
          icon={<Icon name="plugin-default" size={32} />}
          message="选中左侧插件打开其 UI；或经命令面板直达功能"
        />
        <div className="home-quick">
          <button type="button" className="btn btn-primary" onClick={onOpenSettings}>
            打开设置
          </button>
          <button type="button" className="btn btn-ghost" onClick={onOpenPalette}>
            命令面板 Ctrl+K
          </button>
        </div>
      </div>
    </div>
  )
}
