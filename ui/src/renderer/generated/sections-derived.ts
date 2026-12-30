// SuperWare 设置面板派生表（§12.4 末行：主窗/子窗标题、导航、data-sec
// 锚点、路由四处由 sectionsgen 从 sections.ts 派生——勿手改（just gen 幂等，
// CI 以 git diff --exit-code 比对一致）。

export interface DerivedSection { id: string; title: string; nav: string; dataSec: string; route: string; panel: string; icon: string }

export const SECTIONS: DerivedSection[] = [
  { id: 'A', title: '依赖源', nav: '依赖源', dataSec: 'sett-a', route: '/settings/a', panel: 'Deps', icon: 'settings-source' },
  { id: 'B', title: '启动与资源·全局策略', nav: '全局策略', dataSec: 'sett-b', route: '/settings/b', panel: 'GlobalPolicy', icon: 'global-policy' },
  { id: 'C', title: '启动与资源·单插件策略', nav: '单插件策略', dataSec: 'sett-c', route: '/settings/c', panel: 'PerPluginPolicy', icon: 'plugin-policy' },
  { id: 'D', title: '插件排序·默认页', nav: '排序·默认页', dataSec: 'sett-d', route: '/settings/d', panel: 'SidebarOrder', icon: 'default' },
  { id: 'E', title: '插件列表', nav: '插件列表', dataSec: 'sett-e', route: '/settings/e', panel: 'PluginList', icon: 'plugins' },
  { id: 'F', title: '插件/tool 内部设置', nav: '插件内部设置', dataSec: 'sett-f', route: '/settings/f', panel: 'PluginSettings', icon: 'plugin-settings' },
  { id: 'G', title: '插件依赖', nav: '插件依赖', dataSec: 'sett-g', route: '/settings/g', panel: 'PluginDeps', icon: 'plugin-deps' },
  { id: 'H', title: '已安装库及版本', nav: '已安装库', dataSec: 'sett-h', route: '/settings/h', panel: 'InstalledLibs', icon: 'libraries' },
  { id: 'I', title: '共享函数', nav: '共享函数', dataSec: 'sett-i', route: '/settings/i', panel: 'Functions', icon: 'functions' },
  { id: 'J', title: '插件健康', nav: '插件健康', dataSec: 'sett-j', route: '/settings/j', panel: 'Health', icon: 'health' },
  { id: 'K', title: '外部地址与内存', nav: '外部地址·内存', dataSec: 'sett-k', route: '/settings/k', panel: 'ModelsMemory', icon: 'external' },
  { id: 'L', title: '热键', nav: '热键', dataSec: 'sett-l', route: '/settings/l', panel: 'Hotkeys', icon: 'hotkeys' },
  { id: 'M', title: '凭据', nav: '凭据', dataSec: 'sett-m', route: '/settings/m', panel: 'Credentials', icon: 'lock' },
]

export const DEFAULT_ROUTE = '/settings/a'

export const MAIN_TITLE_BASE = 'SuperWare'

/** 主窗标题派生（§12.4 派生点 1）：未选中面板时仅产品名。 */
export function deriveMainTitle(activeTitle?: string): string {
  return activeTitle ? `${MAIN_TITLE_BASE} · ${activeTitle}` : MAIN_TITLE_BASE
}

/** 子窗标题派生（§12.4 派生点 2）：设置子窗按面板标题。 */
export function deriveSubWindowTitle(id: string): string {
  const s = SECTIONS.find((x) => x.id === id)
  return s ? `${MAIN_TITLE_BASE} · 设置 · ${s.title}` : MAIN_TITLE_BASE
}

/** 侧栏导航派生（§12.4 派生点 3）。 */
export const NAV_ITEMS: Array<{ id: string; nav: string; route: string; icon: string }> = SECTIONS.map((s) => ({ id: s.id, nav: s.nav, route: s.route, icon: s.icon }))

/** data-sec 锚点映射（§12.4 派生点 4）。 */
export const DATASEC: Record<string, string> = Object.fromEntries(SECTIONS.map((s) => [s.id, s.dataSec]))

/** 路由表（§12.4 派生点 5）：route → panel 组件名。 */
export const ROUTES: Record<string, string> = Object.fromEntries(SECTIONS.map((s) => [s.route, s.panel]))
