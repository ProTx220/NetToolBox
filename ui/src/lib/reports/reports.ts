// The periods people ask for, as first and last day. Weeks begin on Monday.
export const PERIODS = [
  { key: 'week', text: 'This week' },
  { key: 'last-week', text: 'Last week' },
  { key: 'month', text: 'This month' },
  { key: 'last-month', text: 'Last month' },
  { key: 'days', text: 'Other days' },
]

const iso = (d: Date) => d.toLocaleDateString('sv-SE') // 2026-12-24, local time

export function span(key: string, now = new Date()): [string, string] {
  const day = (y: number, m: number, d: number) => iso(new Date(y, m, d))
  const [y, m, d] = [now.getFullYear(), now.getMonth(), now.getDate()]
  const monday = d - ((now.getDay() + 6) % 7)
  switch (key) {
    case 'week':
      return [day(y, m, monday), iso(now)]
    case 'last-week':
      return [day(y, m, monday - 7), day(y, m, monday - 1)]
    case 'last-month':
      return [day(y, m - 1, 1), day(y, m, 0)]
  }
  return [day(y, m, 1), iso(now)]
}

// Cut, not rounded: 100% is only what never failed.
export function percent(v: number | undefined): string {
  if (v === undefined) return '—'
  return v >= 100 ? '100%' : `${(Math.floor(v * 100 + 1e-6) / 100).toFixed(2)}%`
}

export function lasted(sec: number | undefined): string {
  if (!sec || sec <= 0) return '0'
  if (sec < 60) return `${Math.floor(sec)} s`
  if (sec < 3600) return `${Math.floor(sec / 60)} min`
  if (sec < 48 * 3600) return `${Math.floor(sec / 3600)} h ${Math.floor((sec % 3600) / 60)} min`
  return `${Math.floor(sec / 86400)} d ${Math.floor((sec % 86400) / 3600)} h`
}

export const dayText = (day: string, year = false) =>
  new Date(`${day}T00:00`).toLocaleDateString('en-GB', { day: 'numeric', month: 'short', year: year ? 'numeric' : undefined })

export const EVERY: Record<string, string> = { day: 'Every day', week: 'Every week', month: 'Every month' }
export const ABOUT: Record<string, string> = { day: 'each day, about the day before', week: 'on Monday, about the week before', month: 'on the 1st, about the month before' }
