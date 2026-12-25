// How the device list is narrowed, grouped and sorted. Kept outside the page, so coming back from a
// device shows the same list; the grouping is remembered between runs.

import type { Device } from '../api'

export type SortKey = 'name' | 'uptime' | 'load' | 'memory' | 'signal' | 'latency'

const GROUP = 'ntb.fleet.group'

class Fleet {
  q = $state('')
  site = $state('*') // '*' any, '' devices without a site
  tag = $state('')
  attention = $state(false)
  grouped = $state(localStorage.getItem(GROUP) === '1')
  closed = $state<Record<string, boolean>>({}) // folded sites
  sort = $state<{ key: SortKey; down: boolean }>({ key: 'name', down: false })

  setGrouped(on: boolean) {
    this.grouped = on
    localStorage.setItem(GROUP, on ? '1' : '0')
  }

  by(key: SortKey) {
    // Figures are looked at from the largest, names from A.
    this.sort = this.sort.key === key ? { key, down: !this.sort.down } : { key, down: key !== 'name' }
  }

  clear() {
    this.q = this.tag = ''
    this.site = '*'
    this.attention = false
  }
}

export const fleet = new Fleet()

const collate = new Intl.Collator(undefined, { numeric: true, sensitivity: 'base' })
export const compare = collate.compare

export const sitesOf = (devices: Device[]) =>
  [...new Set(devices.map((d) => d.site ?? '').filter(Boolean))].sort(compare)

// "Core" and "core" are one tag; the spelling met first is shown.
export function tagsOf(devices: Device[]): string[] {
  const seen = new Map<string, string>()
  for (const d of devices) for (const t of d.tags ?? []) if (!seen.has(t.toLowerCase())) seen.set(t.toLowerCase(), t)
  return [...seen.values()].sort(compare)
}

export const hasTag = (d: Device, tag: string) => !!d.tags?.some((t) => t.toLowerCase() === tag.toLowerCase())
