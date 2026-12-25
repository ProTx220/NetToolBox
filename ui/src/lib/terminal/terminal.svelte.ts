// SSH terminals, one per device. A terminal outlives its tab: switching to Overview and back keeps the
// session and what is on the screen. It ends when the device page is left.
import { copy } from '../clipboard'
import { Terminal, type ITheme } from '@xterm/xterm'
import { FitAddon } from '@xterm/addon-fit'

export type TermPhase = 'idle' | 'connecting' | 'connected' | 'closed'

export interface TermTarget {
  host: string
  port: number
  user: string
  hasPassword: boolean
}

const palettes: Record<'dark' | 'light', ITheme> = {
  dark: {
    black: '#232325',
    red: '#e5484d',
    green: '#4cc38a',
    yellow: '#e3a33b',
    blue: '#6f9ff2',
    magenta: '#c08ae8',
    cyan: '#3cc0cf',
    white: '#c8c8cc',
    brightBlack: '#85858b',
    brightRed: '#f07074',
    brightGreen: '#72d6a4',
    brightYellow: '#efbe6b',
    brightBlue: '#93b8f6',
    brightMagenta: '#d3aaf0',
    brightCyan: '#6dd3de',
    brightWhite: '#ededed',
  },
  light: {
    black: '#171717',
    red: '#c62828',
    green: '#15803d',
    yellow: '#a16207',
    blue: '#1d4ed8',
    magenta: '#9333ea',
    cyan: '#0e7d8b',
    white: '#525252',
    brightBlack: '#737373',
    brightRed: '#dc2626',
    brightGreen: '#16a34a',
    brightYellow: '#b45309',
    brightBlue: '#2563eb',
    brightMagenta: '#a855f7',
    brightCyan: '#0891b2',
    brightWhite: '#171717',
  },
}

// Colours from the page's own theme, so the terminal sits in a card like everything else.
export function themeNow(): ITheme {
  const css = getComputedStyle(document.documentElement)
  const v = (name: string) => css.getPropertyValue(name).trim()
  const light = matchMedia('(prefers-color-scheme: light)').matches
  return {
    ...palettes[light ? 'light' : 'dark'],
    background: v('--surface'),
    foreground: v('--text'),
    cursor: v('--accent'),
    cursorAccent: v('--surface'),
    selectionBackground: light ? 'rgba(14, 125, 139, 0.22)' : 'rgba(60, 192, 207, 0.28)',
  }
}

const enc = new TextEncoder()

export class DeviceTerminal {
  phase = $state<TermPhase>('idle')
  error = $state('')
  auth = $state(false) // the device refused the user or password
  keyChanged = $state<{ old: string; new: string } | null>(null)
  fingerprint = $state('')
  newKey = $state(false)
  title = $state('')
  host = $state('')
  user = $state('')
  port = $state(22)
  password = $state('') // typed for this session only; never kept

  readonly term: Terminal
  readonly fit = new FitAddon()
  readonly el: HTMLDivElement
  private ws: WebSocket | null = null
  private opened = false

  constructor(readonly deviceId: string) {
    this.term = new Terminal({
      fontFamily: "'IBM Plex Mono', ui-monospace, monospace",
      fontSize: 14,
      fontWeightBold: '600', // a real weight: a made-up bold is wider than the cells
      lineHeight: 1.15,
      cursorBlink: true,
      scrollback: 5000,
      theme: themeNow(),
      allowProposedApi: false,
    })
    this.term.loadAddon(this.fit)
    this.el = document.createElement('div')
    this.el.className = 'term-host'
    const saved = localStorage.getItem(`ntb.term.${deviceId}`)
    if (saved) {
      try {
        const s = JSON.parse(saved) as { user?: string; port?: number }
        if (s.user) this.user = s.user
        if (s.port) this.port = s.port
      } catch {
        // ignore a broken entry
      }
    }

    this.term.onData((d) => {
      if (this.phase === 'connected') this.ws?.send(enc.encode(d))
      else if (d === '\r' && this.phase === 'closed' && !this.keyChanged) this.connect() // Enter connects again
    })
    this.term.onBinary((d) => {
      if (this.phase === 'connected') this.ws?.send(Uint8Array.from(d, (c) => c.charCodeAt(0)))
    })
    this.term.onResize(({ cols, rows }) => {
      if (this.phase === 'connected') this.ws?.send(JSON.stringify({ type: 'resize', cols, rows }))
    })
    this.term.onTitleChange((t) => (this.title = t))
    // Ctrl+C copies when there is a selection (as in Windows Terminal), else it is ^C; Ctrl+Shift+C
    // always copies. Ctrl+V and Ctrl+Shift+V paste through the browser's own paste.
    this.term.attachCustomKeyEventHandler((e) => {
      if (e.type !== 'keydown' || !e.ctrlKey || e.altKey || e.metaKey) return true
      const k = e.key.toLowerCase()
      if (k === 'c' && (e.shiftKey || this.term.hasSelection())) {
        if (this.term.hasSelection()) void copy(this.term.getSelection())
        this.term.clearSelection()
        e.preventDefault()
        return false
      }
      if (k === 'v') return false // let the browser paste
      return true
    })
  }

  // Puts the terminal into host (a tab coming back) and sizes it.
  attach(host: HTMLElement) {
    host.append(this.el)
    if (!this.opened) {
      this.term.open(this.el)
      this.opened = true
    }
    this.term.options.theme = themeNow()
    this.fitNow()
    // Not in a window behind others: focusing it would bring that window to the front.
    if (!host.closest('.win') || host.closest('.win.front')) this.term.focus()
  }

  detach() {
    this.el.remove()
  }

  fitNow() {
    if (!this.el.isConnected || !this.el.clientWidth) return
    try {
      this.fit.fit()
    } catch {
      // not laid out yet
    }
  }

  private note(text: string, colour = '2') {
    this.term.write(`\r\n\x1b[${colour}m${text}\x1b[0m\r\n`)
  }

  connect(target?: TermTarget) {
    if (this.phase === 'connecting' || this.phase === 'connected') return
    this.ws?.close()
    this.error = ''
    this.auth = false
    this.keyChanged = null
    this.newKey = false
    this.title = ''
    if (target) this.host = target.host
    if (target && !this.user) this.user = target.user
    if (target && !localStorage.getItem(`ntb.term.${this.deviceId}`)) this.port = target.port
    localStorage.setItem(`ntb.term.${this.deviceId}`, JSON.stringify({ user: this.user, port: this.port }))
    this.phase = 'connecting'
    this.fitNow()

    const proto = location.protocol === 'https:' ? 'wss' : 'ws'
    const ws = new WebSocket(`${proto}://${location.host}/api/v1/devices/${this.deviceId}/terminal`)
    ws.binaryType = 'arraybuffer'
    this.ws = ws
    let ended = false
    const end = (error: string) => {
      if (ended || this.ws !== ws) return
      ended = true
      this.phase = 'closed'
      this.error = error
      this.password = ''
      this.note(error ? `Connection closed: ${error}` : 'Connection closed', error ? '31' : '2')
      if (!this.keyChanged) this.note('Press Enter to connect again')
    }
    ws.onopen = () => {
      ws.send(
        JSON.stringify({
          type: 'open',
          user: this.user,
          port: Number(this.port) || 22,
          password: this.password,
          cols: this.term.cols,
          rows: this.term.rows,
        }),
      )
    }
    ws.onmessage = (e) => {
      if (this.ws !== ws) return
      if (e.data instanceof ArrayBuffer) {
        this.term.write(new Uint8Array(e.data))
        return
      }
      const m = JSON.parse(e.data as string)
      switch (m.type) {
        case 'connecting':
          this.note(`Connecting to ${this.user}@${this.host || 'the device'}, port ${this.port}…`)
          break
        case 'connected':
          this.phase = 'connected'
          this.fingerprint = m.fingerprint
          this.newKey = m.newKey
          this.password = ''
          // The size may have changed while connecting.
          ws.send(JSON.stringify({ type: 'resize', cols: this.term.cols, rows: this.term.rows }))
          this.term.focus()
          break
        case 'closed':
          this.auth = !!m.auth
          this.keyChanged = m.keyChanged ?? null
          end(m.error ?? '')
          break
      }
    }
    ws.onerror = () => end('The connection to NetToolBox broke')
    ws.onclose = () => end(this.phase === 'connecting' ? 'NetToolBox did not open the terminal' : '')
  }

  disconnect() {
    this.ws?.close()
  }

  dispose() {
    const ws = this.ws
    this.ws = null
    ws?.close()
    this.term.dispose()
    this.el.remove()
  }
}

const terminals = new Map<string, DeviceTerminal>()

export function terminalOf(id: string): DeviceTerminal {
  let t = terminals.get(id)
  if (!t) {
    t = new DeviceTerminal(id)
    terminals.set(id, t)
  }
  return t
}

export function closeTerminal(id: string) {
  terminals.get(id)?.dispose()
  terminals.delete(id)
}
