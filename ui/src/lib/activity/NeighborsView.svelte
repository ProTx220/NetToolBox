<script lang="ts">
  // Devices next door: what the device hears over MNDP, LLDP and CDP on its ports.
  import { untrack } from 'svelte'
  import { Download } from '@lucide/svelte'
  import { api, errorText, type Neighbor } from '../api'
  import { saveCsv } from '../csv'
  import { duration, protoText } from '../format'

  let { deviceId, online, name }: { deviceId: string; online: boolean; name: string } = $props()

  const RELOAD_MS = 30_000

  let list = $state<Neighbor[] | null>(null)
  let error = $state('')
  let filter = $state('')

  const model = (n: Neighbor) => [n.platform, n.board].filter(Boolean).join(' ')
  // RouterOS names a bridge port with its bridge: "ether2,bridge".
  const port = (n: Neighbor) => n.interface.split(',')[0]
  const about = (n: Neighbor) => [n.caps, (n.protocols ?? []).map((p) => protoText[p] ?? p).join(', ')].filter(Boolean).join(' · ')
  const shown = $derived.by(() => {
    const q = filter.trim().toLowerCase()
    return (list ?? []).filter(
      (n) =>
        !q ||
        [n.identity, n.address, n.address6, n.mac, n.interface, n.remotePort, n.platform, n.board, n.description].some((v) =>
          v?.toLowerCase().includes(q),
        ),
    )
  })

  async function load() {
    try {
      list = await api.neighbors(deviceId)
      error = ''
    } catch (e) {
      error = errorText(e)
    }
  }

  function save() {
    saveCsv(
      `${name}_neighbors`,
      ['Name', 'Local port', 'Remote port', 'IPv4', 'IPv6', 'MAC address', 'Platform', 'Board', 'Version', 'Uptime, s', 'Capabilities', 'Heard over'],
      shown.map((n) => [
        n.identity,
        n.interface,
        n.remotePort,
        n.address,
        n.address6,
        n.mac,
        n.platform,
        n.board,
        n.version,
        n.uptimeSec,
        n.caps,
        (n.protocols ?? []).join(' '),
      ]),
    )
  }

  $effect(() => {
    if (!online || !deviceId) return
    untrack(load)
    const t = setInterval(load, RELOAD_MS)
    return () => clearInterval(t)
  })
</script>

<div class="toolbar">
  <input class="grow" bind:value={filter} placeholder="Name, address, port or model" aria-label="Filter neighbors" />
  <span class="muted" role="status">
    {#if list}{list.length === 1 ? '1 neighbor' : `${list.length} neighbors`}{/if}
  </span>
  <span class="spacer"></span>
  <button class="quiet" onclick={save} disabled={!shown.length}><Download size={16} strokeWidth={1.5} />CSV</button>
</div>

{#if error}<p class="bad" role="alert">{error}</p>{/if}

<div class="card list">
  {#if !list}
    <p class="muted pad">{error || !online ? 'No list yet' : 'Reading from the device'}</p>
  {:else if !list.length}
    <p class="muted pad">
      No neighbors heard. Discovery may be off on this device or on its neighbors, or limited to some interfaces.
    </p>
  {:else if !shown.length}
    <p class="muted pad">Nothing matches “{filter}”</p>
  {:else}
    <div class="table-wrap">
      <table class="data">
        <thead>
          <tr>
            <th>Neighbor</th>
            <th>Port</th>
            <th>Address</th>
            <th>MAC address</th>
            <th>Model</th>
            <th class="num">Uptime</th>
          </tr>
        </thead>
        <tbody>
          {#each shown as n, i (`${n.mac}|${n.interface}|${i}`)}
            <tr>
              <td>
                <p class:muted={!n.identity}>{n.identity || 'No name'}</p>
                {#if about(n)}<p class="sub">{about(n)}</p>{/if}
              </td>
              <td title={n.interface}>
                <p>{port(n) || '—'}</p>
                {#if n.remotePort}<p class="sub">its {n.remotePort}</p>{/if}
              </td>
              <td class="mono-cell">
                {#if n.address || n.address6}
                  {#if n.address}<p>{n.address}</p>{/if}
                  {#if n.address6}<p class="sub">{n.address6}</p>{/if}
                {:else}—{/if}
              </td>
              <td class="mono-cell">{n.mac || '—'}</td>
              <td>
                <p class:muted={!model(n)}>{model(n) || '—'}</p>
                {#if n.version}<p class="sub" title={n.description}>{n.version}</p>{/if}
              </td>
              <td class="num">{n.uptimeSec === undefined ? '—' : duration(n.uptimeSec)}</td>
            </tr>
          {/each}
        </tbody>
      </table>
    </div>
  {/if}
</div>

<style>
  .list {
    padding: 8px;
  }
  .pad {
    padding: 16px 12px;
  }
  .sub {
    color: var(--text-3);
    font-size: 13px;
    line-height: 16px;
  }
  .mono-cell {
    font-family: var(--mono);
    font-size: 13px;
  }
  .bad {
    color: var(--negative);
  }
</style>
