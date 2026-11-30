// tray.ts：系统托盘（§12.5：最小化到托盘；菜单 显示/退出/最近插件；balloon）。
//
// 图标：仓库无托盘图标资源，用 16x16 数据图占位（青瓷圆点，--paper 底），
// 文档外扩展，PROBLEMS.md 登记。最近插件：内核无 recent RPC，宿主内存记录
// 最近 call/start 的插件（上限 5，点击回主窗），文档外扩展。
import { Menu, Tray, nativeImage, type BrowserWindow } from 'electron'

export interface TrayDeps {
  getWin: () => BrowserWindow | null
  /** 退出：停内核 → 退出（与 window-all-closed 一致）。 */
  quit: () => void
}

/** 16x16 占位图标（青瓷圆点 #3F7E75，§12.8 ui-tokens）。 */
function placeholderIcon(): Electron.NativeImage {
  const svg =
    '<svg xmlns="http://www.w3.org/2000/svg" width="16" height="16">' +
    '<circle cx="8" cy="8" r="6" fill="#3F7E75"/></svg>'
  return nativeImage.createFromDataURL(`data:image/svg+xml;base64,${Buffer.from(svg).toString('base64')}`)
}

const recent: string[] = []
const RECENT_MAX = 5

/** 记录最近插件（plugin.call/start 成功时调用）。 */
export function touchRecent(pluginId: string): void {
  const i = recent.indexOf(pluginId)
  if (i >= 0) recent.splice(i, 1)
  recent.unshift(pluginId)
  if (recent.length > RECENT_MAX) recent.length = RECENT_MAX
}

export function createTray(deps: TrayDeps): Tray {
  const tray = new Tray(placeholderIcon())
  tray.setToolTip('SuperWare 宿主')

  const show = (): void => {
    const win = deps.getWin()
    if (!win || win.isDestroyed()) return
    win.show()
    win.focus()
  }

  const rebuild = (): void => {
    const items: Electron.MenuItemConstructorOptions[] = [
      { label: '显示主窗', click: show },
      { type: 'separator' },
      ...(recent.length > 0
        ? [
            ...recent.map<Electron.MenuItemConstructorOptions>((id) => ({
              label: `最近插件：${id}`,
              enabled: false,
            })),
            { type: 'separator' as const },
          ]
        : []),
      { label: '退出', click: () => deps.quit() },
    ]
    tray.setContextMenu(Menu.buildFromTemplate(items))
  }
  rebuild()
  tray.on('double-click', show)
  return tray
}

/** balloon 通知（§12.5：托盘 balloon；自设计通知内容）。 */
export function showBalloon(
  tray: Tray,
  title: string,
  content: string,
): void {
  tray.displayBalloon({ title, content, icon: placeholderIcon() })
}
