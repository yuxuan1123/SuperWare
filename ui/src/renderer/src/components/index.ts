// SuperWare 组件库统一出口（§12.10 组件即契约：页面由组件拼装，禁止复制样式）。
//
// 国风墨水三条禁令（§12.7，写进代码与验收清单）：
//  1. 动作按钮用暗金（--gold），勿用绿色；
//  2. 卡片不用蓝底（--card 宣纸半透明 + 墨线描边）；
//  3. 代码块背景固定 --code 护眼色（§12.8，两主题均低对比）。
//
// 令牌纪律（§12.6 U1）：一切颜色/字体/间距/圆角/阴影引用 schema/ui-tokens.json
// 生成的令牌（ui/src/design/tokens.ts / ui/resources/theme/plugin.css），
// 禁止散写 #hex/rgba 字面量（CI 可查，H 段 uicheck 落地）。

export * from './base/Button'
export * from './base/Card'
export * from './base/Tag'
export * from './base/Field'
export * from './base/ListItem'
export * from './base/CodeBlock'
export * from './base/Toast'
export * from './base/Dialog'
export * from './base/ProgressBar'
export * from './base/Spinner'
export * from './base/EmptyState'
export * from './base/Tooltip'
export * from './base/Tabs'
export * from './base/ContextMenu'
export * from './base/Icon'
export * from './layout/Grid'
export * from './layout/Row'
export * from './layout/Col'
export * from './layout/Panel'
export * from './app/PluginCard'
export * from './app/SettingsSection'
export * from './app/StatusBar'
export * from './app/HotkeyEditor'
export * from './app/PaletteItem'
export * from './app/OverlayFrame'
