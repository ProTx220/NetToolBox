import type { Device, KnownVuln, VulnHit, VulnRow, VulnSet, Vulns } from '../api'
import { compare } from '../fleet/fleet.svelte'

export const setAside = (o: Vulns, id: string, device: string) => o.accepted.find((a) => a.id === id && (!a.device || a.device === device))

export interface Stand {
  d: Device
  row: VulnRow
  set?: VulnSet
  found: VulnHit[] // the worst first, without those set aside
  aside: VulnHit[]
  attacked: number
  top: number // the highest score
  next?: { version: string; left: number } // the firmware its vendor offers, and what stays with it
}

// How every device stands, those in the worst state first.
export function standings(o: Vulns, devices: Device[]): Stand[] {
  const out = o.devices.flatMap((row): Stand[] => {
    const d = devices.find((x) => x.id === row.id)
    if (!d) return []
    const set = row.set ? o.sets[row.set] : undefined
    const counts = (h: VulnHit) => !setAside(o, h.id, d.id)
    const found = (set?.hits ?? []).filter(counts)
    const next = row.next ? o.sets[row.next] : undefined
    return [
      {
        d,
        row,
        set,
        found,
        aside: (set?.hits ?? []).filter((h) => !counts(h)),
        attacked: found.filter((h) => o.vulns[h.id].exploited).length,
        top: Math.max(0, ...found.map((h) => o.vulns[h.id].score ?? 0)),
        next: next && { version: next.version, left: next.hits.filter(counts).length },
      },
    ]
  })
  return out.sort(
    (a, b) =>
      Number(!!b.set) - Number(!!a.set) || b.attacked - a.attacked || b.top - a.top || b.found.length - a.found.length || compare(a.d.name, b.d.name),
  )
}

export const worse = (a: KnownVuln, b: KnownVuln) =>
  Number(!!b.exploited) - Number(!!a.exploited) || (b.score ?? 0) - (a.score ?? 0) || (b.published ?? '').localeCompare(a.published ?? '')

export const rating = (score?: number) => (!score ? 'not rated' : score >= 9 ? 'critical' : score >= 7 ? 'high' : score >= 4 ? 'medium' : 'low')

export const day = (iso: string) => new Date(iso + 'T12:00:00').toLocaleDateString('en-GB', { day: 'numeric', month: 'short', year: 'numeric' })

export const fixText = (h: VulnHit) => (h.fixed ? `Fixed in ${h.fixed}` : h.after ? `Fixed in a version after ${h.after}` : 'The record names no fixed version')

export const vulns = (n: number) => `${n} known ${n === 1 ? 'vulnerability' : 'vulnerabilities'}`
