// sections.ts：设置面板唯一真源（§12.4 表格 A–L；M6 A2 授权扩为 A–M 含「凭据」）。
//
// 四处派生（主窗标题 / 子窗标题 / 侧栏导航 / data-sec 锚点 / 路由表）由
// tools/sectionsgen 从本文件生成 ui/src/renderer/generated/sections-derived.ts
// （勿手改，CI 以 git diff --exit-code 比对一致，§12.4 末行）。
//
// 格式约束（sectionsgen 按行正则解析）：SECTIONS 数组内每项必须为单行
// 对象字面量，字段顺序 id/title/nav/dataSec/route/panel/icon 不变，值用单引号。
// icon 为 §12.13 导航 12 图标名（A–L 面板一一对应，非字段图标；
// G 段用户裁决，PROBLEMS 登记）；M6 A2 新增 M「凭据」复用 §12.13 的 lock 图标。
export interface SectionDef {
  /** 面板编号（§12.4 A–M，大写字母）。 */
  id: string
  /** 面板标题（主窗/子窗标题派生源）。 */
  title: string
  /** 侧栏导航短名。 */
  nav: string
  /** data-sec 锚点（面板容器属性，CI 检查一致）。 */
  dataSec: string
  /** 路由路径（SettingsPage 路由表派生源）。 */
  route: string
  /** 面板组件名（SettingsPage 懒加载映射 key）。 */
  panel: string
  /** 导航图标名（resources/icons/<icon>.svg，§12.13 导航 12 枚）。 */
  icon: string
}

export const SECTIONS: SectionDef[] = [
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
