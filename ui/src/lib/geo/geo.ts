// The land as a square: x and y from 0 to 1, as the maps of the web cut it (Web Mercator).

import type { Device, Place } from '../api'

export interface Spot {
  x: number
  y: number
}

const MAX_LAT = 85.0511
export const TILE = 256

export function project(p: Place): Spot {
  const s = Math.sin((Math.max(-MAX_LAT, Math.min(MAX_LAT, p.lat)) * Math.PI) / 180)
  return { x: p.lon / 360 + 0.5, y: 0.5 - Math.log((1 + s) / (1 - s)) / (4 * Math.PI) }
}

export function unproject(s: Spot): Place {
  const round = (v: number) => Math.round(v * 1e6) / 1e6
  const x = s.x - Math.floor(s.x) // once around the world is the same place
  return { lat: round((Math.atan(Math.sinh(Math.PI * (1 - 2 * s.y))) * 180) / Math.PI), lon: round(x * 360 - 180) }
}

export const placeText = (p: Place) => `${p.lat}, ${p.lon}`

// Reads "50.45, 30.52" and "50,45; 30,52" to show the place at once; the server has the last word.
export function readPlace(text: string): Place | null {
  const t = text.replaceAll('°', '').trim()
  let parts = t.split(';')
  if (parts.length === 1) parts = t.split(/\s+/)
  if (parts.length === 1) parts = t.split(',')
  if (parts.length !== 2) return null
  const [lat, lon] = parts.map((p, i) => {
    const s = (i ? p : p.trim().replace(/,$/, '')).trim()
    return /^[+-]?\d+([.,]\d+)?$/.test(s) ? Number(s.replace(',', '.')) : NaN
  })
  return Math.abs(lat) <= 90 && Math.abs(lon) <= 180 ? { lat, lon } : null
}

export function metres(a: Place, b: Place): number {
  const r = Math.PI / 180
  const h = Math.sin(((b.lat - a.lat) * r) / 2) ** 2 + Math.cos(a.lat * r) * Math.cos(b.lat * r) * Math.sin(((b.lon - a.lon) * r) / 2) ** 2
  return 2 * 6371008.8 * Math.asin(Math.min(1, Math.sqrt(h)))
}

export const lengthText = (m: number) => (m < 1000 ? `${Math.round(m)} m` : `${(m / 1000).toFixed(m < 100_000 ? 1 : 0)} km`)

// What stands at one point: the devices of a site, or one that stands apart from its site.
export interface Stand {
  key: string
  site?: string
  device?: Device
  name: string
  place: Place
  at: Spot
  devices: Device[]
}

export function stands(devices: Device[], sites: Record<string, Place>): Stand[] {
  const out = new Map<string, Stand>()
  for (const [site, place] of Object.entries(sites)) {
    out.set(site, { key: `s:${site}`, site, name: site, place, at: project(place), devices: [] })
  }
  const own: Stand[] = []
  for (const d of devices) {
    if (d.place) own.push({ key: `d:${d.id}`, device: d, name: d.name, place: d.place, at: project(d.place), devices: [d] })
    else out.get(d.site ?? '')?.devices.push(d)
  }
  return [...out.values(), ...own]
}

export interface Cluster {
  key: string
  stands: Stand[]
  devices: Device[]
  at: Spot
}

const NEAR = 40 // points closer than this on the screen are one

// Depends on the zoom and not on what is in sight, so nothing jumps while the map is moved.
export function clusters(list: Stand[], zoom: number): Cluster[] {
  const near = NEAR / (TILE * 2 ** zoom)
  const out: Cluster[] = []
  const cells = new Map<string, Cluster[]>()
  const cell = (s: Spot) => [Math.floor(s.x / near), Math.floor(s.y / near)]
  for (const s of list.toSorted((a, b) => b.devices.length - a.devices.length || (a.key < b.key ? -1 : 1))) {
    const [cx, cy] = cell(s.at)
    let best: Cluster | undefined
    let least = near
    for (let i = cx - 1; i <= cx + 1; i++)
      for (let j = cy - 1; j <= cy + 1; j++)
        for (const c of cells.get(`${i}/${j}`) ?? []) {
          const d = Math.hypot(c.at.x - s.at.x, c.at.y - s.at.y)
          if (d < least || (d === least && !best)) [best, least] = [c, d]
        }
    if (best) {
      best.stands.push(s)
      best.devices.push(...s.devices)
      continue
    }
    const c = { key: s.key, stands: [s], devices: [...s.devices], at: s.at }
    out.push(c)
    const k = `${cx}/${cy}`
    cells.get(k)?.push(c) ?? cells.set(k, [c])
  }
  return out
}

// A round length near what is wanted: 1, 2 or 5 and noughts.
export function round125(v: number): number {
  const p = 10 ** Math.floor(Math.log10(v))
  return [5, 2, 1].map((n) => n * p).find((n) => n <= v) ?? p
}
