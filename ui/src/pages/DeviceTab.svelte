<script lang="ts">
  // One page of a device: the body of a tab, or of a floating window.
  import { api, errorText, type Device, type Iface, type Modem, type Snapshot } from '../lib/api'
  import {
    ago,
    bitRate,
    bytes,
    dateTime,
    duration,
    linkSpeed,
    num,
    qualityText,
    rateUnit,
    rsrpQuality,
    rsrqQuality,
    rssiQuality,
    sinrQuality,
    stateLed,
    stateText,
    type Quality,
  } from '../lib/format'
  import Led from '../lib/Led.svelte'
  import LiveChart from '../lib/LiveChart.svelte'
  import { stands, summary, type ServiceStand } from '../lib/exposure/exposure'
  import { standings, type Stand } from '../lib/vulns/vulns'
  import ClientsView from '../lib/activity/ClientsView.svelte'
  import LogView from '../lib/activity/LogView.svelte'
  import MessagesView from '../lib/activity/MessagesView.svelte'
  import NeighborsView from '../lib/activity/NeighborsView.svelte'
  import { own, show } from '../lib/fleet/own.svelte'
  import PortPower from '../lib/controller/PortPower.svelte'
  import ManagedView from '../lib/controller/ManagedView.svelte'
  import MaintenanceView from '../lib/maintenance/MaintenanceView.svelte'
  import SettingsView from '../lib/settings/SettingsView.svelte'
  import SnapshotsView from '../lib/snapshots/SnapshotsView.svelte'
  import ConfigView from '../lib/configs/ConfigView.svelte'
  import ToolsView from '../lib/tools/ToolsView.svelte'
  import UsageView from '../lib/usage/UsageView.svelte'
  import HistoryView from '../lib/trends/HistoryView.svelte'
  import PackagesView from '../lib/packages/PackagesView.svelte'
  import TerminalView from '../lib/terminal/TerminalView.svelte'
  import { live } from '../lib/live.svelte'
  import { me } from '../lib/me.svelte'
  import { link, router } from '../lib/router.svelte'

  let {
    tab,
    id,
    rest,
    device,
    snap,
    caps,
    online,
    children = [],
    restoreNote = '',
    onAdopted,
    picked = $bindable(),
  }: {
    tab: string
    id: string
    rest: string[]
    device: Device
    snap: Snapshot | undefined
    caps: string[]
    online: boolean
    children?: Device[] // behind this controller
    restoreNote?: string // how a backup is put back, when not from here
    onAdopted: (list: Device[]) => void
    picked: string | null
  } = $props()

  const hist = $derived(live.history[id] ?? {})
  const facts = $derived(snap?.facts)
  const h = $derived(snap?.health)

  // What is known against its firmware; asked again when that changes.
  const firmware = $derived(facts?.firmware)
  let known = $state<Stand | undefined>()
  $effect(() => {
    if (tab !== 'overview' || !firmware) return
    api.vulnerabilities(id).then(
      (o) => (known = standings(o, [device]).find((s) => s.set)),
      () => (known = undefined),
    )
  })
  let services = $state<ServiceStand | undefined>()
  $effect(() => {
    if (tab !== 'overview' || !caps.includes('access')) return
    api.exposure(id).then(
      (o) => (services = stands(o, [device]).find((s) => s.row.at)),
      () => (services = undefined),
    )
  })
  const modems = $derived(snap?.modems ?? [])
  const ifaces = $derived(snap?.interfaces ?? [])
  const mainModem = $derived(modems.find((m) => m.rsrp !== undefined) ?? modems[0])

  // Interfaces: the chart follows the busiest interface until one is picked.
  const busiest = $derived(
    [...ifaces].sort((a, b) => (b.rxBps ?? 0) + (b.txBps ?? 0) - (a.rxBps ?? 0) - (a.txBps ?? 0))[0]?.id,
  )
  const selected = $derived(picked ?? busiest)
  const rx = $derived(hist[`rx:${selected}`] ?? [])
  const tx = $derived(hist[`tx:${selected}`] ?? [])
  const rate = $derived(rateUnit(Math.max(1, ...rx.map((p) => p.v), ...tx.map((p) => p.v))))

  function quality(q: Quality | undefined): 'on' | 'warn' | 'fault' | 'off' {
    return q === 'excellent' || q === 'good' ? 'on' : q === 'fair' ? 'warn' : q === 'poor' ? 'fault' : 'off'
  }

  // Behind a controller: those not online first.
  const behind = $derived(
    children
      .map((d) => ({ d, s: live.snapshots[d.id] ?? d.snapshot }))
      .sort((a, b) => +(a.s.state === 'online') - +(b.s.state === 'online') || a.d.name.localeCompare(b.d.name, undefined, { numeric: true })),
  )
  const up = $derived(behind.filter((x) => x.s.state === 'online').length)
  const controller = $derived(caps.includes('managed'))

  const link2 = (i: Iface) =>
    [i.speedMbps ? linkSpeed(i.speedMbps) : '', i.poeMode === 'off' ? 'PoE off' : i.poeWatts ? `PoE ${num(i.poeWatts, 1, 'W')}` : ''].filter(Boolean).join(' · ')

  const addressed = $derived(ifaces.some((i) => i.addrs?.length)) // the ports of a switch have none
  // Ports whose power can be switched
  const poe = $derived(me.can('operator') && caps.includes('poe') && ifaces.some((i) => i.poeMode))
  let portError = $state('')

  // Wi-Fi has channels and an experience; a link over a distance has a signal, a capacity and a length.
  const radios = $derived(snap?.radios ?? [])
  const wifi = $derived(radios.some((r) => r.channel !== undefined || r.busyPct !== undefined || r.satisfaction !== undefined))
  const ccq = $derived(radios.some((r) => r.qualityPct !== undefined)) // airOS 6
  const beam = $derived(radios.find((r) => r.signalDbm !== undefined))
  const far = (m: number) => (m < 1000 ? `${Math.round(m)} m` : `${num(m / 1000, 1)} km`)

  const tip = (m: Modem) => [m.operator, m.network, m.band].filter(Boolean).join(' · ')
</script>

{#if tab === 'overview'}
  <section class="stats" aria-label="Health">
    <div class="card stat">
      {#if controller && h && !h.uptimeSec && facts?.firmware}
        <!-- UISP does not say how long it has been running -->
        <p class="label">Version</p>
        <p class="figure">{facts.firmware}</p>
      {:else}
        <p class="label">Uptime</p>
        <p class="figure">{h?.uptimeSec ? duration(h.uptimeSec) : '—'}</p>
      {/if}
      <p class="note">{snap?.checkedAt && h ? `checked ${ago(snap.checkedAt)}` : 'waiting for the first answer'}</p>
    </div>
    {#if controller}
      <div class="card stat">
        <p class="label">Devices</p>
        <p class="figure">{behind.length ? `${up} of ${behind.length}` : '—'}</p>
        <p class="note">{behind.length ? 'online' : 'none in the list yet'}</p>
      </div>
    {:else if h?.load1 === undefined && h?.cpuPct !== undefined}
      <!-- RouterOS reports how busy the processor is, not a load average -->
      <div class="card stat">
        <p class="label">CPU</p>
        <p class="figure">{num(h.cpuPct, 0, '%')}</p>
        <p class="note">
          {[facts?.cpuCount ? `${facts.cpuCount} cores` : 'in use', h.tempC !== undefined ? num(h.tempC, 0, '°C') : '']
            .filter(Boolean)
            .join(' · ')}
        </p>
      </div>
    {:else}
      <div class="card stat">
        <p class="label">Load</p>
        <p class="figure">{num(h?.load1, 2)}</p>
        <p class="note">
          {h?.load5 !== undefined ? `5 min ${num(h.load5, 2)} · 15 min ${num(h.load15, 2)}` : '1 minute average'}
          {facts?.cpuCount ? ` · ${facts.cpuCount} CPU` : ''}
        </p>
      </div>
    {/if}
    {#if !controller}<div class="card stat">
      <p class="label">Memory</p>
      <p class="figure">{num(h?.memPct, 0, '%')}</p>
      <p class="note">
        {h?.memUsedMB !== undefined && h?.memTotalMB !== undefined
          ? `${num(h.memUsedMB)} of ${num(h.memTotalMB)} MB`
          : 'in use'}
      </p>
    </div>{/if}
    {#if snap?.clients !== undefined}
      <div class="card stat">
        <p class="label">Clients</p>
        <p class="figure">{snap.clients}</p>
        <p class="note">connected now</p>
      </div>
    {:else if mainModem}
      <div class="card stat">
        <p class="label">Mobile signal</p>
        <p class="figure">{mainModem.rsrp !== undefined ? `${mainModem.rsrp} dBm` : '—'}</p>
        <p class="note">
          {mainModem.rsrp !== undefined ? qualityText[rsrpQuality(mainModem.rsrp)!] : ''}{tip(mainModem) ? ` · ${tip(mainModem)}` : ''}
        </p>
      </div>
    {:else if beam}
      <div class="card stat">
        <p class="label">Signal</p>
        <p class="figure">{num(beam.signalDbm, 0, 'dBm')}</p>
        <p class="note">{beam.distanceM !== undefined ? `over ${far(beam.distanceM)}` : 'from the other end'}</p>
      </div>
    {:else if !device.parent} <!-- otherwise it is the controller that answers -->
      <div class="card stat">
        <p class="label">Latency</p>
        <p class="figure">{snap?.latencyMs !== undefined ? `${snap.latencyMs} ms` : '—'}</p>
        <p class="note">API answer time</p>
      </div>
    {/if}
  </section>

  <section class="split">
    {#if controller}
    <div class="card">
      <div class="card-head">
        <h2>Devices</h2>
        <p>Behind this controller, in your list</p>
      </div>
      {#if behind.length}
        <ul class="behind">
          {#each behind.slice(0, 12) as { d, s } (d.id)}
            <li>
              <a href={`/devices/${d.id}`} onclick={link}>
                <Led state={stateLed(s.state)} label={stateText[s.state]} />
                <span class="name">{d.name}</span>
                <span class="muted">{s.facts?.model ?? ''}</span>
                <span class="muted end">{s.state === 'online' ? (s.health?.uptimeSec ? duration(s.health.uptimeSec) : '') : stateText[s.state]}</span>
              </a>
            </li>
          {/each}
        </ul>
        {#if behind.length > 12}<p class="muted more">and {behind.length - 12} more in the device list</p>{/if}
      {:else}
        <p class="muted">None of its devices are in the list yet.</p>
        {#if me.can('admin')}<a class="button choose" href={`/devices/${id}/managed`} onclick={link}>Choose devices</a>{/if}
      {/if}
    </div>
    {:else}
    <div class="stack">
    {#if snap?.radios?.length}
    <div class="card">
      <div class="card-head">
        <h2>{wifi ? 'Radios' : 'Radio link'}</h2>
        <p>{wifi ? 'Channels and who is on them' : 'Signal and what the link can carry'}</p>
      </div>
      <div class="table-wrap flush">
        <table class="data">
          <thead>
            <tr>
              <th>Band</th>
              <th>{wifi ? 'Channel' : 'Frequency'}</th>
              {#if wifi || snap.clients !== undefined}<th class="num">Clients</th>{/if}
              {#if wifi}
                <th class="num">Channel busy</th>
                <th class="num">Experience</th>
              {:else}
                {#if beam}<th class="num">Signal</th>{/if}
                {#if ccq}<th class="num" title="How much gets through without repeating (CCQ)">Quality</th>{/if}
                <th class="num">{radios.some((r) => r.rates) ? 'Rate' : 'Capacity'} down / up</th>
              {/if}
              <th class="num">Power</th>
            </tr>
          </thead>
          <tbody>
            {#each snap.radios as r (r.id)}
              <tr>
                <td>{r.band}</td>
                <td>{r.channel || (r.frequencyMHz ? `${r.frequencyMHz} MHz` : '—')}{#if r.widthMHz}<span class="muted">, {r.widthMHz} MHz wide</span>{/if}</td>
                {#if wifi || snap.clients !== undefined}<td class="num">{r.clients}</td>{/if}
                {#if wifi}
                  <td class="num">{num(r.busyPct, 0, '%')}</td>
                  <td class="num">{num(r.satisfaction, 0, '%')}</td>
                {:else}
                  {#if beam}<td class="num">{num(r.signalDbm, 0, 'dBm')}</td>{/if}
                  {#if ccq}<td class="num">{num(r.qualityPct, 0, '%')}</td>{/if}
                  <td class="num">{num(r.downMbps, 0)} / {num(r.upMbps, 0, 'Mbps')}</td>
                {/if}
                <td class="num">{num(r.txPowerDbm, 0, 'dBm')}</td>
              </tr>
            {/each}
          </tbody>
        </table>
      </div>
    </div>
    {/if}
    <div class="card">
      <div class="card-head">
        <h2>{radios.length && wifi ? 'Uplink and networks' : 'Ports'}</h2>
        <p>Link state and traffic right now</p>
      </div>
      {#if ifaces.length}
        <div class="ports">
          {#each ifaces as i (i.id)}
            <a class="port" href={`/devices/${id}/interfaces`} onclick={(e) => { picked = i.id; link(e) }}>
              <span class="port-top">
                <Led state={i.up ? 'on' : 'off'} label={i.up ? 'up' : 'down'} />
                <span class="port-name">{i.id}</span>
              </span>
              <span class="port-meta">{[i.type, i.name !== i.id ? i.name : ''].filter(Boolean).join(' · ')}{#if link2(i)}<br />{link2(i)}{/if}</span>
              {#if !i.uncounted}
                <span class="port-rate mono">↓ {bitRate(i.rxBps)}</span>
                <span class="port-rate mono">↑ {bitRate(i.txBps)}</span>
              {/if}
            </a>
          {/each}
        </div>
      {:else}
        <p class="muted">No interfaces reported yet</p>
      {/if}
    </div>
    </div>
    {/if}

    <div class="card">
      <div class="card-head">
        <h2>Device</h2>
        <p>{facts?.vendor ?? 'Details from the device'}</p>
      </div>
      <dl class="facts">
        <div><dt>Model</dt><dd>{facts?.model ?? '—'}</dd></div>
        <div><dt>Firmware</dt><dd class="mono">{facts?.firmware ?? '—'}</dd></div>
        {#if known}
          <div>
            <dt>Vulnerabilities</dt>
            <dd>
              <a href="/updates/vulnerabilities/{id}" onclick={link}
                >{known.found.length ? `${known.found.length} known${known.attacked ? `, ${known.attacked} used in attacks` : ''}` : 'None known'}</a
              >
            </dd>
          </div>
        {/if}
        {#if services}
          <div><dt>Open services</dt><dd><a href="/updates/services/{id}" onclick={link}>{summary(services)}</a></dd></div>
        {/if}
        <div><dt>Serial</dt><dd class="mono">{facts?.serial ?? '—'}</dd></div>
        <div><dt>MAC</dt><dd class="mono">{facts?.mac ?? '—'}</dd></div>
        {#if facts?.hostname}<div><dt>Host name</dt><dd>{facts.hostname}</dd></div>{/if}
        {#if facts?.kernel}<div><dt>Kernel</dt><dd class="mono">{facts.kernel}</dd></div>{/if}
        {#each Object.entries(facts?.extra ?? {}).sort() as [k, v] (k)}
          <div class:long={v.length > 40}><dt>{k}</dt><dd>{v}</dd></div>
        {/each}
        {#if device.site}<div><dt>Site</dt><dd>{device.site}</dd></div>{/if}
        {#if device.group}<div><dt>Group</dt><dd>{device.group}</dd></div>{/if}
        {#if device.tags?.length}<div><dt>Tags</dt><dd>{device.tags.join(', ')}</dd></div>{/if}
        {#if device.note}<div><dt>Note</dt><dd title={device.note}>{device.note}</dd></div>{/if}
        {#each own.list.filter((f) => device.fields?.[f.id]) as f (f.id)}
          {@const v = device.fields![f.id]}
          <div class:long={v.length > 40}>
            <dt>{f.name}</dt>
            <dd title={v}>{#if f.type === 'link'}<a href={v} target="_blank" rel="noreferrer noopener">{show(f, v)}</a>{:else}{show(f, v)}{/if}</dd>
          </div>
        {/each}
        <div><dt>Added</dt><dd>{dateTime(device.createdAt)}</dd></div>
      </dl>
    </div>
  </section>
{:else if tab === 'interfaces'}
  <div class="card">
    <div class="card-head">
      <h2>Traffic · {selected ?? '—'}</h2>
      <p>{rate.unit}, measured every few seconds while this page is open</p>
    </div>
    {#if rx.length > 1}
      <LiveChart
        series={[
          { label: 'Received', points: rx, lead: true },
          { label: 'Sent', points: tx },
        ]}
        format={(v) => bitRate(v)}
        axisFormat={(v) => (v / rate.div).toFixed(v / rate.div >= 10 || v === 0 ? 0 : 1)}
      />
    {:else}
      <div class="wait muted">Measuring: rates need two answers in a row</div>
    {/if}
  </div>

  {#if portError}<p class="bad" role="alert">{portError}</p>{/if}
  <div class="card list">
    <div class="table-wrap">
      <table class="data">
        <thead>
          <tr>
            <th>Interface</th>
            <th>Type</th>
            {#if addressed}<th>Addresses</th>{/if}
            <th class="num">Receiving</th>
            <th class="num">Sending</th>
            <th class="num">Received</th>
            <th class="num">Sent</th>
            {#if poe}<th><span class="sr">Actions</span></th>{/if}
          </tr>
        </thead>
        <tbody>
          {#each ifaces as i (i.id)}
            <tr
              class="click"
              class:selected={i.id === selected}
              tabindex="0"
              onclick={() => (picked = i.id)}
              onkeydown={(e) => e.key === 'Enter' && e.target === e.currentTarget && (picked = i.id)}
            >
              <td>
                <span class="iface"><Led state={i.up ? 'on' : 'off'} label={i.up ? 'up' : 'down'} />{i.id}
                  <span class="muted small">{i.name !== i.id ? i.name : ''}</span></span>
              </td>
              <td>{[i.type, i.proto, link2(i)].filter(Boolean).join(' · ') || '—'}</td>
              {#if addressed}<td class="mono-cell">{i.addrs?.join(', ') || '—'}</td>{/if}
              <td class="num">{i.uncounted ? '—' : bitRate(i.rxBps)}</td>
              <td class="num">{i.uncounted ? '—' : bitRate(i.txBps)}</td>
              <td class="num">{i.uncounted ? '—' : bytes(i.rxBytes)}</td>
              <td class="num">{i.uncounted ? '—' : bytes(i.txBytes)}</td>
              {#if poe}
                <td class="act" onclick={(e) => e.stopPropagation()}>
                  {#if i.poeMode}<PortPower deviceId={id} name={device.name} port={i} {online} onError={(e) => (portError = e ? errorText(e) : '')} />{/if}
                </td>
              {/if}
            </tr>
          {/each}
        </tbody>
      </table>
    </div>
  </div>
{:else if tab === 'clients'}
  <ClientsView deviceId={id} {online} name={device.name} canPing={me.can('operator') && caps.includes('diagnostics')}
    canScan={me.can('operator') && caps.includes('scan')} canWake={me.can('operator') && caps.includes('wake')}
    canControl={me.can('operator') && caps.includes('clients-control')} />
{:else if tab === 'managed'}
  <ManagedView {device} {online} {onAdopted} />
{:else if tab === 'neighbors'}
  <NeighborsView deviceId={id} {online} name={device.name} />
{:else if tab === 'messages'}
  <MessagesView deviceId={id} {online} {modems} />
{:else if tab === 'log'}
  <!-- The controller keeps the log of its devices: it can be read, and tells most, while one of them is away -->
  <LogView deviceId={id} online={online || (!!device.parent && snap?.state === 'offline')} name={device.name} />
{:else if tab === 'history'}
  <HistoryView deviceId={id} name={device.name} />
{:else if tab === 'usage'}
  <UsageView deviceId={id} {online} name={device.name} />
{:else if tab === 'tools'}
  <ToolsView deviceId={id} {online} {caps} name={device.name} pick={rest[0]} />
{:else if tab === 'terminal'}
  <TerminalView deviceId={id} {online} />
{:else if tab === 'packages'}
  <PackagesView deviceId={id} {online} name={device.name} canUpload={caps.includes('packages-file')} />
{:else if tab === 'maintenance'}
  <MaintenanceView deviceId={id} {caps} {online} {restoreNote} name={device.name} />
{:else if tab === 'snapshots'}
  <SnapshotsView deviceId={id} canUndo={caps.includes('undo')} {online} name={device.name} />
{:else if tab === 'config'}
  <ConfigView deviceId={id} {online} name={device.name} />
{:else if tab === 'settings'}
  <SettingsView
    version={facts?.firmware ?? ''}
    deviceId={id}
    menu={rest}
    canUndo={caps.includes('undo')}
    onNavigate={(m) => router.go(`/devices/${id}/settings/${m.map(encodeURIComponent).join('/')}`)}
  />
{:else if tab === 'mobile'}
  {#each modems as m (m.id)}
    {@const sig = [
      { label: 'RSRP', v: m.rsrp, unit: 'dBm', q: rsrpQuality(m.rsrp) },
      { label: 'RSRQ', v: m.rsrq, unit: 'dB', q: rsrqQuality(m.rsrq) },
      { label: 'SINR', v: m.sinr, unit: 'dB', q: sinrQuality(m.sinr) },
      { label: 'RSSI', v: m.rssi, unit: 'dBm', q: rssiQuality(m.rssi) },
    ]}
    <section class="stats" aria-label="Signal of {m.name ?? m.id}">
      {#each sig as s (s.label)}
        <div class="card stat">
          <p class="label">{s.label}</p>
          <p class="figure">{s.v !== undefined ? `${s.v} ${s.unit}` : '—'}</p>
          <p class="note quality"><Led state={quality(s.q)} />{s.q ? qualityText[s.q] : 'not reported'}</p>
        </div>
      {/each}
    </section>

    <section class="split">
      <div class="card">
        <div class="card-head">
          <h2>Signal · RSRP</h2>
          <p>dBm; higher is better</p>
        </div>
        {#if (hist[`rsrp:${m.id}`] ?? []).length > 1}
          <LiveChart
            series={[{ label: 'RSRP', points: hist[`rsrp:${m.id}`], lead: true }]}
            domain={[-120, -60]}
            format={(v) => `${v.toFixed(0)} dBm`}
            axisFormat={(v) => v.toFixed(0)}
          />
        {:else}
          <div class="wait muted">Collecting signal history</div>
        {/if}
      </div>
      <div class="card">
        <div class="card-head">
          <h2>{m.name ?? 'Modem'}</h2>
          <p class="state"><Led state={m.state?.toLowerCase().startsWith('connected') ? 'on' : 'warn'} />{m.state ?? '—'}</p>
        </div>
        <dl class="facts">
          <div><dt>Operator</dt><dd>{m.operator ?? '—'}</dd></div>
          <div><dt>Network</dt><dd>{m.network ?? '—'}</dd></div>
          <div><dt>Band</dt><dd>{m.band ?? '—'}</dd></div>
          <div><dt>Cell</dt><dd class="mono">{m.cellId ?? '—'}</dd></div>
          <div><dt>SIM</dt><dd>{m.sim ? `SIM ${m.sim}` : ''}{m.simState ? ` · ${m.simState}` : ''}</dd></div>
          <div><dt>Modem</dt><dd>{m.model ?? '—'}</dd></div>
          <div><dt>IMEI</dt><dd class="mono">{m.imei ?? '—'}</dd></div>
          <div><dt>ICCID</dt><dd class="mono">{m.iccid ?? '—'}</dd></div>
          {#if m.tempC !== undefined}<div><dt>Temperature</dt><dd>{num(m.tempC, 1, '°C')}</dd></div>{/if}
        </dl>
      </div>
    </section>
  {/each}
{/if}

<style>
  .bad {
    color: var(--negative);
  }
  .act {
    text-align: right;
    white-space: nowrap;
  }
  .sr {
    position: absolute;
    width: 1px;
    height: 1px;
    overflow: hidden;
    clip: rect(0 0 0 0);
  }
  .state {
    display: inline-flex;
    align-items: center;
    gap: 8px;
    color: var(--text-2);
    white-space: nowrap;
  }
  .small {
    font-size: 13px;
  }
  .split {
    display: grid;
    grid-template-columns: minmax(0, 2fr) minmax(300px, 1fr);
    gap: 16px;
    align-items: start;
  }
  .flush { /* the words of the table in line with the title */
    margin: 0 -12px;
  }
  .stack {
    display: flex;
    flex-direction: column;
    gap: 16px;
    min-width: 0;
  }
  .behind {
    list-style: none;
    margin: 0 -12px;
    padding: 0;
  }
  .behind a {
    display: flex;
    align-items: center;
    gap: 12px;
    padding: 10px 12px;
    border-radius: var(--r-control);
    color: var(--text);
    text-decoration: none;
  }
  .behind a:hover {
    background: var(--raised);
  }
  .behind .name {
    font-weight: 500;
  }
  .behind .end {
    margin-left: auto;
    white-space: nowrap;
  }
  .more {
    margin-top: 8px;
  }
  .choose {
    margin-top: 12px;
    width: fit-content;
  }
  .ports {
    display: grid;
    grid-template-columns: repeat(auto-fill, minmax(168px, 1fr));
    gap: 8px;
  }
  .port {
    display: flex;
    flex-direction: column;
    gap: 4px;
    padding: 12px;
    border-radius: var(--r-control);
    background: var(--raised);
    border: 1px solid var(--border);
    color: var(--text);
    text-decoration: none;
    transition: border-color var(--fast) var(--ease);
  }
  .port:hover {
    border-color: var(--border-strong);
  }
  .port-top {
    display: flex;
    align-items: center;
    gap: 8px;
    font-weight: 500;
  }
  .port-meta {
    color: var(--text-3);
    font-size: 13px;
    margin-bottom: 4px;
  }
  .port-rate {
    color: var(--text-2);
  }
  .list {
    padding: 8px;
  }
  .iface {
    display: inline-flex;
    align-items: center;
    gap: 10px;
    font-weight: 500;
  }
  .iface .small {
    font-weight: 400;
  }
  .mono-cell {
    font-family: var(--mono);
    font-size: 13px;
    color: var(--text-2);
  }
  .wait {
    height: 280px;
    display: grid;
    place-items: center;
  }
  .quality {
    display: flex;
    align-items: center;
    gap: 8px;
  }
  @media (max-width: 1100px) {
    .split {
      grid-template-columns: minmax(0, 1fr);
    }
  }
  /* In a window it is the window's width that counts. */
  @container (max-width: 760px) {
    .split {
      grid-template-columns: minmax(0, 1fr);
    }
  }
</style>
