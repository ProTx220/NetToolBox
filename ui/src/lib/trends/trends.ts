import type { Trends, TrendSeries } from '../api'

export const MIN = 60_000
export const HOUR = 60 * MIN
export const DAY = 24 * HOUR

export const spans = [
  { key: '3h', label: '3 hours', ms: 3 * HOUR },
  { key: 'day', label: 'Day', ms: DAY },
  { key: 'week', label: 'Week', ms: 7 * DAY },
  { key: 'month', label: 'Month', ms: 30 * DAY },
  { key: 'year', label: 'Year', ms: 365 * DAY },
] as const

// The older, the coarser: how long one step is of what is still kept from this time.
export function finest(t: number): number {
  const age = Date.now() - t
  return age < 3 * DAY ? MIN : age < 40 * DAY ? 15 * MIN : 2 * HOUR
}

// What a span as a whole was like.
export function overall(s: TrendSeries, low: boolean): { avg?: number; peak?: number } {
  let sum = 0
  let n = 0
  let peak: number | undefined
  s.avg.forEach((v, i) => {
    if (v === null) return
    sum += v
    n++
    const p = s.peak[i]!
    if (peak === undefined || (low ? p < peak : p > peak)) peak = p
  })
  return n ? { avg: sum / n, peak } : {}
}

// Times on the axis: round ones of the local clock, not more than fit.
export function timeTicks(from: number, to: number, most: number): { t: number; label: string }[] {
  const span = to - from
  const step = [5 * MIN, 10 * MIN, 30 * MIN, HOUR, 2 * HOUR, 4 * HOUR, 6 * HOUR, 12 * HOUR].find((s) => Math.floor(span / s) <= most && span <= 3 * DAY)
  const out: { t: number; label: string }[] = []
  const day = (d: Date) => d.toLocaleDateString('en-GB', { day: 'numeric', month: 'short' })
  if (step) {
    const d = new Date(from)
    d.setHours(0, 0, 0, 0)
    // Counted from midnight, so 4 hours are 4:00, 8:00 ... in every time zone.
    for (let t = d.getTime(); t < to; t += step) {
      if (t < from) continue
      const at = new Date(t)
      const midnight = at.getHours() === 0 && at.getMinutes() === 0
      out.push({ t, label: midnight ? day(at) : at.toLocaleTimeString('en-GB', { hour: '2-digit', minute: '2-digit' }) })
    }
    return out
  }
  const months = span > 100 * DAY
  const d = new Date(from)
  d.setHours(0, 0, 0, 0)
  if (months) d.setDate(1)
  const by = months ? Math.ceil(span / (30 * DAY) / most) : Math.ceil(span / DAY / most)
  for (; d.getTime() < to; months ? d.setMonth(d.getMonth() + by) : d.setDate(d.getDate() + by)) {
    if (d.getTime() < from) continue
    out.push({
      t: d.getTime(),
      label: months ? d.toLocaleDateString('en-GB', d.getMonth() === 0 ? { month: 'short', year: 'numeric' } : { month: 'short' }) : day(d),
    })
  }
  return out
}

// "30 Dec, 14:05", with the year when it is not this one.
export function moment(t: number): string {
  const d = new Date(t)
  return d.toLocaleString('en-GB', {
    day: 'numeric',
    month: 'short',
    ...(d.getFullYear() === new Date().getFullYear() ? {} : { year: 'numeric' }),
    hour: '2-digit',
    minute: '2-digit',
  })
}

export function clockOf(t: number): string {
  return new Date(t).toLocaleTimeString('en-GB', { hour: '2-digit', minute: '2-digit' })
}

// "14:05 to 17:05, 30 Dec"
export function between(from: number, to: number): string {
  const same = new Date(from).toDateString() === new Date(to).toDateString()
  return same ? `${moment(from)} to ${clockOf(to)}` : `${moment(from)} to ${moment(to)}`
}

export interface Happened {
  t: number
  end?: number
  kind: 'away' | 'planned' | 'restart' | 'firmware'
  text: string
}

// Absences, restarts and new firmware, newest first.
export function happened(v: Trends, lasts: (ms: number) => string): Happened[] {
  const out: Happened[] = []
  for (const o of v.outages) {
    const t = Date.parse(o.start)
    const end = o.end ? Date.parse(o.end) : undefined
    const long = end ? `Did not answer for ${lasts(Math.max(1000, end - t))}` : 'Does not answer since then'
    out.push({ t, end, kind: o.planned ? 'planned' : 'away', text: o.planned ? `${long}, in a maintenance window` : long })
  }
  for (const c of v.changes) out.push({ t: Date.parse(c.time), kind: 'firmware', text: `Firmware ${c.from} became ${c.to}` })
  v.series.restart?.peak.forEach((r, i) => {
    if (!r) return
    // No more is known than the step it fell into.
    const t = v.from + i * v.step
    const end = t + v.step
    out.push({ t, end, kind: 'restart', text: v.step > 2 * MIN ? `Restarted between ${clockOf(t)} and ${clockOf(end)}` : 'Restarted' })
  })
  return out.sort((a, b) => b.t - a.t)
}
