// audit.ts：桥接调用审计（§14.1 宿主审计：全部桥接调用 → state/logs/
// host-audit.jsonl；追加写 + 5×10MB 轮转，与内核口径一致）。
import { appendFileSync, mkdirSync, renameSync, statSync } from 'node:fs'
import { join } from 'node:path'

export interface AuditRecord {
  ts: number
  pluginId: string
  sessionId: string
  method: string
  /** ok | denied | error | unknown-session */
  result: string
  detail?: unknown
}

const MAX_BYTES = 10 * 1024 * 1024

/** initAudit(root, stateRoot?)：§14.1 <stateRoot>/logs/host-audit.jsonl；
 *  stateRoot 缺省为 <root>/state（M6 C2 便携模式由宿主传程序目录状态根）。 */
export function initAudit(root: string, stateRoot?: string): (rec: AuditRecord) => void {
  const dir = join(stateRoot ?? join(root, 'state'), 'logs')
  return (rec: AuditRecord): void => {
    try {
      mkdirSync(dir, { recursive: true })
      const file = join(dir, 'host-audit.jsonl')
      try {
        if (statSync(file).size >= MAX_BYTES) rotate(dir, file)
      } catch {
        /* 不存在则直接写 */
      }
      appendFileSync(file, JSON.stringify(rec) + '\n')
    } catch {
      /* 审计失败不阻断业务（§11.5 oct-frame 同口径） */
    }
  }
}

/** rotate：audit.1..4 依次后移，最旧的丢弃（5 份上限）。 */
function rotate(dir: string, file: string): void {
  try {
    renameSync(join(dir, 'host-audit.jsonl.4'), join(dir, 'host-audit.jsonl.5'))
  } catch {
    /* 无则跳过 */
  }
  for (let i = 3; i >= 1; i--) {
    try {
      renameSync(join(dir, `host-audit.jsonl.${i}`), join(dir, `host-audit.jsonl.${i + 1}`))
    } catch {
      /* 无则跳过 */
    }
  }
  try {
    renameSync(file, join(dir, 'host-audit.jsonl.1'))
  } catch {
    /* 主文件不存在则跳过 */
  }
}
