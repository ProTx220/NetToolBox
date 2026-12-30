// How a link of the network is doing, told by the devices at its ends.
import type { MapLink } from '../api'
import { live } from '../live.svelte'

export type Mood = 'ok' | 'busy' | 'old' | 'down'

const away = (id: string) => live.snapshots[id]?.state === 'offline' // only devices have a snapshot

export function moodOf(l: MapLink): Mood {
  if (away(l.a) || away(l.b)) return 'down'
  if (l.old) return 'old'
  for (const [id, p] of [
    [l.a, l.portA],
    [l.b, l.portB],
  ]) {
    const i = p && live.snapshots[id!]?.interfaces?.find((x) => x.id === p || x.name === p)
    if (i && i.speedMbps && Math.max(i.rxBps ?? 0, i.txBps ?? 0) > i.speedMbps * 0.8e6) return 'busy'
  }
  return 'ok'
}

export const moodRank: Record<Mood, number> = { ok: 0, old: 1, busy: 2, down: 3 }
export const kindText = { wire: 'Cable', wireless: 'Radio', tunnel: 'Tunnel' }
