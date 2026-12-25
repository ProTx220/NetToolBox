// Values of generated forms: visibility rules ("depends"), change tracking and display.
import { api, type CfgField } from '../api'

export type Values = Record<string, unknown>

// A value as a list of strings, the way "depends" compares them.
export function asList(v: unknown): string[] {
  if (v === undefined || v === null || v === '') return []
  if (Array.isArray(v)) return v.map((x) => String(x))
  if (v === true) return ['1']
  if (v === false) return ['0']
  return [String(v)]
}

// A condition holds when every key matches: a value, a list of values, "!x" (not x), "" (empty).
// Keys that are not fields of this form are ignored, so nothing hides because of them.
export function conditionHolds(cond: Record<string, unknown>, values: Values, keys: Set<string>): boolean {
  for (const [key, want] of Object.entries(cond)) {
    if (!keys.has(key)) continue
    const current = asList(values[key])
    const wanted = Array.isArray(want) ? want.map(String) : [want === null || want === undefined ? '' : String(want)]
    const match = wanted.some((w) =>
      w.startsWith('!') ? !current.includes(w.slice(1)) : current.includes(w) || (w === '' && current.length === 0),
    )
    if (!match) return false
  }
  return true
}

export function visible(f: CfgField, values: Values, keys: Set<string>): boolean {
  if (!f.depends?.length) return true
  return f.depends.some((c) => conditionHolds(c, values, keys))
}

export function isOn(v: unknown): boolean {
  return v === true || v === 1 || v === '1' || v === 'true' || v === 'yes' || v === 'on'
}

export function switchValue(f: CfgField, on: boolean): unknown {
  return f.boolAsString || f.type !== 'boolean' ? (on ? '1' : '0') : on
}

// What the form starts with: the device's values, else the field defaults.
export function initial(fields: CfgField[], data: Values | null): Values {
  const v: Values = {}
  for (const f of fields) {
    if (data && f.key in data) v[f.key] = data[f.key]
    else if (!data && f.default !== undefined) v[f.key] = f.default
  }
  return v
}

const same = (a: unknown, b: unknown) => JSON.stringify(norm(a)) === JSON.stringify(norm(b))
const norm = (v: unknown) => (v === undefined || v === null ? '' : Array.isArray(v) ? v.map(String) : typeof v === 'number' ? String(v) : v)

// Only what the user changed is sent, like the router's own WebUI.
export function changes(fields: CfgField[], base: Values, now: Values): Values {
  const out: Values = {}
  for (const f of fields) {
    if (f.readOnly || f.input === 'file') continue
    if (!same(base[f.key], now[f.key])) out[f.key] = now[f.key]
  }
  return out
}

// A new entry: everything that has a value.
export function filled(fields: CfgField[], now: Values): Values {
  const out: Values = {}
  for (const f of fields) {
    if (f.readOnly || f.input === 'file') continue
    const v = now[f.key]
    if (v === undefined || v === null || v === '' || (Array.isArray(v) && v.length === 0)) continue
    out[f.key] = v
  }
  return out
}

export type Files = Record<string, File | null>

export function chosen(files: Files): Record<string, File> {
  return Object.fromEntries(Object.entries(files).filter((e): e is [string, File] => !!e[1]))
}

// Form values as the plain fields of a multipart request.
export function asFormFields(v: Values): Record<string, string> {
  return Object.fromEntries(
    Object.entries(v).map(([k, x]) => [k, Array.isArray(x) ? x.join(',') : typeof x === 'object' ? JSON.stringify(x) : String(x)]),
  )
}

// Files of an entry (certificates, keys) are sent one by one: option = the field, file = the file.
export async function sendFiles(deviceId: string, path: string, files: Files) {
  for (const [option, file] of Object.entries(chosen(files))) {
    await api.settingsUpload(deviceId, path, { option }, { file })
    files[option] = null // a later error must not send it twice
  }
}

// One value as table text.
export function cell(f: CfgField | undefined, v: unknown): string {
  if (v === undefined || v === null || v === '') return '—'
  if (f?.secret) return '••••••'
  if (f?.input === 'switch') return isOn(v) ? 'On' : 'Off'
  const label = (x: unknown) => f?.options?.find((o) => o.value === String(x))?.label ?? String(x)
  if (Array.isArray(v)) return v.length ? v.map(label).join(', ') : '—'
  if (typeof v === 'object') return JSON.stringify(v)
  return label(v)
}

export function entryId(e: Values): string {
  return String(e.id ?? e['.name'] ?? e.section ?? e.name ?? '')
}

export function fillParams(path: string, values: Record<string, string>): string {
  return path.replace(/\{([^}]+)\}/g, (_, k: string) => encodeURIComponent(values[k] ?? `{${k}}`))
}

// Required fields that are shown and still empty: checked before sending a new entry or an action.
export function missingRequired(fields: CfgField[], now: Values, files: Files = {}): Record<string, string> {
  const keys = new Set(fields.map((f) => f.key))
  const out: Record<string, string> = {}
  for (const f of fields) {
    if (!f.required || f.readOnly || f.input === 'switch' || !visible(f, now, keys)) continue
    if (f.input === 'file' && (!f.upload || files[f.key])) continue
    const v = now[f.key]
    if (v === undefined || v === null || v === '' || (Array.isArray(v) && v.length === 0)) out[f.key] = 'Required'
  }
  return out
}
