// CodeBlock（§12.10 A 表）· 国风墨水三禁令之三：代码块背景固定 --code 护眼色
// （§12.8：两主题均低对比），等宽 --font-mono + 复制钮。
import React, { useState } from 'react'
import { Button } from './Button'

export interface CodeBlockProps {
  code: string
}

export function CodeBlock({ code }: CodeBlockProps): React.JSX.Element {
  const [copied, setCopied] = useState(false)
  const copy = async (): Promise<void> => {
    await navigator.clipboard.writeText(code)
    setCopied(true)
    setTimeout(() => setCopied(false), 2000)
  }
  return (
    <pre className="code">
      <code>{code}</code>
      <span className="code-actions">
        <Button variant="mini" onClick={() => void copy()}>
          {copied ? '已复制' : '复制'}
        </Button>
      </span>
    </pre>
  )
}
