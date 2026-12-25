import type { BackupPlan, Device } from '../api'

export const DAYS = ['Sunday', 'Monday', 'Tuesday', 'Wednesday', 'Thursday', 'Friday', 'Saturday']

export const works = (p: BackupPlan) => p.on && (p.files || p.versions)

export const when = (p: BackupPlan) => (p.weekly ? `${DAYS[p.weekday]}s at ${p.at}` : `Every day at ${p.at}`)

export function who(p: BackupPlan, devices: Device[]): string {
  if (p.scope === 'all') return 'All devices'
  if (p.scope === 'site') return p.site ?? ''
  return devices.find((d) => d.id === p.deviceId)?.name ?? 'Removed device'
}

export function keeps(p: BackupPlan): string {
  const parts = []
  if (p.files) parts.push(`${p.keepFiles} backup ${p.keepFiles === 1 ? 'file' : 'files'}`)
  if (p.versions) parts.push(`${p.keepVersions} ${p.keepVersions === 1 ? 'version' : 'versions'} of the configuration`)
  return parts.join(', ')
}
