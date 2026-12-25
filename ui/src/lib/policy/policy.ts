import type { PolicyKind, PolicyResult, PolicyRule, PolicyState } from '../api'

export const KINDS: Record<PolicyKind, string> = {
  service: 'Services that are not open',
  backup: 'A recent backup',
  update: 'New firmware installed in time',
  version: 'At least this firmware',
  weakness: 'No serious vulnerabilities',
  template: 'Settings as in the templates',
}

export const SERVICES: [string, string][] = [
  ['telnet', 'Telnet'],
  ['ftp', 'FTP'],
  ['http', 'Web, not encrypted'],
  ['https', 'Web over HTTPS'],
  ['ssh', 'SSH'],
  ['winbox', 'WinBox'],
  ['api', 'API, not encrypted'],
  ['api-tls', 'API over TLS'],
  ['cli', 'CLI in the browser'],
  ['snmp', 'SNMP'],
  ['dns', 'DNS server'],
  ['proxy', 'Web proxy'],
  ['socks', 'SOCKS proxy'],
  ['btest', 'Bandwidth test'],
  ['smb', 'SMB file sharing'],
]

export const REACH: Record<NonNullable<PolicyRule['reach']>, string> = {
  off: 'Switched off',
  inside: 'Open only inside the network',
  some: 'Not open to the whole internet',
}

// What most networks want, for a start.
export const COMMON: { text: string; rule: PolicyRule }[] = [
  { text: 'Telnet and FTP are switched off', rule: { id: '', kind: 'service', services: ['telnet', 'ftp'], reach: 'off' } },
  {
    text: 'Web pages, SSH, SNMP and the DNS server are not open to the whole internet',
    rule: { id: '', kind: 'service', services: ['http', 'https', 'ssh', 'snmp', 'dns'], reach: 'some' },
  },
  { text: 'There is a backup not older than 7 days', rule: { id: '', kind: 'backup', days: 7 } },
  { text: 'New firmware is installed within 60 days', rule: { id: '', kind: 'update', days: 60 } },
  { text: 'No vulnerabilities used in attacks or rated 9 or higher', rule: { id: '', kind: 'weakness', score: 9 } },
]

export const LIGHT: Record<PolicyState, 'on' | 'warn' | 'fault' | 'off'> = { kept: 'on', broken: 'fault', unknown: 'warn', excepted: 'off', none: 'off' }

export const STATE: Record<PolicyState, string> = {
  kept: 'Keeps the policy',
  broken: 'Breaks the policy',
  unknown: 'Cannot tell',
  excepted: 'Exception',
  none: 'No rule',
}

// Where more is said about a result, or it can be put right.
export function place(kind: PolicyKind, device: string, r: PolicyResult): string {
  if (r.state === 'excepted') return ''
  switch (kind) {
    case 'service':
      return `/updates/services/${device}`
    case 'backup':
      return '/backups'
    case 'weakness':
      return `/updates/vulnerabilities/${device}`
    case 'template':
      return '/templates'
    default:
      return '/updates'
  }
}
