# Monaco 定制构建（mdeditor，§15.2 体积预算 ≤ 6MB）

产物（本目录）：

- `monaco.js`（≈3.4MB，含 editor.worker 源码内嵌，经 Blob URL 起 worker——适配插件 iframe 的 sandbox 无 same-origin）
- `monaco.css`（≈123KB）
- `LICENSE`（MIT）

构建方式（monaco-editor 0.52.2 + esbuild 0.25.0，node 22）：

```js
// entry.js
import * as monaco from 'monaco-editor/esm/vs/editor/editor.api'
import 'monaco-editor/esm/vs/editor/editor.all.js'
import { conf as mdConf, language as mdLang } from 'monaco-editor/esm/vs/basic-languages/markdown/markdown.js'
import workerCode from './editor.worker.txt'
monaco.languages.register({ id: 'markdown', extensions: ['.md', '.markdown', '.mdown', '.mkd'] })
monaco.languages.setLanguageConfiguration('markdown', mdConf)
monaco.languages.setMonarchTokensProvider('markdown', mdLang)
let workerUrl = ''
self.MonacoEnvironment = {
  getWorker() {
    if (!workerUrl) workerUrl = URL.createObjectURL(new Blob([workerCode], { type: 'text/javascript' }))
    return new Worker(workerUrl)
  },
}
window.monaco = monaco
```

```bash
# worker 先单独打包成文本再内嵌
esbuild worker-entry.js --bundle --minify --format=iife --outfile=out/editor.worker.js
cp out/editor.worker.js editor.worker.txt
esbuild entry.js --bundle --minify --format=iife --external:*.ttf --loader:.txt=text --outfile=out/monaco.js
```

说明：

- 仅打包 editor core + editor.all contributions + markdown basic-language，不含其余语言与 JSON/CSS/TS worker（体积从旧 1.0 全量 25MB 降到 ≈3.5MB）。
- `codicon.ttf` 字体未随包（monaco-editor 0.52.2 的 esm 包内未带该字体，`--external:*.ttf` 保留 CSS 引用；编辑器文本功能不受影响）。
- 预览渲染用 `../markdown-it.min.js`（markdown-it 14.x，MIT，取自旧 1.0 插件同源文件）。
