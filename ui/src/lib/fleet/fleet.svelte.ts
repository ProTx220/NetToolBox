// How the device list is narrowed, grouped and sorted. Kept outside the page, so coming back from a
// device shows the same list; the grouping is remembered between runs.

import type { Device, Group } from '../api'

export type SortKey = 'name' | 'uptime' | 'load' | 'memory' | 'signal' | 'latency' | `f:${string}` // f: an own field

const GROUP = 'ntb.fleet.group'

class Fleet {
  q = $state('')
  site = $state('*') // '*' any, '' devices without a site
  group = $state('') // of this site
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
    this.sort = this.sort.key === key ? { key, down: !this.sort.down } : { key, down: key !== 'name' && !key.startsWith('f:') }
  }

  clear() {
    this.q = this.tag = this.group = ''
    this.site = '*'
    this.attention = false
  }
}

export const fleet = new Fleet()

const collate = new Intl.Collator(undefined, { numeric: true, sensitivity: 'base' })
export const compare = collate.compare

export const sitesOf = (devices: Device[]) =>
  [...new Set(devices.map((d) => d.site ?? '').filter(Boolean))].sort(compare)

export const sameGroup = (a: Group, b: Group) => a.site === b.site && a.name === b.name
export const inGroup = (d: Device, g: Group) => d.group === g.name && (d.site ?? '') === g.site
export const groupText = (g: Group) => (g.site ? `${g.site} / ${g.name}` : g.name)

export function groupsOf(devices: Device[]): Group[] {
  const all = new Map<string, Group>()
  for (const d of devices) if (d.group) all.set(JSON.stringify([d.site ?? '', d.group]), { site: d.site ?? '', name: d.group })
  return [...all.values()].sort((a, b) => +!a.site - +!b.site || compare(a.site, b.site) || compare(a.name, b.name))
}

// "Core" and "core" are one tag; the spelling met first is shown.
export function tagsOf(devices: Device[]): string[] {
  const seen = new Map<string, string>()
  for (const d of devices) for (const t of d.tags ?? []) if (!seen.has(t.toLowerCase())) seen.set(t.toLowerCase(), t)
  return [...seen.values()].sort(compare)
}

export const hasTag = (d: Device, tag: string) => !!d.tags?.some((t) => t.toLowerCase() === tag.toLowerCase())
