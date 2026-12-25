<script lang="ts">
  // Devices on the local networks: MikroTik and Ubiquiti found the way WinBox and Ubiquiti's own tool find
  // them, others by SNMP; Add opens the add form with the address and name filled in.
  import { onMount } from 'svelte'
  import { RefreshCw } from '@lucide/svelte'
  import { api, type DevicePreset, type Discovered } from './api'
  import { duration } from './format'
  import { router } from './router.svelte'

  let { onAdd, onClose }: { onAdd: (p: DevicePreset) => void; onClose: () => void } = $props()

  let dialog: HTMLDialogElement
  let found = $state<Discovered[] | null>(null)
  let busy = $state(false)
  let error = $state('')
  let failed = $state<string[]>([])

  async function search() {
    busy = true
    error = ''
    try {
      const r = await api.discover(3)
      found = r.devices
      failed = r.failed ?? []
    } catch (e) {
      error = (e as Error).message
    } finally {
      busy = false
    }
  }

  onMount(() => {
    dialog.showModal()
    search()
  })

  function add(d: Discovered) {
    dialog.close()
    onAdd({ driver: d.driver!, host: address(d), name: d.identity })
  }

  const address = (d: Discovered) => (d.ipv4 || d.from) + (d.port ? `:${d.port}` : '')

  function openKnown(id: string) {
    dialog.close()
    router.go(`/devices/${id}`)
  }

  // "7.24.5 (stable) 2026-09-29 14:21:27": the build time is noise here.
  const version = (d: Discovered) => d.version?.replace(/\s+\d{4}-\d\d-\d\d.*$/, '') ?? ''
  const model = (d: Discovered) =>
    d.vendor === 'MikroTik'
      ? [d.vendor, d.board, d.platform && d.platform !== 'MikroTik' ? d.platform : ''].filter(Boolean).join(' · ')
      : `${d.vendor} ${d.board || d.platform || ''}`.trim()
  // Why a device cannot be added by itself.
  const through = (d: Discovered) =>
    d.family === 'unifi' ? 'Add its UniFi controller' : d.family === 'edge' ? 'Add its UISP server' : 'Add its UISP or UniFi server'
</script>

<dialog bind:this={dialog} onclose={onClose} aria-labelledby="find-title">
  <header>
    <h2 id="find-title">Find devices</h2>
    <p class="muted">
      Asks the networks of the computer NetToolBox runs on for MikroTik and Ubiquiti devices, and each address
      there for SNMP. Those behind another router are not found; in Docker the container needs host networking.
    </p>
  </header>

  <div class="body">
    {#each failed as f (f)}<p class="error" role="alert">{f}</p>{/each}
    {#if error}
      <p class="error" role="alert">{error}</p>
    {:else if found === null}
      <p class="muted state">Searching…</p>
    {:else if found.length === 0}
      <p class="muted state">
        No answers. Discovery may be off on the devices (MikroTik: IP › Neighbors › Discovery settings; airOS: Services ›
        Device discovery; others: SNMP), or a firewall here may block UDP ports 5678, 10001 and 161.
      </p>
    {:else}
      <div class="table-wrap">
        <table class="data">
          <thead>
            <tr>
              <th>Device</th>
              <th class="wide">Address</th>
              <th class="num wide">Uptime</th>
              <th><span class="sr">Action</span></th>
            </tr>
          </thead>
          <tbody>
            {#each found as d (d.vendor + (d.mac ?? '') + address(d))}
              <tr>
                <td>
                  <p class="name">{d.identity || '—'}{#if d.new}<span class="fresh">Not set up</span>{/if}</p>
                  <p class="sub">{[model(d), version(d), d.ssid].filter(Boolean).join(' · ')}</p>
                  <p class="sub mono phone">{address(d)}</p>
                </td>
                <td class="wide" title={d.interface ? `Answered from its ${d.interface}` : undefined}>
                  <p class="mono">{address(d)}</p>
                  {#if d.mac}<p class="sub mono">{d.mac}</p>{/if}
                </td>
                <td class="num wide">{d.uptimeSec ? duration(d.uptimeSec) : '—'}</td>
                <td class="act">
                  {#if d.known}
                    <button type="button" class="quiet" onclick={() => openKnown(d.known!)}>In the list</button>
                  {:else if !d.driver}
                    <span class="sub">{through(d)}</span>
                  {:else}
                    <button type="button" onclick={() => add(d)}>Add</button>
                  {/if}
                </td>
              </tr>
            {/each}
          </tbody>
        </table>
      </div>
    {/if}
  </div>

  <footer>
    <button type="button" onclick={search} disabled={busy}>
      <RefreshCw size={16} strokeWidth={1.5} class={busy ? 'spin' : ''} />{busy ? 'Searching' : 'Search again'}
    </button>
    <span class="spacer"></span>
    <button type="button" class="quiet" onclick={() => dialog.close()}>Close</button>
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
    display: flex;
    flex-direction: column;
    gap: 6px;
  }
  h2 {
    font-size: 18px;
    line-height: 24px;
    font-weight: 500;
  }
  .body {
    padding: 20px 24px;
    min-height: 120px;
  }
  .state {
    padding: 24px 0;
  }
  .error {
    color: var(--negative);
  }
  .name {
    font-weight: 500;
  }
  .sub {
    color: var(--text-3);
    font-size: 12px;
    line-height: 16px;
  }
  .fresh {
    margin-left: 8px;
    color: var(--warning);
    font-size: 12px;
    font-weight: 400;
  }
  .mono {
    font-family: var(--mono);
  }
  .act {
    text-align: right;
    white-space: nowrap;
  }
  .phone {
    display: none;
  }
  @media (max-width: 640px) {
    .wide {
      display: none;
    }
    .phone {
      display: block;
    }
    td:first-child {
      white-space: normal;
    }
    td.act:has(> .sub) {
      white-space: normal;
    }
  }
  .sr {
    position: absolute;
    width: 1px;
    height: 1px;
    overflow: hidden;
    clip-path: inset(50%);
  }
  footer {
    display: flex;
    gap: 8px;
    padding: 16px 24px 24px;
    border-top: 1px solid var(--border);
  }
  .spacer {
    flex: 1;
  }
  footer :global(.spin) {
    animation: spin 900ms linear infinite;
  }
  @keyframes spin {
    to {
      transform: rotate(360deg);
    }
  }
  @media (prefers-reduced-motion: reduce) {
    footer :global(.spin) {
      animation: none;
    }
  }
</style>
