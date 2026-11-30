// electron-vite 三段构建（main/preload/renderer，§3.3/§12.1）。
// preload 三入口：主窗 index.js（octHost）+ 插件子窗口 win.js（octWin，
// §12.3 方式 2）+ overlay 窗 overlay.js（octOverlay 桥，§12.3 方式 3）。
// renderer @res 别名（§12.1 行 1213 用户回写版）：宿主渲染层引入共享资源
// （仓库根 resources/）一律经 @res——file:// 下写 /res/... 绝对路径会错，
// 插件页（http://127.0.0.1:*）才用 /res/*。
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
          overlay: resolve(__dirname, 'src/preload/overlay.ts'),
        },
      },
    },
  },
  renderer: {
    plugins: [react()],
    resolve: {
      alias: {
        '@res': resolve(__dirname, '..', 'resources'),
      },
    },
    server: {
      fs: {
        // 仓库根 resources/ 在 ui/ root 之外，dev 模式须放开（§12.1）。
        allow: [resolve(__dirname, '..')],
      },
    },
  },
})
