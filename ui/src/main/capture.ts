// capture.ts：宿主侧 OS 采集（M4 F 段，§13.2「OS 采集由宿主执行」）。
//
// 链路：插件 → 内核 gate.capture_screen（Check screen）→ 内核请求桥
// host.capture_screen → 本模块 desktopCapturer 截图 → PNG base64 回内核
// → 内核按阈值分流（≤256KB 经控制面 bytes；>256KB 经数据面，见内核
// gates.go captureFrameThreshold）。
//
// 测试注入：CaptureDeps.getPng 替换 desktopCapturer（vitest 无真实桌面）。
import { desktopCapturer } from 'electron'
import type { KernelClient } from './kernel'

export interface CaptureDeps {
  /** 截图实现（默认 desktopCapturer 主屏）；测试注入。返回 PNG Buffer。 */
  getPng?: () => Promise<Buffer>
}

export interface CaptureShot {
  format: string
  width: number
  height: number
  size: number
  bytes: string
}

/**
 * 默认截图实现（§13.2）：主屏整幅 PNG。
 * thumbnailSize 传 0×0 = 原始分辨率（不缩放）。
 */
async function desktopPng(): Promise<Buffer> {
  const sources = await desktopCapturer.getSources({
    types: ['screen'],
    thumbnailSize: { width: 0, height: 0 },
  })
  if (sources.length === 0) {
    throw { code: -32_016, message: 'desktopCapturer 未返回屏幕源（E_TOOL_UNAVAILABLE）' }
  }
  // 主屏：优先 primaryDisplay 匹配，否则取第一个。
  const primary = sources.find((s) => s.display_id !== '') ?? sources[0]!
  return primary.thumbnail.toPNG()
}

/** PNG IHDR 解析宽高（签名 8B + IHDR 8B + width/height 各 4B 大端）。 */
function pngSize(png: Buffer): { width: number; height: number } {
  if (png.length >= 24 && png.readUInt32BE(0) === 0x89504e47) {
    return { width: png.readUInt32BE(16), height: png.readUInt32BE(20) }
  }
  return { width: 0, height: 0 }
}

/** 注册 host.capture_screen 请求处理器（§13.2 内核请求桥）。 */
export function registerCaptureHandlers(kernel: KernelClient, deps?: CaptureDeps): void {
  kernel.onRequest('host.capture_screen', async (): Promise<CaptureShot> => {
    const getPng = deps?.getPng ?? desktopPng
    const png = await getPng()
    const { width, height } = pngSize(png)
    return {
      format: 'png',
      width,
      height,
      size: png.length,
      bytes: png.toString('base64'),
    }
  })
}
