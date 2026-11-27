// electron-vite 三段构建（main/preload/renderer，§3.3/§12.1）。
import react from '@vitejs/plugin-react'
import { defineConfig } from 'electron-vite'

export default defineConfig({
  main: {},
  preload: {},
  renderer: {
    plugins: [react()],
  },
})
