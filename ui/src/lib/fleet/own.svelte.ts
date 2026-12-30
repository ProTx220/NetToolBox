// The fields of the administrator: what people want to know about every device and no device tells.

import { api, type Device, type DeviceField } from '../api'
import { date } from '../format'
import { compare } from './fleet.svelte'

class Own {
  list = $state<DeviceField[]>([])

  async load() {
    this.list = await api.fields()
  }
}

export const own = new Own()

export const KIND: Record<DeviceField['type'], string> = {
  text: 'Text',
  number: 'Number',
  date: 'Date',
  choice: 'Choice',
  yes: 'Yes or no',
  link: 'Link',
}

export function show(f: DeviceField, v: string | undefined): string {
  if (!v) return ''
  if (f.type === 'yes') return v === 'yes' ? 'Yes' : 'No'
  if (f.type === 'date') return date(`${v}T12:00:00`) // noon: the same day in every time zone
  if (f.type === 'link') return v.replace(/^https?:\/\//, '').replace(/\/$/, '')
  return v
}

export function compareValues(f: DeviceField, a: string, b: string): number {
  if (f.type === 'number') return Number(a) - Number(b)
  if (f.type === 'choice') return (f.options ?? []).indexOf(a) - (f.options ?? []).indexOf(b)
  return f.type === 'date' ? (a < b ? -1 : +(a > b)) : compare(a, b)
}

// The value all of these devices have; undefined when they differ.
export function common(devices: Device[], of: (d: Device) => string | undefined): string | undefined {
  const first = of(devices[0]) ?? ''
  return devices.every((d) => (of(d) ?? '') === first) ? first : undefined
}
