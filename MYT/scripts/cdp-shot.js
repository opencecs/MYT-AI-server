#!/usr/bin/env node
// cdp-shot.js — CDP 截图/执行 JS 工具（零依赖，用 Node 全局 WebSocket + fetch）。
// 配合 dev-cdp.sh 开启的 --remote-debugging-port=9333 使用。
//
// 用法：
//   node cdp-shot.js targets                 # 列出所有 page targets
//   node cdp-shot.js shot <out.png> [idx]     # 截图（idx 默认第一个非 devtools page）
//   node cdp-shot.js exec "<js>" [idx]        # 在页面执行 JS，打印结果
//   node cdp-shot.js shotafter "<js>" <out.png> [idx]  # 执行 JS 后截图
//   node cdp-shot.js dump [out.json]          # 输出页面可见可交互元素 + 文本块清单（Agent 开局先跑这个）
//
// 执行 JS 时可用 await（awaitPromise:true）。CDP 仅绑 127.0.0.1，安全。
const CDP = process.env.CDP_URL || 'http://127.0.0.1:9333'

async function getTargets() {
  const r = await fetch(`${CDP}/json`)
  return r.json()
}

async function pickTarget(idx) {
  const all = await getTargets()
  const pages = all.filter(t => t.type === 'page' && !t.url.startsWith('devtools://'))
  if (pages.length === 0) throw new Error('无可用 page target（客户端窗口未就绪？）')
  const t = idx != null ? pages[idx] : pages[0]
  return { t, pages }
}

class Client {
  constructor(ws) { this.ws = ws; this.id = 0; this.pending = new Map() }
  static async open(url) {
    const ws = new WebSocket(url)
    await new Promise((res, rej) => { ws.onopen = res; ws.onerror = rej })
    const c = new Client(ws)
    ws.onmessage = e => {
      const m = JSON.parse(e.data)
      if (m.id && c.pending.has(m.id)) {
        const { res, rej } = c.pending.get(m.id); c.pending.delete(m.id)
        m.error ? rej(new Error(m.error.message)) : res(m.result)
      }
    }
    return c
  }
  send(method, params = {}) {
    const id = ++this.id
    this.ws.send(JSON.stringify({ id, method, params }))
    return new Promise((res, rej) => this.pending.set(id, { res, rej }))
  }
  close() { this.ws.close() }
}

async function withClient(target, fn) {
  const c = await Client.open(target.webSocketDebuggerUrl)
  try { return await fn(c) } finally { c.close() }
}

async function shot(target, out) {
  return withClient(target, async c => {
    await c.send('Page.enable')
    const r = await c.send('Page.captureScreenshot', { format: 'png' })
    const { writeFileSync } = await import('node:fs')
    writeFileSync(out, Buffer.from(r.data, 'base64'))
    return out
  })
}

async function exec(target, expr) {
  return withClient(target, async c => {
    await c.send('Runtime.enable')
    const r = await c.send('Runtime.evaluate', { expression: expr, awaitPromise: true, returnByValue: true })
    return r.result?.value
  })
}

// 在页面内执行的采集函数（必须自包含，不能引用外部闭包变量——靠 Function.toString 序列化注入）。
// 可见性判断不能用 offsetParent（fixed 元素恒为 null），要用 getComputedStyle + getBoundingClientRect。
function dumpPage() {
  const vis = el => {
    const s = getComputedStyle(el)
    if (s.display === 'none' || s.visibility === 'hidden' || parseFloat(s.opacity) <= 0.1) return false
    const r = el.getBoundingClientRect()
    return r.width > 5 && r.height > 5
  }
  // 视口内过滤：rect 尺寸达标但整体移出视口（如 left:-9999px）的元素对 Agent 无意义
  const inViewport = r => r.bottom > 0 && r.right > 0 && r.top < innerHeight && r.left < innerWidth
  const rectOf = el => {
    const r = el.getBoundingClientRect()
    return { x: Math.round(r.x), y: Math.round(r.y), width: Math.round(r.width), height: Math.round(r.height) }
  }
  const clean = t => (t || '').replace(/\s+/g, ' ').trim()
  const byPos = (a, b) => a.rect.y - b.rect.y || a.rect.x - b.rect.x

  const elements = [...document.querySelectorAll('button, a, [role="button"], input, select, textarea, [onclick]')]
    .filter(vis)
    .filter(el => inViewport(el.getBoundingClientRect()))
    .map(el => ({
      tag: el.tagName.toLowerCase(),
      type: el.getAttribute('type') || '',
      text: clean(el.textContent).slice(0, 60),
      placeholder: el.getAttribute('placeholder') || '',
      value: ['input', 'textarea', 'select'].includes(el.tagName.toLowerCase()) ? String(el.value || '').slice(0, 60) : '',
      ariaLabel: el.getAttribute('aria-label') || '',
      rect: rectOf(el),
      disabled: !!el.disabled,
    }))
    .sort(byPos)

  const textBlocks = []
  const seen = new Set()
  const add = el => {
    const text = clean(el.textContent)
    if (!text || seen.has(text)) return
    seen.add(text)
    textBlocks.push({ text: text.slice(0, 80), rect: rectOf(el) })
  }
  document.querySelectorAll('h1,h2,h3,h4,h5,h6,label,th').forEach(el => { if (vis(el)) add(el) })
  document.querySelectorAll('div').forEach(el => {
    if (!vis(el) || el.children.length > 0) return
    if (clean(el.textContent).length >= 4) add(el)
  })
  textBlocks.sort(byPos)

  return {
    url: location.href,
    viewport: { width: innerWidth, height: innerHeight },
    elements,
    textBlocks: textBlocks.slice(0, 150),
  }
}

async function dump(target) {
  return withClient(target, async c => {
    await c.send('Runtime.enable')
    const r = await c.send('Runtime.evaluate', {
      expression: '(' + dumpPage.toString() + ')()',
      awaitPromise: true,
      returnByValue: true,
    })
    return r.result?.value
  })
}

async function main() {
  const [, , cmd, ...args] = process.argv
  if (cmd === 'targets') {
    const { pages } = await pickTarget()
    pages.forEach((t, i) => console.log(`[${i}] ${t.title} | ${t.url}`))
    return
  }
  if (cmd === 'shot') {
    const [out, idxStr] = args; const idx = idxStr ? +idxStr : null
    const { t } = await pickTarget(idx); console.log('截图中:', t.title, t.url)
    console.log('已保存:', await shot(t, out)); return
  }
  if (cmd === 'exec') {
    const [expr, idxStr] = args; const idx = idxStr ? +idxStr : null
    const { t } = await pickTarget(idx); console.log('执行:', expr)
    console.log('结果:', JSON.stringify(await exec(t, expr), null, 2)); return
  }
  if (cmd === 'shotafter') {
    const [expr, out, idxStr] = args; const idx = idxStr ? +idxStr : null
    const { t } = await pickTarget(idx)
    await exec(t, expr); await new Promise(r => setTimeout(r, 800))
    console.log('已保存:', await shot(t, out)); return
  }
  if (cmd === 'dump') {
    const [out] = args
    const { t } = await pickTarget(null)
    const data = await dump(t)
    if (!data) { console.error('错误: 页面返回空结果'); process.exit(1) }
    const json = JSON.stringify(data, null, 2)
    if (out) {
      const { writeFileSync } = await import('node:fs')
      writeFileSync(out, json, 'utf8')
      console.log('已保存:', out, `(${data.elements.length} 个元素, ${data.textBlocks.length} 个文本块)`)
    } else {
      console.error(`# ${t.title} | ${data.url} | ${data.elements.length} 个元素, ${data.textBlocks.length} 个文本块`)
      console.log(json)
    }
    return
  }
  console.error('用法: targets | shot <png> [idx] | exec "<js>" [idx] | shotafter "<js>" <png> [idx] | dump [out.json]')
  process.exit(1)
}
main().catch(e => { console.error('错误:', e.message); process.exit(1) })
