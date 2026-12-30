export function duration(sec: number): string {
  const d = Math.floor(sec / 86400)
  const h = Math.floor((sec % 86400) / 3600)
  const m = Math.floor((sec % 3600) / 60)
  const s = Math.floor(sec % 60)
  if (d > 0) return `${d}d ${h}h`
  if (h > 0) return `${h}h ${m}m`
  if (m > 0) return `${m}m ${s}s`
  return `${s}s`
}

export function clock(iso: string | Date): string {
  return new Date(iso).toLocaleTimeString('en-GB', { hour12: false })
}

export function dateTime(iso: string): string {
  return new Date(iso).toLocaleString('en-GB', {
    day: 'numeric',
    month: 'short',
    hour: '2-digit',
    minute: '2-digit',
    hour12: false,
  })
}

// "29 Jan 2027"
export const date = (iso: string) => new Date(iso).toLocaleDateString('en-GB', { day: 'numeric', month: 'short', year: 'numeric' })

// "12 s ago", "4 min ago"
export function ago(iso: string, now = Date.now()): string {
  const s = Math.max(0, Math.round((now - Date.parse(iso)) / 1000))
  if (s < 5) return 'just now'
  if (s < 60) return `${s} s ago`
  if (s < 3600) return `${Math.round(s / 60)} min ago`
  return `${Math.round(s / 3600)} h ago`
}

// "for 5 min", "for 3 h"; empty for less than a minute.
export function lasting(since: string | undefined, now: number): string {
  const min = since ? Math.floor((now - Date.parse(since)) / 60_000) : 0
  if (min < 1) return ''
  if (min < 60) return `for ${min} min`
  if (min < 48 * 60) return `for ${Math.floor(min / 60)} h`
  return `for ${Math.floor(min / 1440)} days`
}

const OS: Record<string, string> = { windows: 'Windows', linux: 'Linux', darwin: 'macOS' }
export const osName = (os: string) => OS[os] ?? os

export function bitRate(bps: number | undefined): string {
  if (bps === undefined || bps === null) return '—'
  const units = ['bit/s', 'kbit/s', 'Mbit/s', 'Gbit/s']
  let v = bps
  let i = 0
  while (v >= 1000 && i < units.length - 1) {
    v /= 1000
    i++
  }
  return `${v >= 100 || i === 0 ? v.toFixed(0) : v.toFixed(1)} ${units[i]}`
}

// The speed of a link: "1 Gbit/s", "2.5 Gbit/s", "100 Mbit/s".
export const linkSpeed = (mbps: number) => (mbps >= 1000 ? `${mbps / 1000} Gbit/s` : `${mbps} Mbit/s`)

// Same unit scale as bitRate, for chart axes (value in bit/s -> number in the chosen unit).
export function rateUnit(maxBps: number): { div: number; unit: string } {
  if (maxBps >= 1e9) return { div: 1e9, unit: 'Gbit/s' }
  if (maxBps >= 1e6) return { div: 1e6, unit: 'Mbit/s' }
  if (maxBps >= 1e3) return { div: 1e3, unit: 'kbit/s' }
  return { div: 1, unit: 'bit/s' }
}

export function bytes(n: number | undefined): string {
  if (n === undefined || n === null) return '—'
  const units = ['B', 'KB', 'MB', 'GB', 'TB']
  let v = n
  let i = 0
  while (v >= 1024 && i < units.length - 1) {
    v /= 1024
    i++
  }
  return `${v >= 100 || i === 0 ? v.toFixed(0) : v.toFixed(1)} ${units[i]}`
}

export function num(v: number | undefined, digits = 0, unit = ''): string {
  if (v === undefined || v === null) return '—'
  const tight = unit === '%' || unit.startsWith('°')
  return `${v.toFixed(digits)}${unit ? (tight ? '' : ' ') + unit : ''}`
}

// LTE RSRP bands as used by Teltonika's WebUI and most operators.
export type Quality = 'excellent' | 'good' | 'fair' | 'poor'

export function rsrpQuality(v: number | undefined): Quality | undefined {
  if (v === undefined || v === null) return undefined
  if (v >= -80) return 'excellent'
  if (v >= -90) return 'good'
  if (v >= -100) return 'fair'
  return 'poor'
}

export function rsrqQuality(v: number | undefined): Quality | undefined {
  if (v === undefined || v === null) return undefined
  if (v >= -10) return 'excellent'
  if (v >= -15) return 'good'
  if (v >= -20) return 'fair'
  return 'poor'
}

export function sinrQuality(v: number | undefined): Quality | undefined {
  if (v === undefined || v === null) return undefined
  if (v >= 20) return 'excellent'
  if (v >= 13) return 'good'
  if (v >= 0) return 'fair'
  return 'poor'
}

export function rssiQuality(v: number | undefined): Quality | undefined {
  if (v === undefined || v === null) return undefined
  if (v >= -65) return 'excellent'
  if (v >= -75) return 'good'
  if (v >= -85) return 'fair'
  return 'poor'
}

export const qualityText: Record<Quality, string> = {
  excellent: 'Excellent',
  good: 'Good',
  fair: 'Fair',
  poor: 'Poor',
}

export const stateText: Record<string, string> = {
  unknown: 'Not checked yet',
  online: 'Online',
  offline: 'Not answering',
  auth_failed: 'Login refused',
  error: 'Error',
  no_controller: 'Controller not answering',
}

export function stateLed(s: string | undefined): 'on' | 'warn' | 'fault' | 'off' {
  switch (s) {
    case 'online':
      return 'on'
    case 'auth_failed':
    case 'error':
      return 'warn'
    case 'offline':
      return 'fault'
    default:
      return 'off'
  }
}

// How a neighbor is known.
export const protoText: Record<string, string> = {
  mndp: 'MNDP',
  lldp: 'LLDP',
  cdp: 'CDP',
  uplink: 'Uplink',
  mesh: 'Wireless uplink',
  uisp: 'UISP map',
  airmax: 'Radio link',
}
