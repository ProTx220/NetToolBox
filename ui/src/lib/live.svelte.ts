// The live channel and everything it keeps up to date: the backend heartbeat, the latest snapshot
// of every device, and short histories for the charts of devices that are open.

import { api, type Alert, type Issue, type Mute, type Snapshot, type Tick } from './api'
import type { Point } from './LiveChart.svelte'

export type LinkState = 'connecting' | 'live' | 'down'

const HISTORY_MS = 5 * 60_000

type Msg =
  | Tick
  | { type: 'device'; deviceId: string; snapshot: Snapshot }
  | { type: 'removed'; deviceId: string }
  | { type: 'alert'; deviceId: string; alert: Alert }
  | { type: 'open'; path: string }

const SEEN = 'ntb.alerts.seen'
const ALERTS = 1000 // kept on the page

class Live {
  link = $state<LinkState>('connecting')
  tick = $state<Tick | null>(null)
  heap = $state<Point[]>([])
  snapshots = $state<Record<string, Snapshot>>({})
  // deviceId -> series key ("rx:lan", "tx:lan", "rsrp:1-1") -> points
  history = $state<Record<string, Record<string, Point[]>>>({})

  // Devices we restarted on purpose (reboot, firmware, restored backup): "Restarting", not a problem.
  restarts = $state<Record<string, { at: number; down: boolean; uptime: number }>>({})

  // The alert journal, newest first, and the highest alert someone has looked at in this browser.
  alerts = $state<Alert[]>([])
  mutes = $state<Mute[]>([])
  seen = $state(Number(localStorage.getItem(SEEN) ?? 0))

  // Asked before the channel is opened again: false when this page has to begin anew.
  check: () => Promise<boolean> = async () => true

  // Told of alerts that begin or end while the page is open, also of those that came while the line was down.
  onNews: (a: Alert) => void = () => {}
  // A notification of the desktop app was clicked.
  onOpen: (path: string) => void = () => {}

  #opened = false
  #ws: WebSocket | null = null
  #closed = false
  #delay = 500
  #watching = new Map<string, number>()

  start() {
    this.#closed = false
    this.#open()
  }

  stop() {
    this.#closed = true
    this.#ws?.close()
  }

  // Polls the device fast while the returned function has not been called.
  watch(id: string): () => void {
    this.#watching.set(id, (this.#watching.get(id) ?? 0) + 1)
    this.#send({ type: 'watch', id })
    return () => {
      const n = (this.#watching.get(id) ?? 1) - 1
      if (n <= 0) {
        this.#watching.delete(id)
        this.#send({ type: 'unwatch', id })
      } else this.#watching.set(id, n)
    }
  }

  async loadAlerts() {
    const r = await api.alerts()
    this.alerts = r.alerts
    this.mutes = r.mutes
  }

  async #catchUp() {
    const before = new Map(this.alerts.map((a) => [a.id, a]))
    const top = this.alerts[0]?.id ?? 0
    await this.loadAlerts()
    for (const a of this.alerts.toReversed()) {
      const b = before.get(a.id)
      if (b ? b.end !== a.end || b.told !== a.told : a.id > top) this.onNews(a)
    }
  }

  // The badge starts over: everything there is now has been looked at.
  markSeen() {
    const top = this.alerts[0]?.id ?? 0
    if (top <= this.seen) return
    this.seen = top
    localStorage.setItem(SEEN, String(top))
  }

  expectRestart(id: string) {
    this.restarts[id] = { at: Date.now(), down: false, uptime: this.snapshots[id]?.health?.uptimeSec ?? 0 }
  }

  // What needs attention on a device; nothing while it restarts because we asked it to.
  issues(id: string): Issue[] {
    return this.restarts[id] ? [] : (this.snapshots[id]?.issues ?? [])
  }

  seed(snapshots: Snapshot[]) {
    for (const s of snapshots) if (s.checkedAt && !s.checkedAt.startsWith('0001')) this.#store(s)
  }

  #open() {
    this.link = 'connecting'
    const proto = location.protocol === 'https:' ? 'wss:' : 'ws:'
    const ws = new WebSocket(`${proto}//${location.host}/api/v1/ws`)
    this.#ws = ws
    ws.onopen = () => {
      this.#delay = 500
      this.link = 'live'
      if (this.#opened) this.#catchUp().catch(() => {}) // what came while the line was down
      this.#opened = true
      for (const id of this.#watching.keys()) this.#send({ type: 'watch', id })
    }
    ws.onmessage = (e) => this.#on(JSON.parse(e.data) as Msg)
    ws.onclose = () => {
      if (this.#closed) return
      this.link = 'down'
      setTimeout(() => this.#again(), (this.#delay = Math.min(this.#delay * 2, 10_000)))
    }
  }

  // The channel also ends when the user is signed out or may do something else now.
  async #again() {
    if (this.#closed) return
    const ok = await this.check()
    if (ok && !this.#closed) this.#open()
  }

  #send(m: object) {
    if (this.#ws?.readyState === WebSocket.OPEN) this.#ws.send(JSON.stringify(m))
  }

  #on(m: Msg) {
    switch (m.type) {
      case 'tick': {
        this.tick = m
        const t = Date.parse(m.time)
        this.heap = [...this.heap.filter((p) => p.t > t - HISTORY_MS), { t, v: m.heapMB }]
        break
      }
      case 'device':
        this.#store(m.snapshot)
        break
      case 'alert': {
        const i = this.alerts.findIndex((a) => a.id === m.alert.id)
        if (i >= 0) this.alerts[i] = m.alert
        else this.alerts = [m.alert, ...this.alerts].slice(0, ALERTS)
        this.onNews(m.alert)
        break
      }
      case 'open':
        this.onOpen(m.path)
        break
      case 'removed': {
        const { [m.deviceId]: _s, ...rest } = this.snapshots
        this.snapshots = rest
        const { [m.deviceId]: _h, ...hist } = this.history
        this.history = hist
        break
      }
    }
  }

  #store(s: Snapshot) {
    this.snapshots[s.deviceId] = s
    const r = this.restarts[s.deviceId]
    if (r) {
      // Back when it was away and answers again, or when its uptime started over; 10 minutes is too long.
      const back = s.state === 'online' && ((r.down && !s.misses) || (s.health?.uptimeSec ?? r.uptime) < r.uptime)
      if (back || Date.now() - r.at > 10 * 60_000) delete this.restarts[s.deviceId]
      else if (s.state !== 'online' || s.misses) r.down = true
    }
    if (s.state !== 'online' || s.misses) return // a lost poll repeats old figures
    const t = Date.parse(s.checkedAt)
    const h = (this.history[s.deviceId] ??= {})
    const add = (key: string, v: number | undefined) => {
      if (v === undefined || v === null) return
      const pts = (h[key] ?? []).filter((p) => p.t > t - HISTORY_MS)
      if (pts.length && pts[pts.length - 1].t >= t) return
      pts.push({ t, v })
      h[key] = pts
    }
    for (const i of s.interfaces ?? []) {
      add(`rx:${i.id}`, i.rxBps)
      add(`tx:${i.id}`, i.txBps)
    }
    for (const m of s.modems ?? []) add(`rsrp:${m.id}`, m.rsrp)
  }
}

export const live = new Live()
