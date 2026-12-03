// SuperWare 设计令牌 TS 常量（§12.8；与 CSS 变量同名同值，CSS 侧 -- 前缀）。
// 由 tools/tokengen 从 schema/ui-tokens.json 生成——勿手改（just gen 幂等）。
// component 值以 '--token' 引用 primitive/semantic（CSS 侧生成 var(--token)）。

export const primitive = {
  fontSerif: "'LXGW WenKai','STKaiti','KaiTi','Kaiti SC','STSong','Songti SC','Source Han Serif SC','Noto Serif CJK SC','SimSun',serif",
  fontMono: "Consolas,'Courier New',monospace",
  fontSizes: { 12: "12px", 13: "13px", 14: "14px", 16: "16px", 20: "20px" },
  letterSpacings: { 1: "1px", 2: "2px", 3: "3px" },
  spaces: { 4: "4px", 8: "8px", 10: "10px", 12: "12px", 16: "16px", 18: "18px", 20: "20px" },
  radii: { 5: "5px", 7: "7px", 9: "9px", 10: "10px", 14: "14px", 999: "999px" },
  motion: { bright: "1.07", disabled: "0.45", offset: "1px", press: ".06s", trans: ".18s" },
  z: { content: "0", dialog: "200", palette: "100", sidebar: "10", titlebar: "10" },
} as const

export const semanticLight = {
  card: "rgba(255,252,245,.5)",
  cardLine: "rgba(30,27,23,.10)",
  celadon: "#4a6b73",
  cinnabar: "#b23a30",
  cinnabarSoft: "#c9604f",
  code: "#eae1d1",
  gold: "#a8875a",
  ink: "#1e1b17",
  inkFaint: "#8d8578",
  inkSoft: "#5c564c",
  line: "rgba(30,27,23,.14)",
  paper: "#f3ecdd",
  paper2: "#e9e0cb",
  shadow: "0 10px 30px -18px rgba(30,27,23,.45)",
} as const

export const semanticDark = {
  card: "rgba(48,44,36,.55)",
  cardLine: "rgba(232,226,212,.10)",
  celadon: "#6f97a0",
  cinnabar: "#d96a5a",
  cinnabarSoft: "#b5543f",
  code: "#332e26",
  gold: "#c4a06e",
  ink: "#e8e2d4",
  inkFaint: "#7a7262",
  inkSoft: "#b5ab98",
  line: "rgba(232,226,212,.14)",
  paper: "#1f1c17",
  paper2: "#2a261f",
  shadow: "0 10px 30px -18px rgba(0,0,0,.55)",
} as const

export type SemanticKey = keyof typeof semanticLight

export const component = {
  btn: {
    base: { alignItems: "center", border: "1px solid transparent", borderRadius: "--rd-9", cursor: "pointer", display: "inline-flex", fontSize: "--fs-14", gap: "--sp-8", letterSpacing: "--ls-2", padding: "--sp-10 --sp-16", transition: "filter --motion-trans, transform --motion-press" },
    variants: {
      "danger": { background: "--cinnabar", borderColor: "--cinnabar", color: "--paper" },
      "ghost": { background: "transparent", borderColor: "--line", color: "--ink" },
      "mini": { borderRadius: "--rd-7", fontSize: "--fs-12", padding: "--sp-4 --sp-8" },
      "primary": { background: "--gold", borderColor: "--gold", color: "--paper" },
    },
    states: {
      "active": { transform: "translateY(--motion-offset)" },
      "disabled": { cursor: "not-allowed", opacity: "--motion-disabled", pointerEvents: "none" },
      "hover": { filter: "brightness(--motion-bright)" },
      "loading": { opacity: "--motion-disabled", pointerEvents: "none" },
    },
  },
  card: {
    base: { background: "--card", border: "1px solid --card-line", borderRadius: "--rd-14", boxShadow: "--shadow", padding: "--sp-16" },
    variants: {
      "title": { borderLeft: "3px solid --gold", color: "--ink", fontSize: "--fs-14", fontWeight: "600", letterSpacing: "--ls-3", margin: "0 0 --sp-12", paddingLeft: "--sp-10" },
    },
  },
  code: {
    base: { background: "--code", borderRadius: "--rd-10", color: "--ink", fontFamily: "--font-mono", fontSize: "--fs-13", overflow: "auto", padding: "--sp-12 --sp-16", position: "relative" },
    variants: {
      "actions": { position: "absolute", right: "--sp-8", top: "--sp-8" },
    },
  },
  col: {
    base: { display: "flex", flexDirection: "column", gap: "--sp-10" },
  },
  contextmenu: {
    base: { background: "--card", border: "1px solid --card-line", borderRadius: "--rd-10", boxShadow: "--shadow", minWidth: "160px", padding: "--sp-4", position: "fixed", zIndex: "--z-dialog" },
    variants: {
      "item": { background: "transparent", border: "none", borderRadius: "--rd-7", color: "--ink", cursor: "pointer", display: "block", fontSize: "--fs-14", padding: "--sp-8 --sp-12", textAlign: "left", width: "100%" },
    },
    states: {
      "danger": { color: "--cinnabar" },
      "hover": { background: "--paper-2" },
    },
  },
  dialog: {
    variants: {
      "mask": { alignItems: "center", background: "--ink", display: "flex", inset: "0", justifyContent: "center", opacity: "0.32", position: "fixed", zIndex: "--z-dialog" },
      "panel": { background: "--card", border: "1px solid --card-line", borderRadius: "--rd-14", boxShadow: "--shadow", minWidth: "320px", padding: "--sp-20", position: "relative", zIndex: "--z-dialog" },
      "text": { color: "--ink-soft", fontSize: "--fs-14", margin: "0 0 --sp-16" },
      "title": { color: "--ink", fontSize: "--fs-16", fontWeight: "600", letterSpacing: "--ls-3", margin: "0 0 --sp-8" },
    },
  },
  empty: {
    base: { alignItems: "center", color: "--ink-faint", display: "flex", flexDirection: "column", fontSize: "--fs-14", gap: "--sp-10", padding: "--sp-20" },
    variants: {
      "icon": { fontSize: "--fs-20" },
      "text": { margin: "0" },
    },
  },
  field: {
    base: { display: "flex", flexDirection: "column", gap: "--sp-4" },
    variants: {
      "hint": { color: "--ink-faint", fontSize: "--fs-12" },
      "input": { background: "--paper-2", border: "1px solid --line", borderRadius: "--rd-9", color: "--ink", fontSize: "--fs-14", outline: "none", padding: "--sp-8 --sp-10" },
      "label": { color: "--ink-soft", fontSize: "--fs-12", letterSpacing: "--ls-1" },
      "textarea": { minHeight: "80px", resize: "vertical" },
    },
    states: {
      "disabled": { opacity: "--motion-disabled" },
      "error": { borderColor: "--cinnabar", color: "--cinnabar" },
      "focus": { borderColor: "--gold" },
    },
  },
  grid: {
    base: { display: "grid", gap: "--sp-16", gridTemplateColumns: "repeat(2, minmax(0, 1fr))" },
  },
  item: {
    base: { alignItems: "center", borderRadius: "--rd-10", color: "--ink", display: "flex", fontSize: "--fs-14", gap: "--sp-10", padding: "--sp-10 --sp-12" },
    variants: {
      "check": { alignItems: "center", border: "1px solid --line", borderRadius: "--rd-5", color: "transparent", display: "inline-flex", flexShrink: "0", height: "16px", justifyContent: "center", width: "16px" },
      "check-on": { background: "--gold", borderColor: "--gold", color: "--paper" },
    },
    states: {
      "done": { color: "--ink-faint", textDecoration: "line-through" },
      "hover": { background: "--paper-2" },
    },
  },
  panel: {
    base: { background: "--paper", boxSizing: "border-box", minHeight: "100%", padding: "--sp-20" },
  },
  progressbar: {
    base: { alignItems: "center", display: "flex", gap: "--sp-8" },
    variants: {
      "fill": { background: "--celadon", borderRadius: "--rd-999", height: "100%", transition: "width --motion-trans" },
      "text": { color: "--ink-soft", fontSize: "--fs-12", minWidth: "36px" },
      "track": { background: "--paper-2", borderRadius: "--rd-999", flex: "1", height: "8px", overflow: "hidden" },
    },
    states: {
      "indeterminate": { animation: "oct-slide 1s linear infinite", background: "repeating-linear-gradient(45deg, --gold 0 8px, --paper 8px 16px)" },
    },
  },
  row: {
    base: { alignItems: "center", display: "flex", gap: "--sp-10" },
  },
  spinner: {
    base: { animation: "oct-spin .8s linear infinite", border: "2px solid --line", borderRadius: "--rd-999", borderTopColor: "--gold", display: "inline-block", height: "12px", width: "12px" },
  },
  tabs: {
    base: { borderBottom: "1px solid --line", display: "flex", gap: "--sp-4" },
    variants: {
      "item": { background: "transparent", borderBottom: "2px solid transparent", borderLeft: "none", borderRight: "none", borderTop: "none", color: "--ink-soft", cursor: "pointer", fontSize: "--fs-14", marginBottom: "-1px", padding: "--sp-8 --sp-12" },
    },
    states: {
      "active": { borderBottomColor: "--gold", color: "--ink" },
      "hover": { color: "--ink" },
    },
  },
  tag: {
    base: { alignItems: "center", border: "1px solid transparent", borderRadius: "--rd-999", color: "--ink-soft", display: "inline-flex", fontSize: "--fs-12", gap: "--sp-4", letterSpacing: "--ls-1", padding: "--sp-4 --sp-10" },
    variants: {
      "done": { borderColor: "--gold", color: "--gold" },
      "off": { borderColor: "--ink-faint", color: "--ink-faint" },
      "on": { borderColor: "--celadon", color: "--celadon" },
      "warn": { borderColor: "--cinnabar", color: "--cinnabar" },
    },
  },
  toast: {
    base: { alignItems: "center", background: "--card", border: "1px solid --card-line", borderRadius: "--rd-10", boxShadow: "--shadow", color: "--ink", display: "flex", fontSize: "--fs-14", gap: "--sp-8", padding: "--sp-10 --sp-16" },
    variants: {
      "error": { borderLeft: "3px solid --cinnabar" },
      "host": { display: "flex", flexDirection: "column", gap: "--sp-8", position: "fixed", right: "--sp-16", top: "--sp-16", zIndex: "--z-dialog" },
      "info": { borderLeft: "3px solid --ink-soft" },
      "success": { borderLeft: "3px solid --celadon" },
      "warn": { borderLeft: "3px solid --cinnabar-soft" },
    },
  },
  tooltip: {
    base: { background: "--ink", borderRadius: "--rd-7", color: "--paper", fontSize: "--fs-12", padding: "--sp-4 --sp-8", position: "absolute", zIndex: "--z-dialog" },
    variants: {
      "anchor": { display: "inline-flex", position: "relative" },
    },
  },
} as const
