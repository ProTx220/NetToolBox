// Talks to the backend. The same calls work in both modes: the desktop window and the browser
// both load the UI from the backend, so every request is same-origin with a session cookie.

export type Mode = 'desktop' | 'server'

export type Role = 'viewer' | 'operator' | 'admin'

export interface User {
  id: string
  name: string
  role: Role
  limited: boolean // only the devices of these sites
  sites?: string[]
  off: boolean
  renew: boolean // has to choose an own password
  totp: boolean
  created: string
  seen?: string
}

// Who is signed in; the desktop app has one local user and no accounts.
export interface Person extends User {
  local: boolean
}

export type UserInput = Pick<User, 'name' | 'role' | 'limited' | 'sites' | 'off'>

// An API key, for a program. 'metrics' reads the measured values and nothing else.
export type KeyRole = 'metrics' | 'viewer' | 'operator'

export interface ApiKey {
  id: string
  name: string
  start: string // its first characters
  role: KeyRole
  limited: boolean
  sites?: string[]
  by: string
  created: string
  expires?: string
  used?: string
  ip?: string
}

export type KeyInput = Pick<ApiKey, 'name' | 'role' | 'limited' | 'sites'> & { days: number } // 0: never expires

export interface SessionView {
  id: string
  created: string
  used: string
  ip: string
  agent: string
  this: boolean
}

export interface TotpStart {
  secret: string
  uri: string
  qr: string[] // rows of 0 and 1
}

export interface AuditEntry {
  time: string
  userId?: string
  user?: string
  ip?: string
  act: string
  detail?: string
  deviceId?: string
  device?: string
  failed?: boolean
}

export interface Info {
  user: Person
  name: string
  version: string
  mode: Mode
  os: string
  arch: string
  goVersion: string
  startedAt: string
  certificate?: Certificate // when the server speaks TLS itself
}

export interface Certificate {
  own: boolean // made by the server
  names: string[]
  until: string
  fingerprint: string // SHA-256
}

export interface Tick {
  type: 'tick'
  time: string
  uptimeSec: number
  goroutines: number
  heapMB: number
}

export interface Field {
  key: string
  label: string
  type: 'text' | 'password' | 'number' | 'bool' | 'select'
  default?: unknown
  required?: boolean
  secret?: boolean
  help?: string
  options?: string[]
  when?: Record<string, string[]> // there only while these other fields have one of the values
}

export interface DriverInfo {
  id: string
  vendor: string
  name: string
  port: number
  fields: Field[]
  restore?: string // how a backup is put back, when that cannot be done from here
  undo?: boolean // takes a change back by itself when it has cut the device off
  controller?: boolean // a device of this type knows others, which are added from its page
}

// A device seen on the network that is not in the list (package inbox on the backend).
export interface FoundDevice {
  id: string
  name?: string
  vendor?: string
  model?: string
  version?: string
  mac?: string
  address?: string
  port?: number // SNMP, when it is not the usual one
  ssid?: string
  family?: 'airos' | 'unifi' | 'console' | 'edge' // of Ubiquiti
  driver?: string // what to add it with; none: not by itself
  factory?: boolean // not set up yet
  uptime?: number
  first: string
  last: string
  heard?: { device: string; port?: string } // a neighbor of this device, not an answer to a search
  ignored?: boolean
  by?: string // who ignored it
}

export interface InboxSettings {
  every: number // hours between searches; 0: only when asked
  networks: string[]
  snmp: boolean
}

export interface Inbox extends InboxSettings {
  items: FoundDevice[]
  busy: boolean
  last?: string
  next?: string
  failed: string[]
  known: number // answered too, but are in the list
}

// Values the add form starts with.
// The network map
export interface MapNode {
  id: string // of the device; "n:..." of a neighbor that is not in the list; "s:..." of a shared network
  kind: 'device' | 'neighbor' | 'shared'
  name: string
  address?: string
  mac?: string
  platform?: string
  board?: string
  version?: string
  caps?: string
  seen?: string
}

export type LinkKind = 'wire' | 'wireless' | 'tunnel'

export interface MapLink {
  id: string
  a: string
  b: string
  portA?: string
  portB?: string
  kind: LinkKind
  sources?: string[] // over what it is known; missing: only drawn
  old?: boolean // nobody hears it now
  seen?: string // of an old one: when it was heard last
  guess?: boolean // b is somewhere behind a
  drawn?: string // id of the link somebody drew
  note?: string
}

export interface MapPoint {
  x: number
  y: number
}

export interface NetworkMap {
  nodes: MapNode[]
  links: MapLink[]
  failed: Record<string, string> // devices that did not tell their neighbors -> why
  hidden?: { key: string; name: string }[]
  layout: Record<string, MapPoint>
}

// A point on the Earth, in degrees.
export interface Place {
  lat: number
  lon: number
}

// Where the map under the sites comes from. For administrators.
export interface MapSettings {
  source: '' | 'osm' | 'own'
  url?: string
  by?: string
  maxZoom?: number
  contact?: string
}

export interface MapBase {
  source: '' | 'osm' | 'own' // '' without a map
  by?: string // its authors
  maxZoom?: number
  key?: string
  settings?: MapSettings
  trouble?: string // why the last request for it failed
}

export interface Places {
  sites: Record<string, Place>
  base: MapBase
}

export interface DevicePreset {
  driver: string
  host: string
  name?: string
}

export type DeviceState = 'unknown' | 'online' | 'offline' | 'auth_failed' | 'error' | 'no_controller'

export interface Facts {
  vendor: string
  model: string
  hostname?: string
  serial?: string
  mac?: string
  firmware?: string
  kernel?: string
  cpuCount?: number
  address?: string // where it is now, for a device behind a controller
  location?: string // what its GPS tells
  locating?: boolean // it blinks so that somebody finds it
  extra?: Record<string, string>
}

export interface Health {
  uptimeSec: number
  load1?: number
  load5?: number
  load15?: number
  cpuPct?: number
  memPct?: number
  memTotalMB?: number
  memUsedMB?: number
  tempC?: number
}

export interface Iface {
  id: string
  name: string
  type?: string
  proto?: string
  up: boolean
  addrs?: string[]
  rxBytes: number
  uncounted?: boolean // the device does not tell the bytes
  txBytes: number
  uptimeSec?: number
  speedMbps?: number
  poeWatts?: number // undefined: no PoE on this port
  poeMode?: string // auto, off ...: set when it can be changed from here
  uplink?: boolean
  rxBps?: number
  txBps?: number
}

// One radio of an access point.
export interface Radio {
  id: string
  band: string
  channel?: number
  widthMHz?: number
  txPowerDbm?: number
  clients: number
  busyPct?: number
  satisfaction?: number
  // Links over a distance
  frequencyMHz?: number
  signalDbm?: number
  downMbps?: number
  upMbps?: number
  distanceM?: number
  qualityPct?: number // CCQ
  rates?: boolean // downMbps and upMbps are the rates of the radio, of which less gets through
}

export interface Modem {
  id: string
  name?: string
  model?: string
  state?: string
  operator?: string
  network?: string
  band?: string
  cellId?: string
  sim?: number
  simState?: string
  imei?: string
  iccid?: string
  rsrp?: number
  rsrq?: number
  rssi?: number
  sinr?: number
  tempC?: number
}

// One thing that needs attention on a device.
export interface Issue {
  kind: string
  level: 'fault' | 'warn'
  text: string
  since: string
}

export interface Snapshot {
  deviceId: string
  state: DeviceState
  error?: string
  checkedAt: string
  since?: string // in this state since
  misses?: number // polls in a row that failed while the device still counts as online
  issues?: Issue[]
  latencyMs?: number
  caps?: string[]
  facts?: Facts
  health?: Health
  interfaces?: Iface[]
  modems?: Modem[]
  radios?: Radio[]
  clients?: number
  unread?: number
}

// A device a controller manages.
export interface Managed {
  ref: string
  name: string
  site?: string // as the controller calls it
  kind: string
  model: string
  mac?: string
  address?: string
  firmware?: string
  state: DeviceState
  customer?: string // whose place it is at, in a provider's network
  note?: string
  known?: string // id of the device in the list
}

export interface Device {
  id: string
  name: string
  driver: string
  host: string
  site?: string
  group?: string // within the site
  tags?: string[]
  note?: string
  fields?: Record<string, string> // the administrator's, by id
  place?: Place // only when it does not stand where its site does
  config?: Record<string, unknown>
  secretsSet: string[]
  parent?: string // the controller it is reached through
  createdAt: string
  updatedAt: string
  snapshot: Snapshot
}

export interface Group {
  site: string // '' for devices without one
  name: string
}

// Something people want to know about every device.
export interface DeviceField {
  id: string
  name: string
  type: 'text' | 'number' | 'date' | 'choice' | 'yes' | 'link'
  options?: string[]
  column?: boolean // shown in the list of devices
  used: number // devices with a value
}

export interface DeviceInput {
  name: string
  driver: string
  host: string
  site?: string
  group?: string
  tags?: string[]
  note?: string
  fields?: Record<string, string> // absent: stays; '' clears
  place?: string // '50.4501, 30.5234', the same way
  config: Record<string, unknown>
  secrets: Record<string, string>
}

// What a line of an imported table does.
export interface ImportRow {
  line: number
  name?: string
  host?: string
  driver?: string
  site?: string
  action: 'add' | 'update' | 'skip' | 'error'
  error?: string
  id?: string
}

export interface ImportResult {
  rows: ImportRow[]
  ignored: string[]
}

export interface Labels {
  ids: string[]
  site?: string // absent: leave as it is; '' clears it
  group?: string
  fields?: Record<string, string>
  addTags?: string[]
  removeTags?: string[]
}

export interface TestResult {
  ok: boolean
  state: DeviceState
  message: string
  hint?: string
  facts?: Facts
}

// --- Alerts ---

// Bulk jobs (package bulk on the backend).
export interface JobSpec {
  kind: 'command' | 'reboot' | 'firmware' | 'template'
  title: string
  devices?: string[]
  command?: string
  timeout?: number
  keepSettings?: boolean
  backupFirst?: boolean
  template?: string // its id
  undo?: boolean // of a command or template: devices that cannot be reached after it take it back
  careful: boolean
  ask: boolean
  atOnce: number
  allowed: number
  start?: string
  until?: string
  windowed?: boolean // each device only while a maintenance window of its site is open
}

export interface JobItem {
  id: string
  name: string
  site?: string
  state: 'waiting' | 'running' | 'done' | 'skipped' | 'failed' | 'left'
  text?: string
  output?: boolean
  began?: string
  ended?: string
  after?: string[] // devices of the job that go down with this one, and so go first
}

export interface Job extends JobSpec {
  id: string
  by?: string // who made it
  driver?: string
  created: string
  began?: string
  ended?: string
  state: 'scheduled' | 'running' | 'held' | 'stopped' | 'done'
  reason?: string
  wave: number
  waves: number[] // how many devices are through at the end of each
  next?: string // no window is open; the next one opens then
  items?: JobItem[]
}

export interface JobSummary extends Job {
  counts: Partial<Record<JobItem['state'], number>>
}

export interface SavedCommand {
  id: string
  name: string
  driver: string
  text: string
}

export interface UpdateRow {
  id: string
  state: 'unchecked' | 'checking' | 'current' | 'available' | 'failed' | 'elsewhere'
  installed?: string
  latest?: string
  channel?: string
  note?: string
  error?: string
  checked?: string
  since?: string
}

export interface MaintenanceWindow {
  id: string
  name: string
  days: number[] // on which it begins; 0 is Sunday
  from: string // "01:00"
  to: string
  sites?: string[] // none: every site no other window names
  quiet?: boolean
  next?: string // when it opens, or opened
  open?: boolean
}

export interface Updates {
  every: number // hours between the checks; 0: only when asked
  devices: UpdateRow[]
  windows: MaintenanceWindow[]
  now: string // the clock the windows go by
}

// Vulnerabilities the world knows of, compared with what the devices run (package vulns on the backend).
export interface VulnHit {
  id: string
  fixed?: string // the first version without it
  after?: string // only known: fixed some time after this one
}

export interface VulnSet {
  software: string
  version: string
  hits: VulnHit[] // the worst first
  vague?: string[] // records that do not say which versions
}

export interface VulnRow {
  id: string
  set?: string
  next?: string // the set of the firmware its vendor offers
  reason?: string // why there is no set
}

export interface KnownVuln {
  id: string
  text: string
  published?: string
  score?: number
  exploited?: string // since when it is known to be used in attacks
  claimed?: boolean // the versions are not checked by NVD
  links?: string[]
}

export interface Vulns {
  on: boolean // the list is fetched every day
  busy?: boolean
  sources: { name: string; fetched?: string; error?: string; records: number }[]
  devices: VulnRow[]
  sets: Record<string, VulnSet>
  vulns: Record<string, KnownVuln>
  accepted: { id: string; device?: string; note?: string; by?: string; at: string }[]
}

// Services that are open on the devices (package exposure on the backend).
export interface OpenService {
  id: string
  name: string
  proto: string
  port: string
  reach: 'inside' | 'outside' | 'some' | 'internet'
  from?: string[] // the only addresses it answers
  page?: string[] // where the settings of the device have it
  level: 'danger' | 'warning' | 'fine'
  why: string
  fix?: string
  aside?: { device?: string; note?: string; by?: string; at: string }
}

export interface ExposureRow {
  id: string
  at?: string // when it told
  busy?: boolean
  error?: string // of the last time it was asked
  reason?: string // why there is nothing
  public?: string[]
  services: OpenService[] // the worst first
}

export interface Exposure {
  devices: ExposureRow[]
}

// What devices send by syslog (package syslog on the backend).
export interface LogLine {
  id: string
  time: string // when it arrived
  device: string
  level: 'info' | 'warning' | 'error'
  app?: string
  text: string
}

export interface LogState {
  on: boolean
  fault?: string
  heard: Record<string, { last: string; count: number; dropped?: number }> // since the start
}

export interface LogSettings {
  on: boolean
  port: number
  days: number
  mb: number
  traps: boolean // SNMP traps
  trapPort: number
}

export interface LogReceiver extends LogSettings {
  fault?: string
  trapFault?: string
  bytes: number
  oldest?: string
  lost?: number
  others: { address: string; host?: string; last: string; count: number; text: string; several?: boolean; why?: string }[]
  addresses: string[]
}

// A text that raises an alert.
export interface LogWatch {
  id: string
  name: string
  text?: string // one on each line: any of them
  except?: string // one on each line: none of them
  level?: '' | 'warning' | 'error'
  sites?: string[]
  groups?: Group[]
  tags?: string[]
  count?: number // only after so many messages,
  within?: number // in so many minutes
  quiet: number
  off?: boolean
}

// How the devices did over some days (package reports on the backend). Lengths are in seconds.
export interface ReportLine {
  id?: string
  name: string // of a device or a site, or a day like 2026-12-24
  site?: string
  devices?: number
  gone?: boolean
  availability?: number // %; absent: it was not watched
  up: number
  down: number
  planned?: number
  outages: number
  longest?: number
  restarts: number
  rx?: number
  tx?: number
}

export interface Report {
  from: string
  to: string
  made: string
  total: ReportLine
  watched: number // % of the time
  since?: string
  bySite: ReportLine[]
  devices: ReportLine[]
  days: ReportLine[]
  outages: { device: string; name: string; site?: string; start: string; end?: string; planned?: boolean }[]
  more?: number
  alerts: { kind: string; name: string; count: number; devices: number }[]
  alertsFrom?: string
  firmware: { device: string; name: string; site?: string; time: string; from: string; to: string }[]
  work: { id: string; name: string; site?: string; what: string[] }[]
  policy?: Policy // as of now; absent without rules
}

export interface ReportQuery {
  from: string
  to: string
  sites: string[] // none: all; '': devices without a site
}

export interface ReportPlan {
  id: string
  name: string
  every: 'day' | 'week' | 'month'
  hour: number
  sites?: string[]
  channel: string
  off?: boolean
  sent?: string
  error?: string
  next?: string
}

// The rules all devices have to keep, and which do (package policy on the backend).
export type PolicyKind = 'service' | 'backup' | 'update' | 'version' | 'weakness' | 'template'
export type PolicyState = 'kept' | 'broken' | 'unknown' | 'excepted' | 'none'

export interface PolicyRule {
  id: string
  kind: PolicyKind
  sites?: string[] // none: all
  drivers?: string[]
  services?: string[]
  reach?: 'off' | 'inside' | 'some'
  days?: number
  version?: string
  score?: number
}

export interface PolicyCount {
  kept: number
  broken: number
  unknown: number
  excepted: number
  none?: number
}

export interface PolicyResult {
  rule: string
  state: PolicyState
  text: string
  except?: { device: string; note: string; by?: string; at: string }
}

export interface PolicyDevice {
  id: string
  name: string
  site?: string
  state: PolicyState
  kept: number
  results: PolicyResult[] // the rules that are not just kept, the worst first
}

export interface Policy {
  made: string
  rules: (PolicyRule & { title: string; count: PolicyCount })[]
  count: PolicyCount // of devices
  devices: PolicyDevice[] // the worst first
}

// How the settings of devices have to be (package templates on the backend).
export interface TemplateSection {
  path: string
  menu: string[]
  title: string
  kind: 'single' | 'collection'
  values?: Record<string, unknown>
  entries?: Record<string, unknown>[]
  key?: string[] // fields an entry is known by; none: all its values
  only?: boolean // no other entries
  ordered?: boolean
  fields: CfgField[]
}

export interface TemplateScope {
  all?: boolean
  sites?: string[]
  groups?: Group[]
  tags?: string[]
  devices?: string[]
}

export interface Template extends TemplateScope {
  id: string
  name: string
  driver: string
  watch: boolean
  sections: TemplateSection[]
  rev: number
  by?: string
  changed?: string
}

export interface TemplateRow {
  id: string // of the device
  state: 'unchecked' | 'checking' | 'match' | 'drift' | 'failed'
  checked?: string
  since?: string
  count?: number
  fixable?: number
  skipped?: number
  error?: string
}

export interface TemplateSummary extends Omit<TemplateScope, 'devices'> {
  id: string
  picked?: number // devices named one by one
  name: string
  driver: string
  watch: boolean
  titles: string[]
  devices: TemplateRow[]
}

export interface TemplateFound {
  changes: Change[] // before: as it has to be; after: as it is
  skipped: { menu: string[]; section: string; reason: string }[]
  count: number
}

// Backups by a schedule (package backups on the backend).
export interface BackupPlan {
  id: string
  scope: 'all' | 'site' | 'device'
  site?: string
  deviceId?: string
  on: boolean
  files: boolean
  versions: boolean
  weekly: boolean
  weekday: number // 0 is Sunday
  at: string // "03:00" where NetToolBox runs
  keepFiles: number
  keepVersions: number
}

export interface BackupState {
  id: string
  plan: string
  next?: string
  lastOk?: string
  status: '' | 'queued' | 'running' | 'waiting' | 'failed'
  error?: string
  retry?: string
  changed?: string
  change?: string
  noFiles?: boolean
  files: number
  size: number
}

export interface BackupOverview {
  plans: BackupPlan[]
  settings: { folder: string; passwordSet: boolean }
  devices: BackupState[]
  now: string // with the offset the plans are in
}

export interface BackupFile {
  id: string
  taken: string
  name: string
  firmware?: string
  size: number
  sha256: string
  encrypted?: boolean
  copy?: string
}

// One trouble of one device, with a beginning and an end (package alerts on the backend).
export interface Alert {
  id: number
  kind: string
  level: 'fault' | 'warn'
  deviceId: string
  device: string
  host?: string
  site?: string
  text: string
  start: string
  end?: string
  told: boolean // false: muted, the channels were not told
}

export interface AlertRule {
  kind: string
  on: boolean
  after: number // minutes
  limit?: number
}

export interface Mute {
  id: string
  scope: 'all' | 'site' | 'device'
  site?: string
  deviceId?: string
  until: string
  note?: string
}

// What a log text would have done with the messages that are kept.
export interface LogTrial {
  days: number
  matches: number
  alerts: number
  entries: LogLine[] // the last ones
  since?: string // too much to look at: only from here on
}

export interface ChannelType {
  id: string
  name: string
  help?: string
  fields: Field[]
}

export interface ChannelInput {
  id?: string
  type: string
  name: string
  on: boolean
  recovery: boolean
  faults: boolean
  sites?: string[]
  groups?: Group[]
  tags?: string[]
  config: Record<string, string>
  secrets?: Record<string, string>
}

export interface Channel extends ChannelInput {
  id: string
  secretsSet: string[]
  health: { sentAt?: string; error?: string; errorAt?: string; waiting: number }
}

export class Unauthorized extends Error {}

export interface FieldError {
  field?: string
  message: string
}

// An error answer: the message, plus field errors and flags the backend sent.
export class ApiError extends Error {
  status: number
  fields: FieldError[]
  notInstalled: boolean
  undone: boolean // the change cut the device off, which takes it back by itself
  noUndo: boolean // nothing was changed: the device could not prepare the undo
  constructor(status: number, body: { error?: string; fields?: FieldError[]; notInstalled?: boolean; undone?: boolean; noUndo?: boolean }) {
    super(body.error ?? `HTTP ${status}`)
    this.status = status
    this.fields = body.fields ?? []
    this.notInstalled = !!body.notInstalled
    this.undone = !!body.undone
    this.noUndo = !!body.noUndo
  }
}

async function call<T>(method: string, path: string, body?: unknown, signal?: AbortSignal): Promise<T> {
  const res = await fetch(path, {
    method,
    signal,
    headers: body === undefined ? {} : { 'Content-Type': 'application/json' },
    body: body === undefined ? undefined : JSON.stringify(body),
    credentials: 'same-origin',
  })
  if (res.status === 401) throw new Unauthorized((await errorBody(res)).error ?? 'Sign in required')
  if (!res.ok) throw new ApiError(res.status, await errorBody(res))
  return res.status === 204 ? (undefined as T) : ((await res.json()) as T)
}

async function errorBody(res: Response): Promise<{ error?: string; fields?: FieldError[]; notInstalled?: boolean }> {
  try {
    return await res.json()
  } catch {
    return { error: `HTTP ${res.status}` }
  }
}

// --- Settings pages (package config on the backend) ---

export interface Option {
  value: string
  label: string
}

export interface CfgField {
  key: string
  label: string
  help?: string
  type: string
  input: 'input' | 'select' | 'multiselect' | 'switch' | 'file' | string
  format?: string
  options?: Option[]
  depends?: Record<string, unknown>[]
  requireDepends?: Record<string, unknown>[]
  group?: string
  default?: unknown
  array?: boolean
  readOnly?: boolean
  required?: boolean
  secret?: boolean
  boolAsString?: boolean
  upload?: boolean
}

export interface CfgParam {
  name: string
  label: string
  source: string
  field: string
}

export interface CfgSection {
  path: string
  title: string
  kind: 'collection' | 'single' | 'status' | 'action'
  methods: string[]
  itemPath?: string
  itemMethods?: string[]
  params?: CfgParam[]
  allOptions?: boolean
  bodyType?: string
  fileUpload?: 'item' | 'self'
  fields: CfgField[]
  download?: boolean
}

export interface CfgPage {
  path: string[]
  title: string
  sections: CfgSection[]
}

export interface CfgNode {
  title: string
  path: string[]
  children?: CfgNode[]
  page?: boolean
}

export interface CfgTree {
  source: string
  root: CfgNode
  search: { path: string[]; fields: string[] | null }[]
}

// --- Clients, log, SMS ---

export interface Client {
  name?: string
  ip?: string
  mac?: string
  vendor?: string
  interface?: string
  state: 'unknown' | 'online' | 'idle' | 'offline' | 'blocked'
  sources: string[]
  leaseSec?: number
  signal?: number // dBm, for Wi-Fi clients
}

export interface Neighbor {
  interface: string
  remotePort?: string
  address?: string
  address6?: string
  mac?: string
  identity?: string
  platform?: string
  board?: string
  version?: string
  uptimeSec?: number
  description?: string
  caps?: string
  protocols?: string[]
}

export interface LogEntry {
  id: string
  time: string
  group?: string
  sender?: string
  text: string
  level: 'info' | 'warning' | 'error'
}

export interface MessageRef {
  modem: string
  id: string
}

export interface Message extends MessageRef {
  time: string
  sender: string
  text: string
  unread: boolean
}

export interface Inbox {
  messages: Message[]
  storage: { modem: string; used: number; total: number }[]
}

// --- Configuration snapshots ---

export interface SnapMeta {
  id: string
  taken: string
  device?: string
  model?: string
  firmware?: string
  note?: string
  imported?: boolean
  sections: number
  unreadable?: number
  prev?: string
  changes?: number
}

// The last reading of the device, kept to compare with.
export interface SnapNow {
  id: string
  taken: string
}

export interface SnapJob {
  kind: 'take' | 'read' | 'restore'
  running: boolean
  phase: 'read' | 'write'
  done: number
  total: number
  error?: string
  saved?: string
  restored?: { done: number; failures: { title: string; error: string }[]; notDone?: number; undone?: string }
}

export interface Change {
  kind: 'added' | 'removed' | 'changed' | 'reordered'
  menu: string[]
  path: string
  section: string
  item?: string
  field?: string
  label?: string
  before: string
  after: string
  secret?: boolean
  blocked?: string
}

export interface SnapDiff {
  from: SnapMeta
  to: SnapMeta
  changes: Change[]
  skipped: { menu: string[]; section: string; reason: string }[]
}

export interface RestoreStep {
  title: string
  action: 'add' | 'change' | 'delete'
  note?: string
}

// --- Backup and firmware ---

export interface FirmwareInfo {
  installed: string
  channel?: string
  buildDate?: string
  kernel?: string
  latest?: string
  latestSize?: number
  stable?: string
  stableSize?: number
  updateAvailable: boolean
  serverError?: string
  oneStep?: boolean // nothing to download beforehand: the upgrade does it all
  note?: string // why there is nothing to do from here
}

export interface FirmwareProgress {
  state: 'idle' | 'running' | 'done' | 'failed'
  percent: number
  text?: string
}

export interface FirmwareImage {
  present: boolean
  valid: boolean
  forThisDevice: boolean
  signed: boolean
  newer: boolean
  keepSettings: boolean
  passwordWarning: boolean
  settingsKept?: boolean // an upgrade always keeps them: nothing to choose
  unchecked?: boolean // the device checks the image only while installing it
  version?: string
  size?: number
  message?: string
}

// --- Configuration versions (exports a device writes as text) ---

export interface ConfigMeta {
  id: string
  taken: string
  note?: string
  ext: string
  firmware?: string
  lines: number
  size: number
  hash: string
  added: number
  removed: number
  first?: boolean
}

export interface ConfigLine {
  op: ' ' | '+' | '-'
  text: string
  a?: number
  b?: number
}

export interface ConfigDiff {
  from: ConfigMeta
  to: ConfigMeta | null // null: the device now
  diff: { added: number; removed: number; hunks: { section?: string; lines: ConfigLine[] }[]; tooLarge?: boolean }
}

// --- Tests the device runs (ping, traceroute, DNS, speed test) ---

export interface PingResult {
  address?: string
  sent: number
  received: number
  replies: { ms: number | null }[]
  problem?: string
  output?: string
}

export interface Hop {
  n: number
  nodes: { address: string; name?: string }[]
  times: (number | null)[]
  note?: string
}

export interface TraceResult {
  address?: string
  hops: Hop[]
  reached: boolean
  problem?: string
  output?: string
}

export interface LookupResult {
  server?: string
  answers: { name: string; type: string; value: string }[]
  problem?: string
  output?: string
}

export interface SpeedServer {
  url: string
  name: string
  place?: string
  km?: number
  selected: boolean
}

export type SpeedPhase = 'idle' | 'connecting' | 'download' | 'upload' | 'done' | 'failed'

export interface SpeedStatus {
  phase: SpeedPhase
  text?: string
  downBps: number
  upBps: number
  downBytes: number
  upBytes: number
  wan?: string
  isp?: string
  externalIp?: string
}

export interface SpeedResult {
  time: string
  server: string
  downBps: number
  upBps: number
  downBytes: number
  upBytes: number
  wan?: string
  isp?: string
  externalIp?: string
}

export interface SpeedJob {
  running: boolean
  server: string
  started: string
  status: SpeedStatus
  samples: { time: string; down?: number; up?: number }[]
  error?: string
}

// --- Data usage ---

export type UsagePeriod = 'day' | 'week' | 'month' | 'total'

export interface UsageSource {
  id: string
  label: string
  of?: string
}

export interface UsagePoint {
  time: string
  rx: number
  tx: number
}

export interface UsageLimit {
  label: string
  enabled: boolean
  limit: number
  used: number
  warn?: number
  resetsAt?: string
}

// A message a person can read, without the field names the backend adds for forms.
export function errorText(e: unknown): string {
  if (e instanceof ApiError && e.fields.length) return e.fields.map((f) => f.message).join('; ')
  return (e as Error).message
}

// Runs a request that answers with a file and hands the file to the person. Returns its name.
async function download(path: string, body: unknown, method = 'POST'): Promise<string> {
  const res = await fetch(path, {
    method,
    headers: body === undefined ? {} : { 'Content-Type': 'application/json' },
    body: body === undefined ? undefined : JSON.stringify(body),
    credentials: 'same-origin',
  })
  if (!res.ok) throw new ApiError(res.status, await errorBody(res))
  const cd = res.headers.get('Content-Disposition') ?? ''
  const star = cd.match(/filename\*=utf-8''([^;]+)/i)
  const name = star ? decodeURIComponent(star[1]) : (cd.match(/filename="?([^";]+)"?/i)?.[1] ?? 'download.bin')
  saveBlob(name, await res.blob())
  return name
}

export function saveBlob(name: string, blob: Blob) {
  const url = URL.createObjectURL(blob)
  const a = document.createElement('a')
  a.href = url
  a.download = name
  document.body.append(a)
  a.click()
  a.remove()
  setTimeout(() => URL.revokeObjectURL(url), 60_000)
}

export type PackageState = 'available' | 'installed' | 'update' | 'installing' | 'updating' | 'removing' | 'failed' | 'disabled'
export type PackageAction = 'install' | 'update' | 'remove' | 'install-file' | 'discard' | 'enable' | 'disable' | 'cancel' | 'apply'

export interface Package {
  id: string
  name: string
  description?: string
  state: PackageState
  installed?: string
  version?: string
  size?: number
  installedSize?: number
  depends?: string[]
  license?: string
  reboot?: boolean
  networkRestart?: boolean
  message?: string
  required?: boolean // part of the system, cannot be removed
  pending?: PackageAction // a change waiting for 'apply' (RouterOS: a restart)
  staged?: boolean // changes wait for 'apply'; it can be disabled and enabled
}

export interface UploadedPackage {
  id: string
  name: string
  version?: string
  signed: boolean
  reboot?: boolean
  networkRestart?: boolean
  problem?: string
}

// Multipart upload. onProgress gets 0..1 while the file goes to the backend; the backend then sends it
// on to the device, which has no progress of its own.
function upload<T>(path: string, form: FormData, onProgress?: (share: number) => void): Promise<T> {
  return new Promise((resolve, reject) => {
    const x = new XMLHttpRequest()
    x.open('POST', path)
    x.upload.onprogress = (e) => e.lengthComputable && onProgress?.(e.loaded / e.total)
    x.onerror = () => reject(new Error('The backend did not answer'))
    x.onload = () => {
      let body: unknown = {}
      try {
        body = x.responseText ? JSON.parse(x.responseText) : {}
      } catch {
        // not JSON: the status says enough
      }
      if (x.status >= 200 && x.status < 300) resolve(body as T)
      else reject(new ApiError(x.status, body as { error?: string; fields?: FieldError[] }))
    }
    x.send(form)
  })
}

// The history of a device. Times are ms; step i begins at from + i * step, null is a step without a value.
export interface TrendSeries {
  avg: (number | null)[]
  peak: (number | null)[] // the highest, or the lowest where that is the bad one
}
export interface Trends {
  from: number
  step: number
  count: number
  since?: number // the history begins here
  series: Record<string, TrendSeries>
  ports: { id: string; rxAvg: number; txAvg: number; rxPeak: number; txPeak: number }[]
  port?: string // whose traffic is in series
  outages: { start: string; end?: string; planned?: boolean }[]
  changes: { time: string; from: string; to: string }[]
}

const dev = (id: string, rest: string) => `/api/v1/devices/${id}/${rest}`

const reportQuery = (q: ReportQuery) =>
  new URLSearchParams([['from', q.from], ['to', q.to], ...q.sites.map((s) => ['site', s])]).toString()

const sitesQuery = (sites: string[]) => (sites.length ? '?' + new URLSearchParams(sites.map((s) => ['site', s])) : '')

export const api = {
  usageSources: (id: string) => call<UsageSource[]>('GET', dev(id, 'usage/sources')),
  usage: (id: string, source: string, period: UsagePeriod) =>
    call<UsagePoint[]>('GET', dev(id, `usage?source=${encodeURIComponent(source)}&period=${period}`)),
  trends: (id: string, from: number, to: number, port = '') =>
    call<Trends>('GET', dev(id, `trends?${new URLSearchParams({ from: String(Math.round(from)), to: String(Math.round(to)), port })}`)),
  usageLimits: (id: string) => call<UsageLimit[]>('GET', dev(id, 'usage/limits')),
  ping: (id: string, host: string, ipv6: boolean, signal?: AbortSignal) =>
    call<PingResult>('POST', dev(id, 'tools/ping'), { host, ipv6 }, signal),
  traceroute: (id: string, host: string, ipv6: boolean, signal?: AbortSignal) =>
    call<TraceResult>('POST', dev(id, 'tools/traceroute'), { host, ipv6 }, signal),
  lookup: (id: string, host: string, signal?: AbortSignal) =>
    call<LookupResult>('POST', dev(id, 'tools/lookup'), { host }, signal),
  speed: (id: string) => call<{ job: SpeedJob | null; results: SpeedResult[] }>('GET', dev(id, 'speedtest')),
  speedServers: (id: string, search = '') =>
    call<SpeedServer[]>('GET', dev(id, `speedtest/servers${search ? `?search=${encodeURIComponent(search)}` : ''}`)),
  speedStart: (id: string, url: string, name: string) => call<object>('POST', dev(id, 'speedtest'), { url, name }),
  clients: (id: string) => call<Client[]>('GET', dev(id, 'clients')),
  neighbors: (id: string) => call<Neighbor[]>('GET', dev(id, 'neighbors')),
  scanStart: (id: string) => call<void>('POST', dev(id, 'clients/scan')),
  scanStatus: (id: string) => call<{ running: boolean; found: number }>('GET', dev(id, 'clients/scan')),
  clientControl: (id: string, what: 'block' | 'unblock' | 'reconnect', mac: string, name: string) =>
    call<void>('POST', dev(id, `clients/${what}`), { mac, name }),
  portPower: (id: string, what: 'on' | 'off' | 'cycle', port: string) => call<void>('POST', dev(id, `ports/${what}`), { port }),
  locate: (id: string, on: boolean) => call<void>('POST', dev(id, 'locate'), { on }),
  wake: (id: string, mac: string, name: string) => call<void>('POST', dev(id, 'clients/wake'), { mac, name }),
  log: (id: string, group: string, search: string, limit: number) =>
    call<{ groups: string[]; entries: LogEntry[] }>('GET', dev(id, `log?${new URLSearchParams({ group, search, limit: String(limit) })}`)),
  messages: (id: string) => call<Inbox>('GET', dev(id, 'messages')),
  messageRead: (id: string, m: MessageRef) => call<void>('POST', dev(id, 'messages/read'), { modem: m.modem, id: m.id }),
  messageSend: (id: string, modem: string, number: string, text: string) =>
    call<{ parts: number }>('POST', dev(id, 'messages/send'), { modem, number, text }),
  messagesDelete: (id: string, messages: MessageRef[]) =>
    call<void>('POST', dev(id, 'messages/delete'), { messages: messages.map((m) => ({ modem: m.modem, id: m.id })) }),
  snapshots: (id: string) => call<{ snapshots: SnapMeta[]; now?: SnapNow; job?: SnapJob }>('GET', dev(id, 'snapshots')),
  snapshotJob: (id: string) => call<{ now: SnapNow | null; job: SnapJob | null }>('GET', dev(id, 'snapshots/job')),
  snapshotTake: (id: string) => call<object>('POST', dev(id, 'snapshots'), { note: '' }),
  snapshotRead: (id: string) => call<object>('POST', dev(id, 'snapshots/read')),
  snapshotCancel: (id: string) => call<void>('POST', dev(id, 'snapshots/cancel')),
  snapshotDiff: (id: string, from: string, to: string) =>
    call<SnapDiff>('GET', dev(id, `snapshots/diff?${new URLSearchParams({ from, to })}`)),
  snapshotPlan: (id: string, from: string, now: string, changes: number[]) =>
    call<{ steps: RestoreStep[] }>('POST', dev(id, 'snapshots/restore/plan'), { from, now, changes }).then((r) => r.steps),
  snapshotRestore: (id: string, from: string, now: string, changes: number[], noUndo = false) =>
    call<object>('POST', dev(id, 'snapshots/restore'), { from, now, changes, ...(noUndo ? { noUndo } : {}) }),
  snapshotNote: (id: string, snap: string, note: string) => call<void>('PUT', dev(id, `snapshots/${snap}`), { note }),
  snapshotDelete: (id: string, snap: string) => call<void>('DELETE', dev(id, `snapshots/${snap}`)),
  snapshotExport: (id: string, snap: string) => download(dev(id, `snapshots/${snap}/file`), undefined, 'GET'),
  snapshotImport: (id: string, file: File) => {
    const f = new FormData()
    f.append('file', file)
    return upload<SnapMeta>(dev(id, 'snapshots/import'), f)
  },
  configs: (id: string) => call<{ versions: ConfigMeta[] }>('GET', dev(id, 'configs')).then((r) => r.versions),
  configSave: (id: string, note: string) =>
    call<{ version: ConfigMeta; unchanged: boolean }>('POST', dev(id, 'configs'), { note }),
  configDiff: (id: string, from: string, to: string) =>
    call<ConfigDiff>('GET', dev(id, `configs/diff?${new URLSearchParams({ from, to })}`)),
  configFile: (id: string, cid: string) => download(dev(id, `configs/${cid}/file`), undefined, 'GET'),
  configDelete: (id: string, cid: string) => call<void>('DELETE', dev(id, `configs/${cid}`)),
  backup: (id: string, password: string) => download(dev(id, 'backup'), { password }),
  restoreUpload: (id: string, file: File, password: string, onProgress?: (s: number) => void) => {
    const f = new FormData()
    f.append('password', password)
    f.append('file', file)
    return upload<{ sha256?: string }>(dev(id, 'restore/upload'), f, onProgress)
  },
  restoreApply: (id: string, password: string) => call<{ address?: string }>('POST', dev(id, 'restore/apply'), { password }),
  restoreCancel: (id: string) => call<void>('POST', dev(id, 'restore/cancel')),
  firmware: (id: string, check: boolean) => call<FirmwareInfo>('GET', dev(id, `firmware${check ? '?check=1' : ''}`)),
  firmwareProgress: (id: string) => call<FirmwareProgress>('GET', dev(id, 'firmware/progress')),
  firmwareAction: (id: string, action: 'fetch' | 'cancel' | 'discard') => call<void>('POST', dev(id, `firmware/${action}`)),
  firmwareVerify: (id: string) => call<FirmwareImage>('POST', dev(id, 'firmware/verify')),
  firmwareUpload: (id: string, file: File, onProgress?: (s: number) => void) => {
    const f = new FormData()
    f.append('file', file)
    return upload<FirmwareImage>(dev(id, 'firmware/upload'), f, onProgress)
  },
  packages: (id: string, refresh = false) => call<Package[]>('GET', dev(id, `packages${refresh ? '?refresh=1' : ''}`)),
  packageAction: (id: string, pkg: string, action: PackageAction) =>
    call<void>('POST', dev(id, 'packages/action'), { id: pkg, action }),
  packageUpload: (id: string, file: File, onProgress?: (s: number) => void) => {
    const f = new FormData()
    f.append('file', file)
    return upload<UploadedPackage[]>(dev(id, 'packages/upload'), f, onProgress)
  },
  terminalTarget: (id: string) =>
    call<{ host: string; port: number; user: string; hasPassword: boolean }>('GET', dev(id, 'terminal/target')),
  terminalForget: (id: string, port: number) => call<void>('POST', dev(id, 'terminal/forget'), { port }),
  firmwareUpgrade: (id: string, keepSettings: boolean) => call<void>('POST', dev(id, 'firmware/upgrade'), { keepSettings }),
  settingsDownload: (id: string, path: string, data?: unknown) => download(dev(id, 'settings/download'), { path, data }),
  settingsUpload: (id: string, path: string, fields: Record<string, string>, files: Record<string, File>) => {
    const f = new FormData()
    f.append('path', path)
    f.append('fields', JSON.stringify(fields))
    for (const [k, v] of Object.entries(files)) f.append(k, v)
    return upload<{ data: unknown }>(dev(id, 'settings/upload'), f).then((r) => r.data)
  },

  info: () => call<Info>('GET', '/api/v1/info'),
  authState: () => call<{ setup: boolean }>('GET', '/api/v1/auth'),
  setup: (token: string, name: string, password: string) => call<void>('POST', '/api/v1/setup', { token, name, password }),
  // Answers {code: true} when the account wants a code as well.
  login: (name: string, password: string, code: string) =>
    call<{ code: boolean } | undefined>('POST', '/api/v1/login', { name, password, code }),
  logout: () => call<void>('POST', '/api/v1/logout'),
  quit: () => call<void>('POST', '/api/v1/quit'),

  changePassword: (old: string, next: string) => call<void>('POST', '/api/v1/me/password', { old, new: next }),
  totpBegin: (password: string) => call<TotpStart>('POST', '/api/v1/me/totp/begin', { password }),
  totpConfirm: (code: string) => call<{ recovery: string[] }>('POST', '/api/v1/me/totp/confirm', { code }),
  totpOff: (password: string) => call<void>('POST', '/api/v1/me/totp/off', { password }),
  sessions: () => call<SessionView[]>('GET', '/api/v1/me/sessions'),
  endSessions: () => call<void>('POST', '/api/v1/me/sessions/end'),
  users: () => call<User[]>('GET', '/api/v1/users'),
  addUser: (u: UserInput & { password: string }) => call<User>('POST', '/api/v1/users', u),
  updateUser: (id: string, u: UserInput) => call<User>('PUT', `/api/v1/users/${id}`, u),
  deleteUser: (id: string) => call<void>('DELETE', `/api/v1/users/${id}`),
  resetPassword: (id: string, password: string) => call<void>('POST', `/api/v1/users/${id}/password`, { password }),
  resetTotp: (id: string) => call<void>('POST', `/api/v1/users/${id}/totp`),
  keys: () => call<ApiKey[]>('GET', '/api/v1/keys'),
  addKey: (k: KeyInput) => call<{ key: ApiKey; secret: string }>('POST', '/api/v1/keys', k),
  deleteKey: (id: string) => call<void>('DELETE', `/api/v1/keys/${id}`),
  audit: (q: string, offset: number, limit: number) =>
    call<{ entries: AuditEntry[]; more: boolean }>('GET', `/api/v1/audit?q=${encodeURIComponent(q)}&offset=${offset}&limit=${limit}`),

  drivers: () => call<DriverInfo[]>('GET', '/api/v1/drivers'),
  devices: () => call<Device[]>('GET', '/api/v1/devices'),
  device: (id: string) => call<Device>('GET', `/api/v1/devices/${id}`),
  createDevice: (d: DeviceInput) => call<Device>('POST', '/api/v1/devices', d),
  updateDevice: (id: string, d: DeviceInput) => call<Device>('PUT', `/api/v1/devices/${id}`, d),
  jobs: () => call<JobSummary[]>('GET', '/api/v1/jobs'),
  createJob: (s: JobSpec) => call<Job>('POST', '/api/v1/jobs', s),
  job: (id: string) => call<Job>('GET', `/api/v1/jobs/${id}`),
  jobOutput: (id: string, device: string) => call<{ text: string }>('GET', `/api/v1/jobs/${id}/output/${device}`),
  jobAction: (id: string, action: 'hold' | 'continue' | 'stop') => call<Job>('POST', `/api/v1/jobs/${id}/${action}`),
  deleteJob: (id: string) => call<void>('DELETE', `/api/v1/jobs/${id}`),
  commands: () => call<SavedCommand[]>('GET', '/api/v1/commands'),
  saveCommand: (c: Omit<SavedCommand, 'id'>) => call<SavedCommand[]>('POST', '/api/v1/commands', c),
  deleteCommand: (id: string) => call<SavedCommand[]>('DELETE', `/api/v1/commands/${id}`),

  updates: () => call<Updates>('GET', '/api/v1/updates'),
  updateSchedule: (every: number) => call<void>('PUT', '/api/v1/updates/schedule', { every }),
  checkUpdates: (devices: string[]) => call<{ asked: number }>('POST', '/api/v1/updates/check', { devices }),
  report: (q: ReportQuery) => call<Report>('GET', '/api/v1/reports?' + reportQuery(q)),
  reportFile: (q: ReportQuery) => download('/api/v1/reports/file?' + reportQuery(q), undefined, 'GET'),
  policy: (sites: string[]) => call<Policy>('GET', '/api/v1/policy' + sitesQuery(sites)),
  policyFile: (sites: string[]) => download('/api/v1/policy/file' + sitesQuery(sites), undefined, 'GET'),
  savePolicyRule: (r: PolicyRule) => call<PolicyRule>('POST', '/api/v1/policy/rules', r),
  deletePolicyRule: (id: string) => call<void>('DELETE', `/api/v1/policy/rules/${id}`),
  exceptPolicyRule: (id: string, b: { device: string; on: boolean; note: string }) => call<void>('PUT', `/api/v1/policy/rules/${id}/except`, b),
  reportPlans: () => call<ReportPlan[]>('GET', '/api/v1/reports/plans'),
  saveReportPlan: (p: ReportPlan) => call<ReportPlan>('POST', '/api/v1/reports/plans', p),
  deleteReportPlan: (id: string) => call<void>('DELETE', `/api/v1/reports/plans/${id}`),
  sendReport: (id: string) => call<void>('POST', `/api/v1/reports/plans/${id}/send`),
  logs: (q: { device: string; q: string; level: string; since: string; until: string; cursor: string }) =>
    call<{ entries: LogLine[]; next?: string; reached?: string }>(
      'GET',
      '/api/v1/logs?' + new URLSearchParams(Object.entries(q).filter(([, v]) => v)).toString(),
    ),
  logState: () => call<LogState>('GET', '/api/v1/logs/state'),
  logReceiver: () => call<LogReceiver>('GET', '/api/v1/logs/receiver'),
  saveLogReceiver: (b: LogSettings) => call<void>('PUT', '/api/v1/logs/receiver', b),
  tryLogWatch: (w: LogWatch) => call<LogTrial>('POST', '/api/v1/logs/watches/try', w),
  logWatches: () => call<LogWatch[]>('GET', '/api/v1/logs/watches'),
  saveLogWatch: (w: LogWatch) => call<LogWatch>('POST', '/api/v1/logs/watches', w),
  deleteLogWatch: (id: string) => call<void>('DELETE', `/api/v1/logs/watches/${id}`),
  vulnerabilities: (device?: string) => call<Vulns>('GET', '/api/v1/vulnerabilities' + (device ? `?device=${encodeURIComponent(device)}` : '')),
  exposure: (device?: string) => call<Exposure>('GET', '/api/v1/exposure' + (device ? `?device=${encodeURIComponent(device)}` : '')),
  checkExposure: (devices: string[]) => call<{ asked: number }>('POST', '/api/v1/exposure/check', { devices }),
  acceptService: (id: string, b: { on: boolean; device: string; reach?: string; note: string }) =>
    call<void>('PUT', `/api/v1/exposure/${id}/accepted`, b),
  checkVulns: () => call<void>('POST', '/api/v1/vulnerabilities/check'),
  vulnSchedule: (on: boolean) => call<void>('PUT', '/api/v1/vulnerabilities/schedule', { on }),
  acceptVuln: (id: string, b: { on: boolean; device: string; note: string }) => call<void>('PUT', `/api/v1/vulnerabilities/${id}/accepted`, b),
  saveWindow: (w: MaintenanceWindow) =>
    w.id ? call<MaintenanceWindow>('PUT', `/api/v1/windows/${w.id}`, w) : call<MaintenanceWindow>('POST', '/api/v1/windows', w),
  deleteWindow: (id: string) => call<void>('DELETE', `/api/v1/windows/${id}`),
  templates: () => call<{ every: number; templates: TemplateSummary[] }>('GET', '/api/v1/templates'),
  template: (id: string) => call<{ template: Template; devices: TemplateRow[] }>('GET', `/api/v1/templates/${id}`),
  saveTemplate: (t: Template) =>
    t.id ? call<Template>('PUT', `/api/v1/templates/${t.id}`, t) : call<Template>('POST', '/api/v1/templates', t),
  deleteTemplate: (id: string) => call<void>('DELETE', `/api/v1/templates/${id}`),
  templateSchedule: (every: number) => call<void>('PUT', '/api/v1/templates/schedule', { every }),
  checkTemplate: (id: string, devices: string[]) => call<{ asked: number }>('POST', `/api/v1/templates/${id}/check`, { devices }),
  templateFound: (id: string, device: string) => call<TemplateFound>('GET', `/api/v1/templates/${id}/found/${device}`),

  backups: () => call<BackupOverview>('GET', '/api/v1/backups'),
  saveBackupPlan: (p: Omit<BackupPlan, 'id'>) => call<BackupOverview>('PUT', '/api/v1/backups/plans', p),
  deleteBackupPlan: (id: string) => call<BackupOverview>('DELETE', `/api/v1/backups/plans/${id}`),
  // password: undefined keeps the one that is set, '' removes it
  saveBackupSettings: (folder: string, password?: string) =>
    call<BackupOverview>('PUT', '/api/v1/backups/settings', { folder, password }),
  runBackups: (ids: string[]) => call<{ queued: number }>('POST', '/api/v1/backups/run', { ids }),
  stopBackups: () => call<BackupOverview>('POST', '/api/v1/backups/stop'),
  backupFiles: (id: string) => call<BackupFile[]>('GET', dev(id, 'backups')),
  downloadBackup: (id: string, file: string) => download(dev(id, `backups/${file}/file`), undefined, 'GET'),
  backupPassword: (id: string, file: string) => call<{ password: string }>('GET', dev(id, `backups/${file}/password`)),
  deleteBackup: (id: string, file: string) => call<void>('DELETE', dev(id, `backups/${file}`)),
  keptUpload: (id: string, file: string) => call<{ sha256?: string }>('POST', dev(id, `backups/${file}/upload`)),
  keptApply: (id: string, file: string) => call<{ address?: string }>('POST', dev(id, `backups/${file}/apply`)),
  alerts: (limit = 300) => call<{ alerts: Alert[]; mutes: Mute[] }>('GET', `/api/v1/alerts?limit=${limit}`),
  alertRules: () => call<AlertRule[]>('GET', '/api/v1/alerts/rules'),
  saveAlertRules: (r: AlertRule[]) => call<AlertRule[]>('PUT', '/api/v1/alerts/rules', r),
  channels: () => call<{ types: ChannelType[]; channels: Channel[] }>('GET', '/api/v1/alerts/channels'),
  saveChannel: (c: ChannelInput) => call<Channel>('POST', '/api/v1/alerts/channels', c),
  testChannel: (c: ChannelInput) => call<void>('POST', '/api/v1/alerts/channels/test', c),
  deleteChannel: (id: string) => call<void>('DELETE', `/api/v1/alerts/channels/${id}`),
  addMute: (m: Omit<Mute, 'id'>) => call<Mute>('POST', '/api/v1/alerts/mutes', m),
  removeMute: (id: string) => call<void>('DELETE', `/api/v1/alerts/mutes/${id}`),

  map: (view: string, ask = false) =>
    call<NetworkMap>(ask ? 'POST' : 'GET', `/api/v1/topology${ask ? '/poll' : ''}?view=${encodeURIComponent(view)}`),
  drawLink: (l: { a: string; b: string; portA: string; portB: string; kind: LinkKind; note: string }) =>
    call<{ id: string }>('POST', '/api/v1/topology/links', l),
  eraseLink: (id: string) => call<void>('DELETE', `/api/v1/topology/links/${id}`),
  hideOnMap: (key: string, hide: boolean) => call<void>('PUT', '/api/v1/topology/hidden', { key, hide }),
  arrangeMap: (view: string, at: Record<string, MapPoint>) => call<void>('PUT', '/api/v1/topology/layout', { view, at }),

  places: () => call<Places>('GET', '/api/v1/places'),
  place: (b: { site?: string; device?: string; place: string }) => call<void>('PUT', '/api/v1/places', b),
  saveMapBase: (b: MapSettings) => call<MapBase>('PUT', '/api/v1/places/base', b),

  importDevices: (b: { csv: string; driver: string; update: boolean; dryRun: boolean }) =>
    call<ImportResult>('POST', '/api/v1/devices/import', b),
  labelDevices: (b: Labels) => call<Device[]>('POST', '/api/v1/devices/labels', b),
  fields: () => call<DeviceField[]>('GET', '/api/v1/fields'),
  saveField: (f: Omit<DeviceField, 'used'>) => call<DeviceField>('POST', '/api/v1/fields', f),
  orderFields: (ids: string[]) => call<void>('PUT', '/api/v1/fields/order', { ids }),
  deleteField: (id: string) => call<void>('DELETE', `/api/v1/fields/${id}`),
  deleteDevice: (id: string) => call<void>('DELETE', `/api/v1/devices/${id}`),
  managed: (id: string) => call<Managed[]>('GET', dev(id, 'managed')),
  adopt: (id: string, devices: { ref: string; site: string }[]) => call<Device[]>('POST', dev(id, 'managed'), { devices }),
  testDevice: (d: DeviceInput & { id?: string }) => call<TestResult>('POST', '/api/v1/devices/test', d),
  inbox: () => call<Inbox>('GET', '/api/v1/inbox'),
  searchDevices: () => call<void>('POST', '/api/v1/inbox/search'),
  setInbox: (s: InboxSettings) => call<void>('PUT', '/api/v1/inbox/settings', s),
  ignoreFound: (ids: string[], on: boolean) => call<void>('PUT', '/api/v1/inbox/ignored', { ids, on }),
  pollDevice: (id: string) => call<Snapshot>('POST', `/api/v1/devices/${id}/poll`),
  rebootDevice: (id: string) => call<void>('POST', `/api/v1/devices/${id}/reboot`),

  settingsTree: (id: string) => call<CfgTree>('GET', `/api/v1/devices/${id}/settings/tree`),
  settingsPage: (id: string, menu: string[]) =>
    call<CfgPage>('GET', `/api/v1/devices/${id}/settings/page?${menu.map((m) => 'm=' + encodeURIComponent(m)).join('&')}`),
  settingsRead: (id: string, path: string, all = false) =>
    call<{ data: unknown }>('GET', `/api/v1/devices/${id}/settings/data?path=${encodeURIComponent(path)}${all ? '&all=1' : ''}`).then(
      (r) => r.data,
    ),
  settingsWrite: (id: string, method: 'POST' | 'PUT' | 'DELETE', path: string, data?: unknown, noUndo = false) =>
    call<{ data: unknown }>('POST', `/api/v1/devices/${id}/settings/data`, { method, path, data, ...(noUndo ? { noUndo } : {}) }).then((r) => r.data),
}

// typeName is how a type of device is shown and written to files: a vendor may have several.
export function typeName(drivers: DriverInfo[], id?: string): string {
  const d = drivers.find((x) => x.id === id)
  return d ? `${d.vendor} ${d.name}` : (id ?? '—')
}
