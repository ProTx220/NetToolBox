// What the Tools tab of a device is doing. It lives outside the tab, so a ping goes on while other tabs
// of the same device are open; the device page stops it when it closes.

import { api, errorText, type LookupResult, type PingResult, type TraceResult } from '../api'

export type Tool = 'ping' | 'traceroute' | 'lookup' | 'speedtest'

export interface Packet {
  t: number // ms
  ms: number | null // null = lost
}

const KEEP_PACKETS = 600 // ten minutes of pinging
const HOSTS_KEY = 'ntb.tools.hosts'

function aborted(e: unknown) {
  return e instanceof DOMException && e.name === 'AbortError'
}

export function recentHosts(): string[] {
  try {
    const v = JSON.parse(localStorage.getItem(HOSTS_KEY) ?? '[]')
    return Array.isArray(v) ? v.filter((h) => typeof h === 'string') : []
  } catch {
    return []
  }
}

function remember(host: string) {
  const list = [host, ...recentHosts().filter((h) => h !== host)].slice(0, 12)
  localStorage.setItem(HOSTS_KEY, JSON.stringify(list))
}

// One tool's run: one request at a time.
class Run<T> {
  running = $state(false)
  result = $state<T | null>(null)
  error = $state('')
  host = $state('')
  started = $state(0)
  #abort: AbortController | null = null

  async go(host: string, work: (signal: AbortSignal) => Promise<T>): Promise<boolean> {
    this.#abort?.abort()
    const a = (this.#abort = new AbortController())
    this.running = true
    this.error = ''
    this.host = host
    this.started = Date.now()
    try {
      this.result = await work(a.signal)
      return true
    } catch (e) {
      if (!aborted(e)) this.error = errorText(e)
      return false
    } finally {
      if (this.#abort === a) {
        this.running = false
        this.#abort = null
      }
    }
  }

  stop() {
    this.#abort?.abort()
    this.#abort = null
    this.running = false
  }
}

class Pinger extends Run<PingResult> {
  packets = $state<Packet[]>([])
  keepGoing = $state(false) // ping again when a run ends
  #timer: ReturnType<typeof setTimeout> | undefined
  #series = 0 // a stopped series must not touch the next one

  async start(id: string, host: string, ipv6: boolean, again: boolean) {
    clearTimeout(this.#timer)
    this.packets = []
    this.keepGoing = again
    await this.#once(id, host, ipv6, ++this.#series)
  }

  async #once(id: string, host: string, ipv6: boolean, series: number) {
    const ok = await this.go(host, (signal) => api.ping(id, host, ipv6, signal))
    if (series !== this.#series) return
    const r = this.result
    if (ok && r) {
      // The device sends a packet a second and answers when all are back.
      const end = Date.now()
      const n = r.replies.length
      const add = r.replies.map((p, i) => ({ t: end - (n - 1 - i) * 1000, ms: p.ms }))
      this.packets = [...this.packets, ...add].slice(-KEEP_PACKETS)
    }
    if (ok && this.keepGoing && !r?.problem) this.#timer = setTimeout(() => this.#once(id, host, ipv6, series), 1000)
    else this.keepGoing = false
  }

  halt() {
    this.#series++
    clearTimeout(this.#timer)
    this.keepGoing = false
    this.stop()
  }
}

// "https://example.com:8443/a" -> "example.com", as the backend takes it; people paste from the browser.
export function hostOf(text: string): string {
  const t = text.trim()
  if (!t.includes('://')) return t
  try {
    return new URL(t).hostname.replace(/^\[|\]$/g, '')
  } catch {
    return t
  }
}

export class DeviceTools {
  tool = $state<Tool>('ping')
  host = $state('')
  ipv6 = $state(false)
  again = $state(false) // keep pinging
  ping = new Pinger()
  trace = new Run<TraceResult>()
  lookup = new Run<LookupResult>()

  constructor(readonly id: string) {}

  run(tool: Exclude<Tool, 'speedtest'>, host: string, again = false) {
    host = hostOf(host)
    if (!host) return
    this.tool = tool
    this.host = host
    if (tool === 'ping') this.again = again
    remember(host)
    if (tool === 'ping') this.ping.start(this.id, host, this.ipv6, again)
    else if (tool === 'traceroute') this.trace.go(host, (s) => api.traceroute(this.id, host, this.ipv6, s))
    else this.lookup.go(host, (s) => api.lookup(this.id, host, s))
  }

  stop() {
    this.ping.halt()
    this.trace.stop()
    this.lookup.stop()
  }
}

const all = new Map<string, DeviceTools>()

export function toolsOf(id: string): DeviceTools {
  let t = all.get(id)
  if (!t) all.set(id, (t = new DeviceTools(id)))
  return t
}

// Ping statistics of the packets kept.
export function pingStats(packets: Packet[]) {
  const ms = packets.flatMap((p) => (p.ms === null ? [] : [p.ms]))
  const lost = packets.length - ms.length
  return {
    sent: packets.length,
    lost,
    lossPct: packets.length ? (lost * 100) / packets.length : 0,
    min: ms.length ? Math.min(...ms) : undefined,
    avg: ms.length ? ms.reduce((a, b) => a + b, 0) / ms.length : undefined,
    max: ms.length ? Math.max(...ms) : undefined,
    // Jitter: the mean change between replies in a row.
    jitter: ms.length > 1 ? ms.slice(1).reduce((a, v, i) => a + Math.abs(v - ms[i]), 0) / (ms.length - 1) : undefined,
  }
}
