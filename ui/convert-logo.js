// convert-logo.js：logo.svg → PNG 16/32/48/128 四档（§12.13）。
// 一次性脚本：electron nativeImage 不支持 SVG 解码（实测挂起/空图），
// 改经 Chromium canvas 光栅化：隐藏 BrowserWindow 加载 data URL
// （svg 内联 <img>）→ canvas.drawImage → toDataURL → 主进程写文件。
// PNG 为固定色资产（青瓷 #3F7E75，§12.8），替换 currentColor 后渲染。
// 用法：electron convert-logo.js（在 ui/ 下跑，读仓库根 resources/logo）。
const { app, BrowserWindow } = require('electron')
const fs = require('node:fs')
const path = require('node:path')

const root = path.resolve(__dirname, '..')
const svgPath = path.join(root, 'resources', 'logo', 'logo.svg')
const outDir = path.join(root, 'resources', 'logo')

const svg = fs.readFileSync(svgPath, 'utf8').replace(/currentColor/g, '#3F7E75')
const svgB64 = Buffer.from(svg).toString('base64')
const html = `<!doctype html><html><body>
<img id="s" style="display:none" src="data:image/svg+xml;base64,${svgB64}">
<canvas id="c"></canvas>
<script>
function makePng(size) {
  return new Promise((resolve, reject) => {
    const img = document.getElementById('s');
    const c = document.getElementById('c');
    const run = () => {
      c.width = size; c.height = size;
      const ctx = c.getContext('2d');
      ctx.drawImage(img, 0, 0, size, size);
      resolve(c.toDataURL('image/png').split(',')[1]);
    };
    if (img.complete && img.naturalWidth > 0) run();
    else { img.onload = run; img.onerror = () => reject(new Error('svg img 解码失败')); }
  });
}
</script></body></html>`

app.whenReady().then(() => {
  const win = new BrowserWindow({
    show: false,
    width: 200,
    height: 200,
    webPreferences: { offscreen: true },
  })
  const guard = setTimeout(() => {
    console.error('LOGO 转换超时（20s）')
    app.exit(1)
  }, 20000)
  win.webContents.once('did-finish-load', async () => {
    try {
      for (const s of [16, 32, 48, 128]) {
        const b64 = await win.webContents.executeJavaScript(`makePng(${s})`)
        fs.writeFileSync(path.join(outDir, `logo-${s}.png`), Buffer.from(b64, 'base64'))
        console.log(`logo-${s}.png OK`)
      }
      clearTimeout(guard)
      app.exit(0)
    } catch (e) {
      console.error('LOGO 转换失败：', e)
      app.exit(1)
    }
  })
  win.webContents.on('did-fail-load', (_e, code, desc) => {
    console.error('LOGO: data URL 加载失败', code, desc)
    app.exit(1)
  })
  void win.loadURL('data:text/html;charset=utf-8,' + encodeURIComponent(html))
})
