import type { Device, MaintenanceWindow, UpdateRow } from '../api'
import { dateTime } from '../format'

const SHORT = ['Sun', 'Mon', 'Tue', 'Wed', 'Thu', 'Fri', 'Sat']
export const WEEK = [1, 2, 3, 4, 5, 6, 0] // as it is read here, from Monday

export const dayName = (d: number) => SHORT[d]

// "Every day", "Mon to Fri", "Sat, Sun"
export function days(list: number[]): string {
  const on = WEEK.map((d) => list.includes(d))
  if (on.every(Boolean)) return 'Every day'
  const out: string[] = []
  for (let i = 0; i < 7; i++) {
    if (!on[i]) continue
    let j = i
    while (on[j + 1]) j++
    if (j - i >= 2) out.push(`${SHORT[WEEK[i]]} to ${SHORT[WEEK[j]]}`)
    else for (let k = i; k <= j; k++) out.push(SHORT[WEEK[k]])
    i = j
  }
  return out.join(', ')
}

export const hours = (w: Pick<MaintenanceWindow, 'from' | 'to'>) =>
  w.from === w.to ? `from ${w.from} for a whole day` : `${w.from} to ${w.to}${w.to < w.from ? ' the next day' : ''}`

// The windows a site follows: its own, or those for all when it has none. The backend decides the same way.
export function windowsFor(site: string, windows: MaintenanceWindow[]): MaintenanceWindow[] {
  const own = windows.filter((w) => w.sites?.includes(site))
  return own.length ? own : windows.filter((w) => !w.sites?.length)
}

// When the devices of a site may be worked on next.
export function nextFor(site: string, windows: MaintenanceWindow[]): { open: boolean; text: string } | null {
  const list = windowsFor(site, windows).filter((w) => w.next)
  if (!list.length) return null
  if (list.some((w) => w.open)) return { open: true, text: 'Open now' }
  const next = list.map((w) => w.next!).sort((a, b) => Date.parse(a) - Date.parse(b))[0]
  return { open: false, text: dateTime(next) }
}

export function uncovered(devices: Device[], windows: MaintenanceWindow[]): string[] {
  const sites = [...new Set(devices.map((d) => d.site ?? ''))]
  return sites.filter((s) => !windowsFor(s, windows).length).map((s) => s || 'devices without a site')
}

export function updateState(r: UpdateRow): { led: 'on' | 'warn' | 'fault' | 'off'; text: string } {
  switch (r.state) {
    case 'available':
      return { led: 'warn', text: `${r.latest} is out` }
    case 'current':
      return { led: 'on', text: 'Up to date' }
    case 'checking':
      return { led: 'off', text: 'Looking' }
    case 'failed':
      return { led: 'fault', text: r.error || 'Could not be checked' }
    case 'elsewhere':
      return { led: 'off', text: r.note || 'Updated in another place' }
  }
  return { led: 'off', text: 'Not checked yet' }
}
