<script lang="ts">
  // A device list from a table. The backend first says what every line would do; nothing changes until the button.
  import { onMount } from 'svelte'
  import { api, typeName, type DriverInfo, type ImportResult, type ImportRow } from '../api'
  import { saveCsv } from '../csv'
  import FilePick from '../FilePick.svelte'
  import { own } from './own.svelte'

  let { drivers, onDone, onClose }: { drivers: DriverInfo[]; onDone: () => void; onClose: () => void } = $props()

  let dialog: HTMLDialogElement
  let file = $state<File | null>(null)
  // svelte-ignore state_referenced_locally
  let driver = $state(drivers[0]?.id ?? '')
  let update = $state(false)
  let csv = $state('')
  let plan = $state<ImportResult | null>(null)
  let busy = $state(false)
  let error = $state('')
  let run = 0

  const SHOWN = 200
  const text: Record<ImportRow['action'], string> = { add: 'Add', update: 'Update', skip: 'In the list already', error: '' }
  const count = (a: ImportRow['action']) => plan?.rows.filter((r) => r.action === a).length ?? 0
  const adds = $derived(count('add'))
  const updates = $derived(count('update'))
  const errors = $derived(count('error'))
  const skips = $derived(count('skip'))
  // What needs a look comes first.
  const rows = $derived(plan ? [...plan.rows].sort((a, b) => +(b.action === 'error') - +(a.action === 'error') || a.line - b.line) : [])
  const button = $derived(
    adds && updates ? `Add ${adds}, update ${updates}` : updates ? `Update ${updates}` : `Add ${adds} ${adds === 1 ? 'device' : 'devices'}`,
  )

  onMount(() => dialog.showModal())

  // Excel saves "CSV" in the Windows code page and "Unicode text" in UTF-16.
  async function read(f: File): Promise<string> {
    const b = new Uint8Array(await f.arrayBuffer())
    if (b[0] === 0xff && b[1] === 0xfe) return new TextDecoder('utf-16le').decode(b)
    try {
      return new TextDecoder('utf-8', { fatal: true }).decode(b)
    } catch {
      return new TextDecoder('windows-1251').decode(b)
    }
  }

  // Check again when the file or a choice changes; only the latest answer counts.
  $effect(() => {
    const f = file
    const opt = { driver, update }
    const me = ++run
    plan = null
    error = ''
    if (!f) return
    if (f.size > 2 << 20) {
      error = 'The file is larger than 2 MB. Is it a device list?'
      return
    }
    ;(async () => {
      try {
        const t = await read(f)
        const p = await api.importDevices({ csv: t, ...opt, dryRun: true })
        if (me === run) [csv, plan] = [t, p]
      } catch (e) {
        if (me === run) error = (e as Error).message
      }
    })()
  })

  async function go() {
    busy = true
    error = ''
    try {
      await api.importDevices({ csv, driver, update, dryRun: false })
      onDone()
      dialog.close()
    } catch (e) {
      error = (e as Error).message
    } finally {
      busy = false
    }
  }

  function sample() {
    const d = drivers.find((x) => x.id === driver)
    const extra = d?.fields.filter((f) => f.key !== 'username' && f.key !== 'password') ?? []
    const takes = (key: string) => d?.fields.some((f) => f.key === key)
    saveCsv(
      'devices-sample',
      ['Name', 'Address', 'Type', 'Site', 'Group', 'Tags', 'Note', 'Site location', 'Username', 'Password', ...extra.map((f) => f.label), ...own.list.map((f) => f.name)],
      [['Office router', '192.168.1.1', d && typeName(drivers, d.id), 'Head office', 'Rack 1', 'core, vpn', '', '50.4501, 30.5234', takes('password') ? 'admin' : '', '', ...extra.map((f) => (f.type === 'bool' ? (f.default ? 'yes' : 'no') : String(f.default ?? ''))), ...own.list.map(() => '')]],
    )
  }
</script>

<dialog bind:this={dialog} onclose={onClose} aria-labelledby="import-title">
  <header>
    <h2 id="import-title">Import devices</h2>
    <p class="muted">
      A CSV table with column names in the first line. Address is required; Name, Type, Site, Group, Tags, Note, Site
      location, Location, Username, Password{#each own.list as f (f.id)}, {f.name}{/each} are optional. <button type="button" class="text" onclick={sample}>Download a sample</button>
    </p>
  </header>

  <div class="body">
    <div class="choices">
      <FilePick bind:file label="Choose file" accept=".csv,.txt,text/csv" disabled={busy} />
      <label class="type">
        <span class="muted">Lines without a type are</span>
        <select bind:value={driver} disabled={busy}>
          {#each drivers as d (d.id)}<option value={d.id}>{d.vendor} {d.name}</option>{/each}
        </select>
      </label>
    </div>
    <label class="check">
      <input type="checkbox" bind:checked={update} disabled={busy} />
      <span>
        Update devices that are in the list already
        <small>Found by address. Only the columns in the file change; an empty password keeps the saved one.</small>
      </span>
    </label>

    {#if error}
      <p class="error" role="alert">{error}</p>
    {:else if plan && !plan.rows.length}
      <p class="muted">The file has column names but no devices.</p>
    {:else if plan}
      <p role="status">
        {[
          `${adds} to add`,
          updates && `${updates} to update`,
          skips && `${skips} in the list already`,
          errors && `${errors} with an error, left out`,
        ]
          .filter(Boolean)
          .join(', ')}
      </p>
      <div class="table-wrap rows">
        <table class="data">
          <thead><tr><th class="num">Line</th><th>Device</th><th>Type</th><th>Site</th><th>What happens</th></tr></thead>
          <tbody>
            {#each rows.slice(0, SHOWN) as r (r.line)}
              <tr>
                <td class="num">{r.line}</td>
                <td>
                  <p>{r.name || r.host || '—'}</p>
                  {#if r.name && r.host}<p class="sub">{r.host}</p>{/if}
                </td>
                <td>{typeName(drivers, r.driver)}</td>
                <td>{r.site || '—'}</td>
                <td class:error={r.action === 'error'} class:muted={r.action === 'skip'}>{r.error ?? text[r.action]}</td>
              </tr>
            {/each}
          </tbody>
        </table>
      </div>
      {#if rows.length > SHOWN}<p class="muted">Showing the first {SHOWN} of {rows.length} lines.</p>{/if}
      {#if plan.ignored.length}<p class="muted">Columns not used: {plan.ignored.join(', ')}</p>{/if}
    {/if}
  </div>

  <footer>
    <p class="muted small">Passwords are stored encrypted. Delete the file afterwards if it has them.</p>
    <span class="spacer"></span>
    <button type="button" class="quiet" onclick={() => dialog.close()}>Cancel</button>
    <button type="button" class="primary" onclick={go} disabled={busy || !(adds + updates)}>
      {busy ? 'Importing' : plan && adds + updates ? button : 'Import'}
    </button>
  </footer>
</dialog>

<style>
  dialog {
    width: min(760px, calc(100vw - 32px));
    padding: 0;
    border: 1px solid var(--border-strong);
    border-radius: 16px;
    background: var(--surface);
    color: var(--text);
    box-shadow: 0 24px 64px rgb(0 0 0 / 0.35);
  }
  dialog::backdrop {
    background: rgb(0 0 0 / 0.5);
  }
  header {
    padding: 24px 24px 0;
    display: flex;
    flex-direction: column;
    gap: 6px;
  }
  h2 {
    font-size: 18px;
    line-height: 24px;
    font-weight: 500;
  }
  .text {
    all: unset;
    cursor: pointer;
    color: var(--accent);
  }
  .text:hover {
    text-decoration: underline;
  }
  .text:focus-visible {
    outline: 2px solid var(--accent);
    outline-offset: 2px;
    border-radius: 4px;
  }
  .body {
    padding: 20px 24px;
    display: flex;
    flex-direction: column;
    gap: 16px;
  }
  .choices {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    justify-content: space-between;
    gap: 12px;
  }
  .type {
    display: flex;
    align-items: center;
    gap: 8px;
  }
  select {
    height: 36px;
  }
  .check {
    display: flex;
    align-items: flex-start;
    gap: 10px;
  }
  .check input {
    width: 16px;
    height: 16px;
    margin: 2px 0 0;
    accent-color: var(--accent);
  }
  .check span {
    display: flex;
    flex-direction: column;
    gap: 2px;
  }
  small,
  .sub {
    color: var(--text-3);
    font-size: 12px;
    line-height: 16px;
  }
  .rows {
    max-height: min(320px, 34vh);
    overflow: auto;
  }
  .rows th {
    position: sticky;
    top: 0;
    background: var(--surface);
  }
  .error {
    color: var(--negative);
  }
  td.error {
    white-space: normal;
  }
  footer {
    display: flex;
    align-items: center;
    gap: 8px;
    padding: 16px 24px 24px;
    border-top: 1px solid var(--border);
  }
  .small {
    font-size: 13px;
  }
  .spacer {
    flex: 1;
  }
</style>
