import type { CfgField, CfgSection, Device, DriverInfo, Template, TemplateRow, TemplateScope, TemplateSection } from '../api'
import { groupText, hasTag, inGroup } from '../fleet/fleet.svelte'
import { cell, type Values } from '../settings/values'

export const covers = (t: TemplateScope & { driver: string }, d: Device) =>
  d.driver === t.driver &&
  (!!t.all || (!!d.site && !!t.sites?.includes(d.site)) || !!t.groups?.some((g) => inGroup(d, g)) || !!t.devices?.includes(d.id) || !!t.tags?.some((x) => hasTag(d, x)))

// "All MikroTik devices", "MikroTik: Lviv, Office, tag core, 2 devices"
type Where = Omit<TemplateScope, 'devices'> & { driver: string }
export function scopeText(t: Where, picked: number, drivers: DriverInfo[]): string {
  const name = drivers.find((d) => d.id === t.driver)?.name ?? t.driver
  if (t.all) return `All ${name} devices`
  const parts = [...(t.sites ?? []), ...(t.groups ?? []).map(groupText), ...(t.tags ?? []).map((x) => `tag ${x}`), picked ? `${picked} ${picked === 1 ? 'device' : 'devices'}` : '']
  return `${name}: ${parts.filter(Boolean).join(', ')}`
}

type Lit = { led: 'on' | 'warn' | 'fault' | 'off'; text: string }

export function rowState(r: TemplateRow): Lit {
  switch (r.state) {
    case 'checking':
      return { led: 'off', text: 'Comparing' }
    case 'match':
      return { led: 'on', text: r.skipped ? 'Matches, as far as it can be compared' : 'Matches' }
    case 'drift':
      return { led: 'warn', text: `Differs in ${r.count} ${r.count === 1 ? 'place' : 'places'}` }
    case 'failed':
      return { led: 'fault', text: r.error ?? 'Could not be compared' }
  }
  return { led: 'off', text: 'Not compared yet' }
}

export function sumState(rows: TemplateRow[]): Lit {
  const n = (s: TemplateRow['state']) => rows.filter((r) => r.state === s).length
  if (!rows.length) return { led: 'off', text: 'For no device yet' }
  if (n('drift')) return { led: 'warn', text: `${n('drift')} of ${rows.length} differ` }
  if (n('failed')) return { led: 'fault', text: `${n('failed')} could not be compared` }
  if (n('checking')) return { led: 'off', text: 'Comparing' }
  if (n('match') === rows.length) return { led: 'on', text: rows.length === 1 ? 'Matches' : 'All match' }
  return { led: 'off', text: `${n('unchecked')} not compared yet` }
}

export const blank = (driver: string): Template => ({
  id: '', name: '', driver, all: true, watch: true, sections: [], rev: 0,
})

// --- making a section from what a device has ---

const masked = (v: unknown) => typeof v === 'string' && /^[*•●]+$/.test(v)
const empty = (v: unknown) => v === undefined || v === null || v === '' || (Array.isArray(v) && !v.length)

// What a template can say something about: settings that are changed from here.
export const usable = (s: CfgSection) =>
  !s.params?.length &&
  (s.kind === 'single' ? s.methods.includes('PUT') : s.kind === 'collection' && (s.methods.includes('POST') || !!s.itemMethods?.includes('PUT')))
export const writable = (s: { fields: CfgField[] }) => s.fields.filter((f) => !f.readOnly && f.input !== 'file' && f.key !== 'id')

// The values worth taking: those that are set, and passwords only when the device tells them.
export function taken(fields: CfgField[], data: Values): Values {
  const out: Values = {}
  for (const f of fields) if (!empty(data[f.key]) && !masked(data[f.key])) out[f.key] = data[f.key]
  return out
}

export function begin(s: CfgSection, menu: string[]): TemplateSection {
  const common = { path: s.path, menu, title: s.title, fields: writable(s) }
  return s.kind === 'single'
    ? { ...common, kind: 'single', values: {} }
    : { ...common, kind: 'collection', entries: [], key: [], only: false, ordered: !!s.itemMethods?.includes('MOVE') }
}

// By which field entries can be told apart: one that all have and no two share.
export function guessKey(entries: Values[]): string[] {
  for (const k of ['name', 'comment', 'address', 'ssid']) {
    const all = entries.map((e) => e[k])
    if (entries.length && all.every((v) => !empty(v)) && new Set(all.map(String)).size === all.length) return [k]
  }
  return []
}

// The fields every entry has: it can be known by them.
export const shared = (s: TemplateSection) =>
  s.fields.filter((f) => !f.secret && f.input !== 'switch' && !!s.entries?.length && s.entries.every((e) => !empty(e[f.key])))

const titleKey = (e: Values) => ['name', 'comment', 'address', 'ssid'].find((k) => !empty(e[k]))

export function entryTitle(s: TemplateSection, e: Values, n: number): string {
  const k = titleKey(e)
  return k ? String(e[k]) : `Entry ${n + 1}`
}

// The other values in one line. A switch that is off says little, except when the whole entry is.
export const entrySummary = (fields: CfgField[], e: Values) =>
  fields
    .filter((f) => !empty(e[f.key]) && f.key !== titleKey(e) && !(f.input === 'switch' && (cell(f, e[f.key]) === 'On') === (f.key === 'enabled')))
    .map((f) => `${f.label}: ${cell(f, e[f.key])}`)
    .join(', ')
