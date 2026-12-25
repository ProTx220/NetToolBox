import type { Job, JobItem } from '../api'
import { dateTime } from '../format'

type Lit = { led: 'on' | 'warn' | 'fault' | 'off'; text: string }

export const kindText: Record<Job['kind'], string> = {
  command: 'Command',
  reboot: 'Reboot',
  firmware: 'Firmware update',
  template: 'Template',
}

export const plural = (n: number, one = 'device', many = one + 's') => `${n} ${n === 1 ? one : many}`

// How a job stands; counts come with the list, and from the devices when the job is open.
export function jobState(j: Job, failed: number): Lit {
  switch (j.state) {
    case 'scheduled':
      return { led: 'off', text: j.start ? `Begins ${dateTime(j.start)}` : 'Beginning' }
    case 'running':
      return j.next ? { led: 'off', text: `Waits for a maintenance window, ${dateTime(j.next)}` } : { led: 'on', text: 'Running' }
    case 'held':
      return { led: 'warn', text: j.reason === 'Paused' ? 'Paused' : `Paused: ${j.reason}` }
    case 'stopped':
      return { led: 'off', text: j.ended ? 'Stopped' : 'Stopping' }
  }
  return failed ? { led: 'fault', text: `Done, ${failed} failed` } : { led: 'on', text: 'Done' }
}

// all: the devices of the job, to tell for which of them this one waits.
export function itemState(i: JobItem, all: JobItem[] = []): Lit {
  switch (i.state) {
    case 'running':
      return { led: 'on', text: i.text || 'Beginning' }
    case 'done':
      return { led: 'on', text: i.text || 'Done' }
    case 'failed':
      return { led: 'fault', text: i.text || 'Failed' }
    case 'skipped':
      return { led: 'off', text: i.text ? `Skipped: ${i.text}` : 'Skipped' }
    case 'left':
      return { led: 'off', text: i.text || 'Not begun' }
  }
  if (i.text) return { led: 'off', text: i.text }
  const before = all.filter((x) => i.after?.includes(x.id) && (x.state === 'waiting' || x.state === 'running')).map((x) => x.name)
  if (!before.length) return { led: 'off', text: 'Waiting' }
  return { led: 'off', text: `After ${before.length > 3 ? `${before.slice(0, 2).join(', ')} and ${before.length - 2} more` : before.join(', ')}` }
}
