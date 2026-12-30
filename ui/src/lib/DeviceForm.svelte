<script lang="ts">
  // Add / edit a device. The driver's fields (from the backend) build the form, so a new vendor
  // needs no UI code here.
  import { onMount } from 'svelte'
  import { api, type Device, type DeviceInput, type DevicePreset, type DriverInfo, type TestResult } from './api'
  import Led from './Led.svelte'
  import { stateLed } from './format'
  import FieldInput from './fleet/FieldInput.svelte'
  import { groupsOf, sitesOf, tagsOf } from './fleet/fleet.svelte'
  import { own } from './fleet/own.svelte'
  import TagInput from './fleet/TagInput.svelte'
  import { placeText } from './geo/geo'

  let {
    drivers,
    device = null,
    preset = null,
    devices = [],
    through = '',
    onSaved,
    onClose,
  }: {
    drivers: DriverInfo[]
    device?: Device | null
    preset?: DevicePreset | null // a new device found on the network
    devices?: Device[] // their sites, groups and tags are offered
    through?: string // the controller the device is reached through: no address and login of its own
    onSaved: (d: Device) => void
    onClose: () => void
  } = $props()

  let dialog: HTMLDialogElement
  // Initial values are copied once when the dialog opens; the props do not change while it is open.
  // svelte-ignore state_referenced_locally
  let driverId = $state(device?.driver ?? preset?.driver ?? drivers[0]?.id ?? '')
  // svelte-ignore state_referenced_locally
  let name = $state(device?.name ?? preset?.name ?? '')
  // svelte-ignore state_referenced_locally
  let host = $state(device?.host ?? preset?.host ?? '')
  // svelte-ignore state_referenced_locally
  let site = $state(device?.site ?? '')
  // svelte-ignore state_referenced_locally
  let group = $state(device?.group ?? '')
  // svelte-ignore state_referenced_locally
  let tags = $state<string[]>([...(device?.tags ?? [])])
  // svelte-ignore state_referenced_locally
  let note = $state(device?.note ?? '')
  // svelte-ignore state_referenced_locally
  let place = $state(device?.place ? placeText(device.place) : '')
  // svelte-ignore state_referenced_locally
  let written = $state<Record<string, string>>(Object.fromEntries(own.list.map((f) => [f.id, device?.fields?.[f.id] ?? ''])))
  let values = $state<Record<string, unknown>>({})
  let secretValues = $state<Record<string, string>>({})
  let busy = $state<'' | 'test' | 'save'>('')
  let error = $state('')
  let test = $state<TestResult | null>(null)

  const drv = $derived(drivers.find((d) => d.id === driverId))
  const editing = $derived(device !== null)
  // The fields that go with what is chosen in the others.
  const fields = $derived(
    drv?.fields.filter((f) => Object.entries(f.when ?? {}).every(([k, list]) => list.includes(String(values[k] ?? '')))) ?? [],
  )

  $effect(() => {
    // Defaults of the chosen driver, overlaid with the saved config when editing.
    const d = drv
    if (!d) return
    const v: Record<string, unknown> = {}
    for (const f of d.fields) if (!f.secret) v[f.key] = device?.config?.[f.key] ?? f.default ?? (f.type === 'bool' ? false : '')
    values = v
  })

  onMount(() => dialog.showModal())

  function input(): DeviceInput {
    const secrets: Record<string, string> = {}
    for (const [k, v] of Object.entries(secretValues)) if (v !== '') secrets[k] = v
    return { name: name.trim(), driver: driverId, host: host.trim(), site: site.trim(), group: group.trim(), tags: [...tags], note: note.trim(), place: place.trim(), fields: { ...written }, config: { ...values }, secrets }
  }

  async function runTest() {
    busy = 'test'
    error = ''
    test = null
    try {
      test = await api.testDevice({ ...input(), id: device?.id })
      if (test.ok && !name.trim() && test.facts) name = (driverId === 'snmp' && test.facts.hostname) || test.facts.model
    } catch (e) {
      error = (e as Error).message
    } finally {
      busy = ''
    }
  }

  async function save(e: SubmitEvent) {
    e.preventDefault()
    busy = 'save'
    error = ''
    try {
      const saved = device ? await api.updateDevice(device.id, input()) : await api.createDevice(input())
      onSaved(saved)
    } catch (err) {
      error = (err as Error).message
    } finally {
      busy = ''
    }
  }
</script>

<dialog bind:this={dialog} onclose={onClose} aria-labelledby="device-form-title">
  <form onsubmit={save}>
    <header>
      <h2 id="device-form-title">{editing ? `Edit ${device?.name}` : 'Add device'}</h2>
    </header>

    <div class="body">
      {#if drivers.length > 1 && !editing}
        <label>
          <span>Type</span>
          <select bind:value={driverId}>
            {#each drivers as d (d.id)}<option value={d.id}>{d.vendor} {d.name}</option>{/each}
          </select>
        </label>
      {:else if drv}
        <p class="driver"><span class="muted">{through ? 'Reached through' : 'Type'}</span>{through || `${drv.vendor} ${drv.name}`}</p>
      {/if}

      <div class="row">
        {#if !through}<label class="grow">
          <span>Address</span>
          <!-- svelte-ignore a11y_autofocus -->
          <input bind:value={host} required autofocus={!preset} placeholder="192.168.1.1" spellcheck="false" />
          <small>IP or host name, with :port when not {drv?.port ?? 443}</small>
        </label>{/if}
        <label class="grow">
          <span>Name</span>
          <input bind:value={name} placeholder="Taken from the device when empty" />
        </label>
      </div>
      <div class="row">
        <label class="grow">
          <span>Site</span>
          <input bind:value={site} list="known-sites" placeholder="Optional" />
          <datalist id="known-sites">{#each sitesOf(devices) as s (s)}<option value={s}></option>{/each}</datalist>
        </label>
        <label class="grow">
          <span>Group in the site</span>
          <input bind:value={group} list="known-groups" placeholder="Optional: a floor, a rack" />
          <datalist id="known-groups">{#each groupsOf(devices).filter((g) => g.site === site.trim()) as g (g.name)}<option value={g.name}></option>{/each}</datalist>
        </label>
      </div>
      <div class="field">
        <label for="device-tags"><span>Tags</span></label>
        <TagInput id="device-tags" bind:tags known={tagsOf(devices)} />
      </div>

      {#if drv && !through}
        <div class="row">
          {#each fields.filter((f) => f.type !== 'bool') as f (f.key)}
            <label class="grow">
              <span>{f.label}</span>
              {#if f.secret}
                <!-- svelte-ignore a11y_autofocus -->
                <input
                  type="password"
                  bind:value={secretValues[f.key]}
                  autofocus={!!preset}
                  required={f.required && !device?.secretsSet.includes(f.key)}
                  placeholder={device?.secretsSet.includes(f.key) ? 'Saved; leave empty to keep' : ''}
                  autocomplete="new-password"
                />
              {:else if f.options}
                <select bind:value={values[f.key]}>
                  {#each f.options as o (o)}<option value={o}>{o}</option>{/each}
                </select>
              {:else}
                <input
                  type={f.type === 'number' ? 'number' : 'text'}
                  bind:value={values[f.key]}
                  required={f.required}
                  spellcheck="false"
                />
              {/if}
              {#if f.help}<small>{f.help}</small>{/if}
            </label>
          {/each}
        </div>
        {#each fields.filter((f) => f.type === 'bool') as f (f.key)}
          <label class="check">
            <input type="checkbox" checked={!!values[f.key]} onchange={(e) => (values[f.key] = e.currentTarget.checked)} />
            <span>
              {f.label}
              {#if f.help}<small>{f.help}</small>{/if}
            </span>
          </label>
        {/each}
      {/if}

      <label>
        <span>Note</span>
        <input bind:value={note} placeholder="Where it stands, whom to call" />
      </label>
      <label>
        <span>Coordinates</span>
        <input bind:value={place} placeholder="50.4501, 30.5234" spellcheck="false" />
        <small>Only when it does not stand where its site does. The place of a site is chosen on the map.</small>
      </label>
      {#if own.list.length}
        <div class="own">
          {#each own.list as f (f.id)}
            <label>
              <span>{f.name}</span>
              <FieldInput field={f} bind:value={() => written[f.id] ?? '', (v) => (written[f.id] = v)} />
            </label>
          {/each}
        </div>
      {/if}

      {#if test}
        <div class="test" role="status">
          <Led state={stateLed(test.state)} />
          <div>
            <p>{test.message}</p>
            {#if test.hint}<p class="muted">{test.hint}</p>{/if}
          </div>
        </div>
      {/if}
      {#if error}<p class="error" role="alert">{error}</p>{/if}
    </div>

    <footer>
      {#if !through}
        <button type="button" onclick={runTest} disabled={!!busy || !host.trim()}>
          {busy === 'test' ? 'Testing' : 'Test connection'}
        </button>
      {/if}
      <span class="spacer"></span>
      <button type="button" class="quiet" onclick={() => dialog.close()}>Cancel</button>
      <button class="primary" disabled={!!busy || !host.trim()}>{busy === 'save' ? 'Saving' : editing ? 'Save' : 'Add device'}</button>
    </footer>
  </form>
</dialog>

<style>
  dialog {
    width: min(560px, calc(100vw - 32px));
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
  dialog[open] {
    animation: rise 220ms var(--ease);
  }
  @keyframes rise {
    from {
      opacity: 0;
      transform: translateY(8px);
    }
  }
  header {
    padding: 24px 24px 0;
  }
  h2 {
    font-size: 18px;
    line-height: 24px;
    font-weight: 500;
  }
  .body {
    padding: 20px 24px;
    display: flex;
    flex-direction: column;
    gap: 16px;
  }
  .row {
    display: flex;
    gap: 12px;
    flex-wrap: wrap;
  }
  .grow {
    flex: 1 1 200px;
    min-width: 0;
  }
  .own {
    display: grid;
    grid-template-columns: repeat(auto-fit, minmax(200px, 1fr));
    gap: 16px 12px;
  }
  .field {
    display: flex;
    flex-direction: column;
    gap: 6px;
  }
  label {
    display: flex;
    flex-direction: column;
    gap: 6px;
  }
  label > span {
    font-weight: 500;
  }
  small {
    color: var(--text-3);
    font-size: 12px;
    line-height: 16px;
  }
  select {
    font: inherit;
    color: var(--text);
    height: 36px;
    padding: 0 8px;
    background: var(--raised);
    border: 1px solid var(--border);
    border-radius: var(--r-control);
  }
  .driver {
    display: flex;
    gap: 12px;
  }
  .check {
    flex-direction: row;
    align-items: flex-start;
    gap: 10px;
  }
  .check input {
    height: 16px;
    width: 16px;
    margin: 2px 0 0;
    accent-color: var(--accent);
  }
  .check span {
    display: flex;
    flex-direction: column;
    gap: 2px;
    font-weight: 400;
  }
  .test {
    display: flex;
    gap: 10px;
    align-items: baseline;
    padding: 12px;
    background: var(--raised);
    border-radius: var(--r-control);
  }
  .test div {
    display: flex;
    flex-direction: column;
    gap: 2px;
  }
  .error {
    color: var(--negative);
  }
  footer {
    position: sticky; /* a form with many fields is longer than the window */
    bottom: 0;
    background: var(--surface);
    display: flex;
    gap: 8px;
    padding: 16px 24px 24px;
    border-top: 1px solid var(--border);
  }
  .spacer {
    flex: 1;
  }
</style>
