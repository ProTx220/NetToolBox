import type { Device, Exposure, ExposureRow, OpenService } from '../api'
import { compare } from '../fleet/fleet.svelte'

export interface ServiceStand {
  d: Device
  row: ExposureRow
  danger: OpenService[]
  warning: OpenService[]
  aside: OpenService[]
}

// How every device stands, those in the worst state first.
export function stands(o: Exposure, devices: Device[]): ServiceStand[] {
  return o.devices
    .flatMap((row): ServiceStand[] => {
      const d = devices.find((x) => x.id === row.id)
      const of = (level: string) => row.services.filter((s) => s.level === level && !s.aside)
      return d ? [{ d, row, danger: of('danger'), warning: of('warning'), aside: row.services.filter((s) => s.aside) }] : []
    })
    .sort(
      (a, b) =>
        b.danger.length - a.danger.length ||
        b.warning.length - a.warning.length ||
        Number(!!b.row.at) - Number(!!a.row.at) ||
        compare(a.d.name, b.d.name),
    )
}

export const names = (l: OpenService[]) => l.map((s) => s.name).join(', ')

export const reach: Record<OpenService['reach'], string> = {
  inside: 'Own networks',
  outside: 'Provider’s network',
  some: 'Some internet addresses',
  internet: 'The whole internet',
}

export const led = (s: ServiceStand) => (!s.row.at ? 'off' : s.danger.length ? 'fault' : s.warning.length ? 'warn' : 'on')

export const summary = (s: ServiceStand) =>
  s.danger.length ? `${s.danger.length} dangerous, open to the internet` : s.warning.length ? `${s.warning.length} to look at` : 'Nothing to look at'
