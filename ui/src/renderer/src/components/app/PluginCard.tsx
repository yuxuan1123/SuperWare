// PluginCard（§12.10 C 表）：侧栏项——icon 32px + 名称 + 状态点（Tag 语义一致）+
// 悬停展开操作（启动/停止/设置）；每插件一项，一处实现。
// 插件图标：§12.13 侧栏 plugin-default（当前色继承；插件自有 icon 待 manifest
// 图标字段落地后接入）。
import React from 'react'
import { Tag, type TagVariant } from '../base/Tag'
import { Button } from '../base/Button'
import { Icon } from '../base/Icon'

export interface PluginCardProps {
  name: string
  status: TagVariant
  /** 选中态（§12.9 侧栏每插件一项，点击切换内容区）。 */
  active?: boolean
  onSelect?: () => void
  onStart?: () => void
  onStop?: () => void
  onSettings?: () => void
}

export function PluginCard({
  name,
  status,
  active = false,
  onSelect,
  onStart,
  onStop,
  onSettings,
}: PluginCardProps): React.JSX.Element {
  return (
    <div
      className={`plugin-card${active ? ' is-active' : ''}`}
      role="button"
      tabIndex={0}
      onClick={onSelect}
      onKeyDown={(e) => {
        if (e.key === 'Enter') onSelect?.()
      }}
    >
      <span className="plugin-card-icon" aria-hidden="true">
        <Icon name="plugin-default" size={32} />
      </span>
      <span className="plugin-card-name">{name}</span>
      <Tag variant={status} />
      <span className="plugin-actions">
        {onStart && (
          <Button variant="mini" onClick={onStart}>
            启动
          </Button>
        )}
        {onStop && (
          <Button variant="mini" onClick={onStop}>
            停止
          </Button>
        )}
        {onSettings && (
          <Button variant="mini" onClick={onSettings}>
            设置
          </Button>
        )}
      </span>
    </div>
  )
}
