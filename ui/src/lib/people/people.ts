import type { Role, User } from '../api'

export const roles: { key: Role; name: string; help: string }[] = [
  { key: 'viewer', name: 'Viewer', help: 'Sees the state of devices, traffic, clients, the log and alerts. Changes nothing.' },
  {
    key: 'operator',
    name: 'Operator',
    help: 'Works on devices: settings, terminal, backups, firmware, jobs. Can see passwords that are kept in configurations.',
  },
  { key: 'admin', name: 'Administrator', help: 'Everything, and decides which devices are watched, by which rules, and who may sign in.' },
]
export const roleName = (r: Role) => roles.find((x) => x.key === r)?.name ?? r

export const sitesText = (u: User) => (u.limited ? (u.sites ?? []).join(', ') : 'All')

// A password to hand over: letters and digits nobody mixes up, in groups that are easy to read out.
export function makePassword(): string {
  const abc = 'abcdefghjkmnpqrstuvwxyz23456789' // 31 characters: 16 of them make some 79 bits
  const out: string[] = []
  while (out.length < 16) {
    for (const b of crypto.getRandomValues(new Uint8Array(32))) if (b < 248 && out.length < 16) out.push(abc[b % 31])
  }
  return out.join('').replace(/(.{4})(?=.)/g, '$1-')
}

const first = (agent: string, names: [RegExp, string][]) => names.find(([re]) => re.test(agent))?.[1] ?? ''

// "Firefox on Windows" out of what a browser says of itself.
export function browserName(agent: string): string {
  const browser = first(agent, [
    [/Edg\//, 'Edge'],
    [/OPR\//, 'Opera'],
    [/Firefox\//, 'Firefox'],
    [/Chrome\//, 'Chrome'],
    [/Safari\//, 'Safari'],
  ])
  const os = first(agent, [
    [/Android/, 'Android'],
    [/iPhone|iPad/, 'iOS'],
    [/Windows/, 'Windows'],
    [/Mac OS/, 'macOS'],
    [/Linux/, 'Linux'],
  ])
  return browser ? browser + (os ? ` on ${os}` : '') : agent || 'Unknown'
}
