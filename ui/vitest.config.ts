// vitest 配置：与 electron.vite.config.ts 对齐——@res 别名（§12.1 仓库根
// resources/）+ fs.allow 放开仓库根（图标/logo/shanhe12 在 ui/ root 之外，
// vite 8 默认拒绝，须显式允许；glob 内相对路径导入同样受此约束）。
import { resolve } from 'node:path'
import { defineConfig } from 'vitest/config'

const repoRoot = resolve(__dirname, '..')

export default defineConfig({
  resolve: {
    alias: {
      '@res': resolve(repoRoot, 'resources'),
    },
  },
  server: {
    fs: {
      allow: [repoRoot],
    },
  },
  test: {
    environment: 'node',
    include: ['src/**/*.test.{ts,tsx}'],
  },
})
