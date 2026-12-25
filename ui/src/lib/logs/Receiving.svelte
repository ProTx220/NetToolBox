<script lang="ts">
  // The receiver: whether it listens, how long messages stay, and how devices are told to send them.
  import { onMount } from 'svelte'
  import { Copy, Play } from '@lucide/svelte'
  import { api, type Device, type DriverInfo, type LogReceiver, type LogState } from '../api'
  import { copy } from '../clipboard'
  import { bytes, dateTime } from '../format'
  import JobForm from '../jobs/JobForm.svelte'
  import { plural } from '../jobs/jobs'
  import Led from '../Led.svelte'
  import { link } from '../router.svelte'

  let { devices, drivers }: { devices: Device[]; drivers: DriverInfo[] } = $props()

  let r = $state<LogReceiver | null>(null)
  let heard = $state<LogState['heard']>({})
  let form = $state({ on: false, port: 514, days: 30, mb: 500, traps: false, trapPort: 162 })
  let saved = $state('')
  let busy = $state(false)
  let error = $state('')
  let note = $state('')
  let copied = $state(false)
  let running = $state(false)
  let address = $state('')

  const changed = $derived(JSON.stringify(form) !== saved)
  const flooding = $derived(devices.filter((d) => heard[d.id]?.dropped))
  const senders = $derived(devices.filter((d) => heard[d.id]).length)
  // The address this page was opened with is one that works, unless it is this computer itself.
  const here = /^(localhost|127\.|\[)/.test(location.hostname) ? '' : location.hostname
  const addresses = $derived([...new Set([...(here ? [here] : []), ...(r?.addresses ?? [])])])
  const routers = $derived(devices.filter((d) => d.driver === 'routeros'))
  const has = (...ids: string[]) => devices.some((d) => ids.includes(d.driver))

  // critical,!error: RouterOS marks most of them as errors too, and would send those twice.
  const command = $derived(
    [
      '/system logging remove [find action=nettoolbox]',
      '/system logging action remove [find name=nettoolbox]',
      `/system logging action add name=nettoolbox target=remote remote=${address} remote-port=${r?.port ?? 514}`,
      ...['info', 'warning', 'error', 'critical,!error'].map((t) => `/system logging add topics=${t} action=nettoolbox`),
    ].join('\n'),
  )

  async function load(first = false) {
    try {
      const [a, b] = await Promise.all([api.logReceiver(), api.logState()])
      r = a
      heard = b.heard
      if (first || !changed) {
        form = { on: a.on, port: a.port, days: a.days, mb: a.mb, traps: a.traps, trapPort: a.trapPort }
        saved = JSON.stringify(form)
      }
      address ||= addresses[0] ?? ''
      if (first) error = ''
    } catch (e) {
      error = (e as Error).message
    }
  }
  onMount(() => {
    load(true)
    const t = setInterval(() => !document.hidden && !busy && load(), 5_000)
    return () => clearInterval(t)
  })

  async function save(e: SubmitEvent) {
    e.preventDefault()
    busy = true
    error = note = ''
    try {
      await api.saveLogReceiver({ ...form })
      await new Promise((ok) => setTimeout(ok, 300)) // the port is opened, or not
      await load(true)
      note = 'Saved'
    } catch (err) {
      error = (err as Error).message
    } finally {
      busy = false
    }
  }

  async function copyIt() {
    await copy(command)
    copied = true
    setTimeout(() => (copied = false), 2000)
  }
</script>

{#snippet source(name: string, on: 'on' | 'traps', port: 'port' | 'trapPort', runs: boolean, at: number, fault?: string)}
  <div class="source">
    <label class="check"><input type="checkbox" bind:checked={form[on]} />{name}</label>
    <label class="port"><span>Port</span><input type="number" min="1" max="65535" bind:value={form[port]} required aria-label="Port for {name}" /></label>
    <p class="status">
      <Led state={fault ? 'fault' : runs ? 'on' : 'off'} label="" />
      <span class:bad={fault}>{fault || (runs ? `Listening on port ${at}` : 'Off')}</span>
    </p>
  </div>
{/snippet}

{#if !r}
  <p class={error ? 'bad' : 'muted'}>{error || 'Loading'}</p>
{:else}
  <form class="card" onsubmit={save}>
    <div class="card-head">
      <h2>Receiver</h2>
      <p>
        Takes syslog (UDP and TCP) and SNMP traps (UDP). Apart from traps of SNMP v3 they have no passwords: anybody who reaches the port
        can send in the name of a device, so keep it inside your network.
      </p>
    </div>
    <div class="fields">
      {@render source('Syslog', 'on', 'port', r.on, r.port, r.fault)}
      {@render source('SNMP traps', 'traps', 'trapPort', r.traps, r.trapPort, r.trapFault)}
      <div class="row">
        <label><span>Keep, days</span><input type="number" min="1" max="3650" bind:value={form.days} required /></label>
        <label><span>At most, MB</span><input type="number" min="20" max="1000000" bind:value={form.mb} required /></label>
      </div>
      {#if r.oldest}<p class="muted">{bytes(r.bytes)} kept, since {dateTime(r.oldest)}.</p>{/if}
      {#each flooding as d (d.id)}
        <p class="muted">{d.name} sends more than 100 messages a second; {heard[d.id].dropped} were not kept.</p>
      {/each}
      {#if r.lost}<p class="bad">{r.lost} messages came too fast and were lost since the start.</p>{/if}
    </div>
    <footer>
      <button class="primary" disabled={busy || !changed}>{busy ? 'Saving' : 'Save'}</button>
      {#if error}<p class="bad" role="alert">{error}</p>{:else if note && !changed}<p class="muted" role="status">{note}</p>{/if}
    </footer>
  </form>

  <section class="card">
    <div class="card-head">
      <h2>Tell the devices to send</h2>
      <p>{senders ? `${plural(senders)} of ${devices.length} sent something since NetToolBox was started.` : 'No device has sent anything since NetToolBox was started.'}</p>
    </div>
    <div class="fields">
      <div class="row">
        <label class="wide">
          <span>Address of this computer, as devices reach it</span>
          <input bind:value={address} list="log-addresses" placeholder="192.168.88.10" />
          <datalist id="log-addresses">{#each addresses as a (a)}<option value={a}></option>{/each}</datalist>
        </label>
      </div>
      {#if has('routeros') || !devices.length}
        <div class="vendor">
          <h3>MikroTik, syslog</h3>
          <p>
            Run this in the terminal. It adds a target of its own and leaves the other logging rules alone. For routers behind one shared
            address, add <code>remote-log-format=syslog</code> (RouterOS 7.18 and later) or <code>bsd-syslog=yes</code> (earlier): then the name of the router is sent
            too.
          </p>
          <pre>{command}</pre>
          <div class="buttons">
            <button type="button" onclick={copyIt}><Copy size={16} strokeWidth={1.5} />{copied ? 'Copied' : 'Copy'}</button>
            {#if routers.length}
              <button type="button" disabled={!address.trim()} onclick={() => (running = true)}><Play size={16} strokeWidth={1.5} />Run on devices</button>
            {/if}
          </div>
        </div>
      {/if}
      <div class="vendor">
        <h3>SNMP traps, any vendor</h3>
        <p>
          On the page of the device where SNMP is set, usually called traps, notifications or trap host: <code>{address || 'this address'}</code>, port {r.trapPort},
          version 2c. v3 works for devices that are watched over SNMP v3, with the same user; send traps then, not informs.
        </p>
        <p>
          A port that goes down raises an alert when the map knows another device behind it. The others are only in the log:
          <a href="/logs/texts" onclick={link}>add a text</a> such as “is down” to be told of all of them.
        </p>
      </div>
      {#if has('rutos') || !devices.length}
        <div class="vendor">
          <h3>Teltonika</h3>
          <p>System, Administration, Troubleshoot, Logging settings: the external server is <code>{address || 'this address'}</code>, port {r.port}, UDP.</p>
        </div>
      {/if}
      {#if has('unifi') || !devices.length}
        <div class="vendor">
          <h3>UniFi</h3>
          <p>In the settings of UniFi Network, turn on remote syslog with this address and port. Every access point, switch and gateway then sends for itself.</p>
        </div>
      {/if}
      {#if has('airos', 'uisp') || !devices.length}
        <div class="vendor">
          <h3>airMAX and other Ubiquiti</h3>
          <p>On the page of the device: Services, System log, Remote log.</p>
        </div>
      {/if}
    </div>
  </section>

  {#if r.others.length}
    <section class="card">
      <div class="card-head">
        <h2>Not kept</h2>
        <p>Messages of senders nobody knows, and traps that cannot be read. Add the device, or give it a name of its own when several share an address.</p>
      </div>
      <div class="table-wrap">
        <table class="data">
          <thead><tr><th>Address</th><th>Name</th><th>Last message</th><th class="num late">Messages</th></tr></thead>
          <tbody>
            {#each r.others as o (o.address + ' ' + (o.host ?? '') + (o.why ? ' v3' : ''))}
              <tr>
                <td class="mono">{o.address}</td>
                <td>{o.host || '—'}{#if o.several}<div class="sub">Fits several devices</div>{/if}</td>
                <td class="text">{#if o.why}{o.why}{:else}{o.text}{/if}<div class="sub">{dateTime(o.last)}</div></td>
                <td class="num late">{o.count}</td>
              </tr>
            {/each}
          </tbody>
        </table>
      </div>
    </section>
  {/if}
{/if}

{#if running}
  <JobForm {devices} {drivers} chosen={routers.map((d) => d.id)} given={{ driver: 'routeros', command }} onClose={() => (running = false)} />
{/if}

<style>
  .fields {
    display: flex;
    flex-direction: column;
    gap: 16px;
  }
  .check {
    display: flex;
    align-items: center;
    gap: 10px;
    cursor: pointer;
  }
  .check input {
    width: 16px;
    height: 16px;
    margin: 0;
    accent-color: var(--accent);
  }
  .row {
    display: flex;
    flex-wrap: wrap;
    gap: 16px;
  }
  .row label {
    display: flex;
    flex-direction: column;
    gap: 6px;
    width: 140px;
  }
  .row label.wide {
    width: min(100%, 320px);
  }
  .row label span {
    font-weight: 500;
  }
  .source {
    display: grid;
    grid-template-columns: 120px 160px minmax(0, 1fr);
    align-items: center;
    gap: 8px 16px;
  }
  .port {
    display: flex;
    align-items: center;
    gap: 8px;
  }
  .port input {
    width: 104px;
  }
  .status {
    display: flex;
    align-items: baseline;
    gap: 10px;
    color: var(--text-2);
  }
  footer {
    display: flex;
    align-items: center;
    gap: 12px;
    margin-top: 20px;
  }
  .vendor {
    display: flex;
    flex-direction: column;
    gap: 8px;
    padding-top: 16px;
    border-top: 1px solid var(--border);
  }
  .vendor h3 {
    margin: 0;
    font-size: 14px;
    font-weight: 500;
  }
  .vendor p {
    max-width: 76ch;
    color: var(--text-2);
  }
  pre {
    margin: 0;
    padding: 12px;
    overflow-x: auto;
    font: 13px/20px var(--mono);
    background: var(--bg-deep);
    border: 1px solid var(--border);
    border-radius: 8px;
  }
  .buttons {
    display: flex;
    flex-wrap: wrap;
    gap: 8px;
  }
  .mono {
    font-family: var(--mono);
    font-size: 13px;
  }
  .data td {
    height: 48px;
  }
  .data td.text {
    white-space: normal;
    overflow-wrap: anywhere;
    padding-block: 8px;
    color: var(--text-2);
  }
  .sub {
    color: var(--text-3);
    font-size: 13px;
    line-height: 16px;
  }
  .bad {
    color: var(--negative);
  }
  @media (max-width: 640px) {
    .source {
      grid-template-columns: minmax(0, 1fr) auto;
    }
    .source .status {
      grid-column: 1 / -1;
    }
    .late {
      display: none;
    }
  }
</style>
