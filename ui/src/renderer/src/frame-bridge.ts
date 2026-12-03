// frame-bridge.ts：渲染层 iframe 桥（§12.3 方式 1 的渲染层一半）。
// 职责：iframe 懒加载（首次选中才设 src）、sandbox 属性装配、postMessage
// 监听（校验 origin 与 sessionId）、四型帧（hello/rpc/rpc-res/evt）透明转发。
// 渲染层是管道：白名单/审计/子 token 签发都在主进程 frame.ts。
export interface OpenFrameResult {
  sessionId: string
  src: string
  whitelist: string[]
  origin: string
  allowSameOrigin: boolean
}

interface BridgeMessage {
  t: string
  id?: string
  method?: string
  params?: unknown
}

/** openFrame：经主进程签发会话 → 创建 iframe（sandbox 按声明装配）。
 *  U-2：hasUi=false（manifest 无 ui 声明）时关闭会话、不建 iframe，
 *  渲染层走宿主内置入口页（app 无 ui 不得白屏，2026-12-03 拍板）。 */
export async function openFrame(pluginId: string): Promise<{
  sessionId: string
  origin: string
  hasUi: boolean
  iframe: HTMLIFrameElement | null
  off: () => void
}> {
  const meta = await window.octHost.frame.open(pluginId)
  if (!meta.hasUi) {
    void window.octHost.frame.close(meta.sessionId)
    return { sessionId: meta.sessionId, origin: meta.origin, hasUi: false, iframe: null, off: () => {} }
  }
  const iframe = document.createElement('iframe')
  // §12.3：sandbox="allow-scripts allow-forms"；allow-same-origin 须
  // manifest 显式声明（主进程 loadUiDecl 读取）并接受审计。
  const sandbox = ['allow-scripts', 'allow-forms']
  if (meta.allowSameOrigin) sandbox.push('allow-same-origin')
  iframe.setAttribute('sandbox', sandbox.join(' '))
  iframe.dataset.session = meta.sessionId
  iframe.style.cssText = 'width:100%;height:100%;border:0'
  // 懒加载：此时才设 src（§12.3）。
  iframe.src = meta.src
  const off = wire(iframe, meta.sessionId, meta.origin, meta.allowSameOrigin)
  return { sessionId: meta.sessionId, origin: meta.origin, hasUi: true, iframe, off }
}

/** wire：postMessage 监听 + 四型帧转发（origin/sessionId 双重校验）。
 *  targetOrigin：无 allow-same-origin 的 iframe 是 opaque origin（ev.origin
 *  为 "null"），回程 postMessage 只能指定 '*'；声明 allow-same-origin 的
 *  iframe 用精确 origin。 */
export function wire(
  iframe: HTMLIFrameElement,
  sessionId: string,
  origin: string,
  allowSameOrigin: boolean,
): () => void {
  const targetOrigin = allowSameOrigin ? origin : '*'
  const onMessage = (ev: MessageEvent<BridgeMessage>): void => {
    // §12.3 来源校验：消息必须来自该会话的 origin（opaque 为 "null"）。
    if (ev.origin !== origin && ev.origin !== 'null') return
    // confused-deputy 防护：各插件 iframe 同源（opaque origin 均为 "null"），
    // 仅 origin 无法区分发信人，必须再按 source 精确匹配本会话的 contentWindow，
    // 避免 A 插件的帧被 B 的 handler 用 B 的 sessionId 转发。
    if (ev.source !== iframe.contentWindow) return
    const msg = ev.data
    if (!msg || typeof msg !== 'object') return
    const frame = iframe.contentWindow
    if (!frame) return
    switch (msg.t) {
      case 'hello': {
        // iframe 请求握手 → 主进程拿 hello 回执（含会话子 token）→ 原样转发。
        window.octHost.frame
          .hello(sessionId)
          .then((reply) => {
            frame.postMessage(reply, targetOrigin)
          })
          .catch(() => {})
        break
      }
      case 'rpc': {
        if (typeof msg.id !== 'string' || typeof msg.method !== 'string') return
        window.octHost.frame
          .rpc(sessionId, msg.method, msg.params)
          .then((res) => {
            frame.postMessage({ t: 'rpc-res', id: msg.id, result: (res as { result?: unknown }).result }, targetOrigin)
          })
          .catch((err: { code?: number; message?: string; data?: unknown }) => {
            frame.postMessage(
              {
                t: 'rpc-res',
                id: msg.id,
                error: {
                  code: err?.code ?? -32_000,
                  message: err?.message ?? 'bridge error',
                  data: err?.data,
                },
              },
              targetOrigin,
            )
          })
        break
      }
      default:
        break
    }
  }
  window.addEventListener('message', onMessage)
  return () => {
    window.removeEventListener('message', onMessage)
    void window.octHost.frame.close(sessionId)
  }
}

/** forwardEvent：内核事件按插件过滤后转发给对应 iframe（evt 帧）。 */
export function makeEventForwarder(
  sessionId: string,
  pluginId: string,
  origin: string,
): (ev: { source: string; type: string; data: unknown }) => void {
  return (ev): void => {
    if (ev.source !== pluginId) return
    const iframe = document.querySelector<HTMLIFrameElement>(
      `iframe[data-session="${sessionId}"]`,
    )
    iframe?.contentWindow?.postMessage({ t: 'evt', name: ev.type, data: ev.data }, origin)
  }
}
