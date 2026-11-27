// electron-vite 三段构建（main/preload/renderer，§3.3/§12.1）。
// preload 双入口：主窗 index.js（octHost）+ 插件子窗口 win.js（octWin，§12.3 方式 2）。
import react from '@vitejs/plugin-react'
import { resolve } from 'node:path'
import { defineConfig } from 'electron-vite'

export default defineConfig({
  main: {},
  preload: {
    build: {
      rollupOptions: {
        input: {
          index: resolve(__dirname, 'src/preload/index.ts'),
          win: resolve(__dirname, 'src/preload/win.ts'),
        },
      },
    },
  },
  renderer: {
    plugins: [react()],
  },
})
