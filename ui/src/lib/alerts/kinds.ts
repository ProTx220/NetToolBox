// Events are over as they happen: they have no length.
export const isEvent = (kind: string) => kind === 'restart' || kind === 'change' || kind === 'job' || kind === 'log' || kind === 'found'

// Where more is said about it than on the page of the device.
const PAGE: Record<string, string> = { vulnerable: '/updates/vulnerabilities/', exposed: '/updates/services/', log: '/logs/messages/' }
export const pageOf = (a: { kind: string; deviceId: string }) => (a.kind === 'found' ? '/found' : (PAGE[a.kind] ?? '/devices/') + a.deviceId)

// What the kinds of trouble are called, and what their limits are measured in.
export const kinds: Record<string, { name: string; help?: string; limit?: { label: string; unit: string; step: number } }> = {
  offline: { name: 'Not answering' },
  login: { name: 'Login refused', help: 'The saved login does not work' },
  error: { name: 'Answers with an error' },
  restart: { name: 'Restarted', help: 'Not when it was restarted from here' },
  backup: { name: 'Backup missed', help: 'Since it was due by the schedule' },
  change: { name: 'Configuration changed', help: 'Seen when a scheduled backup is made' },
  drift: { name: 'Differs from its template', help: 'Seen when devices are compared with watched templates' },
  job: { name: 'Bulk job failed', help: 'On this device; the job says why' },
  log: { name: 'Text in a log', help: 'The texts are chosen under Logs' },
  found: { name: 'New device on the network', help: 'Not in the list yet; it has no site, so channels for some sites do not tell it' },
  port: { name: 'Port to another device down', help: 'As the device says in an SNMP trap; the map knows what is behind the port' },
  vulnerable: {
    name: 'Vulnerable firmware',
    help: 'Used in attacks, or rated from the limit on',
    limit: { label: 'score from', unit: 'of 10', step: 0.1 },
  },
  exposed: { name: 'Open to the internet', help: 'A service that is not safe there; which ones is under Updates' },
  signal: { name: 'Weak mobile signal', limit: { label: 'RSRP below', unit: 'dBm', step: 1 } },
  cpu: { name: 'CPU busy', limit: { label: 'above', unit: '%', step: 1 } },
  load: { name: 'High load', limit: { label: 'above', unit: 'per CPU core', step: 0.5 } },
  memory: { name: 'Memory nearly full', limit: { label: 'above', unit: '%', step: 1 } },
}
