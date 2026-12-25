<script lang="ts">
  // What is known about the chosen device, neighbor or link.
  import { X } from '@lucide/svelte'
  import type { Device, Iface, MapLink, MapNode } from '../api'
  import { compare } from '../fleet/fleet.svelte'
  import { ago, bitRate, linkSpeed, protoText, stateLed, stateText } from '../format'
  import Led from '../Led.svelte'
  import { live } from '../live.svelte'
  import { me } from '../me.svelte'
  import { link as follow } from '../router.svelte'
  import type { Pick } from './Canvas.svelte'

  let {
    picked = $bindable(),
    nodes,
    links,
    devices,
    failed,
    onDraw,
    onErase,
    onHide,
    onAdd,
  }: {
    picked: Pick
    nodes: Map<string, MapNode>
    links: MapLink[]
    devices: Map<string, Device>
    failed: Record<string, string>
    onDraw: (from: string) => void
    onErase: (l: MapLink) => void
    onHide: (key: string) => void
    onAdd: (n: MapNode) => void
  } = $props()

  const node = $derived(picked && 'node' in picked ? nodes.get(picked.node) : undefined)
  const line = $derived.by(() => {
    if (!picked || !('link' in picked)) return undefined
    const id = picked.link
    return links.find((l) => l.id === id)
  })
  const device = $derived(node && devices.get(node.id))
  const snap = $derived(node && live.snapshots[node.id])
  const mine = $derived(
    node ? links.filter((l) => l.a === node.id || l.b === node.id).map((l) => (l.a === node.id ? { l, port: l.portA, other: l.b, its: l.portB } : { l, port: l.portB, other: l.a, its: l.portA })).sort((x, y) => compare(x.port ?? '', y.port ?? '') || compare(name(x.other), name(y.other))) : [],
  )
  const name = (id: string) => nodes.get(id)?.name ?? '—'
  const kindText = { wire: 'Cable', wireless: 'Radio', tunnel: 'Tunnel' }

  function port(id: string, p?: string): Iface | undefined {
    if (!p) return undefined
    return live.snapshots[id]?.interfaces?.find((i) => i.id === p || i.name === p)
  }
  // Traffic at the end that tells it: seen from the first device.
  function traffic(l: MapLink): string {
    const a = port(l.a, l.portA)
    const b = port(l.b, l.portB)
    const speed = a?.speedMbps || b?.speedMbps
    const [rx, tx] = a?.rxBps !== undefined && !a.uncounted ? [a.rxBps, a.txBps] : b && !b.uncounted ? [b.txBps, b.rxBps] : []
    return [rx !== undefined ? `↓ ${bitRate(rx)}  ↑ ${bitRate(tx)}` : '', speed ? linkSpeed(speed) : ''].filter(Boolean).join(' · ')
  }
  const known = (l: MapLink) =>
    l.guess
      ? 'Somewhere behind it: heard through it, not next to it'
      : [
          l.sources?.length ? l.sources.map((s) => protoText[s] ?? s).join(', ') : l.drawn ? 'Drawn by hand' : 'Neighbor discovery',
          l.old && l.seen ? `not heard for ${ago(l.seen).replace(/ ago$/, '')}` : '',
        ]
          .filter(Boolean)
          .join(' · ')
  const pair = (l: MapLink) => (l.a < l.b ? `${l.a}|${l.b}` : `${l.b}|${l.a}`)
  const canDraw = $derived(me.can('operator'))
  const canHide = $derived(me.can('operator') && !me.limited)
</script>

{#if node || line}
  <aside class="panel" aria-label="Details">
    <header>
      {#if node?.kind === 'device'}<Led state={stateLed(snap?.state)} label={stateText[snap?.state ?? 'unknown']} />{/if}
      <h2>{node ? node.name : `${name(line!.a)} – ${name(line!.b)}`}</h2>
      <button class="quiet close" onclick={() => (picked = null)} aria-label="Close" title="Close"><X size={16} strokeWidth={1.5} /></button>
    </header>

    {#if node}
      {#if node.kind === 'device'}
        <p class="sub">
          {[stateText[snap?.state ?? 'unknown'], snap?.facts?.model, device?.site].filter(Boolean).join(' · ')}
        </p>
        <p class="sub mono">{device?.host}</p>
        {#each live.issues(node.id) as i (i.kind + i.text)}<p class="warn">{i.text}</p>{/each}
        {#if failed[node.id]}<p class="warn">Did not tell its neighbors: {failed[node.id]}</p>{/if}
      {:else if node.kind === 'neighbor'}
        <p class="sub">{[node.platform, node.board, node.version].filter(Boolean).join(' · ') || 'Model unknown'}</p>
        {#if node.address}<p class="sub mono">{node.address}</p>{/if}
        {#if node.mac}<p class="sub mono">{node.mac}</p>{/if}
        <p class="sub">Not in the list of devices{node.caps ? ` · ${node.caps}` : ''}</p>
      {:else}
        <p class="sub">
          These hear each other on one port, and nobody stands between them who would tell: a simple switch, or a radio
          they share.
        </p>
      {/if}

      {#if mine.length}
        <ul>
          {#each mine as m (m.l.id)}
            <li>
              <button class="row" onclick={() => (picked = { node: m.other })}>
                <span class="port mono">{m.port || (node.kind === 'shared' ? m.its : '') || '—'}</span>
                <span class="who">
                  <span class="cut">{name(m.other)}</span>
                  {#if m.its && node.kind !== 'shared'}<span class="sub">its {m.its}</span>{/if}
                  {#if m.l.guess}<span class="sub">behind it</span>{/if}
                  {#if m.l.old}<span class="sub">not heard now</span>{/if}
                </span>
              </button>
            </li>
          {/each}
        </ul>
      {:else}
        <p class="sub">No links</p>
      {/if}

      <footer>
        {#if node.kind === 'device'}
          <a class="button" href="/devices/{node.id}" onclick={follow}>Open</a>
          {#if canDraw}<button onclick={() => onDraw(node.id)}>Draw a link</button>{/if}
        {:else if node.kind === 'neighbor'}
          {#if me.can('admin') && node.address}<button onclick={() => onAdd(node)}>Add to the list</button>{/if}
          {#if canHide}<button class="quiet" onclick={() => onHide(node.id)}>Hide</button>{/if}
        {/if}
      </footer>
    {:else if line}
      {@const t = traffic(line)}
      <p class="sub">{kindText[line.kind]} · {known(line)}</p>
      {#if t}<p class="mono rate">{t}</p>{/if}
      {#if line.note}<p>{line.note}</p>{/if}
      <ul>
        {#each [{ id: line.a, port: line.portA }, { id: line.b, port: line.portB }] as e (e.id)}
          <li>
            <button class="row" onclick={() => (picked = { node: e.id })}>
              <span class="port mono">{e.port || '—'}</span><span class="who"><span class="cut">{name(e.id)}</span></span>
            </button>
          </li>
        {/each}
      </ul>
      <footer>
        {#if line.drawn && canDraw}<button onclick={() => onErase(line)}>Remove the drawn link</button>{/if}
        {#if !(line.drawn && !line.sources?.length) && canHide}<button class="quiet" onclick={() => onHide(pair(line))}>Hide</button>{/if}
      </footer>
    {/if}
  </aside>
{/if}

<style>
  .panel {
    position: absolute;
    top: 12px;
    right: 12px;
    width: 320px;
    max-height: calc(100% - 24px);
    overflow: auto;
    padding: 16px;
    display: flex;
    flex-direction: column;
    gap: 4px;
    background: var(--surface);
    border: 1px solid var(--border-strong);
    border-radius: var(--r-card);
    box-shadow: 0 8px 24px rgb(0 0 0 / 0.2);
  }
  header {
    display: flex;
    align-items: center;
    gap: 10px;
  }
  h2 {
    flex: 1;
    min-width: 0;
    font-size: 16px;
    line-height: 24px;
    font-weight: 500;
    overflow-wrap: anywhere;
  }
  .close {
    width: 32px;
    height: 32px;
    padding: 0;
    justify-content: center;
    margin: -4px -8px -4px 0;
  }
  .sub {
    color: var(--text-3);
    font-size: 13px;
    line-height: 18px;
    overflow-wrap: anywhere;
  }
  .sub.mono {
    font-size: 12px;
  }
  .rate {
    font-size: 13px;
    white-space: pre-wrap;
  }
  .warn {
    color: var(--warning);
    font-size: 13px;
    line-height: 18px;
  }
  ul {
    list-style: none;
    margin: 8px -8px 0;
    padding: 0;
    max-height: 320px;
    overflow: auto;
  }
  .row {
    width: 100%;
    height: auto;
    min-height: 36px;
    padding: 6px 8px;
    gap: 12px;
    justify-content: flex-start;
    text-align: start;
    font-weight: 400;
    background: none;
    border-color: transparent;
    border-radius: 6px;
  }
  .row:hover {
    background: var(--raised);
  }
  .port {
    flex: 0 0 88px;
    font-size: 12px;
    color: var(--text-2);
    overflow-wrap: anywhere;
  }
  .who {
    flex: 1;
    min-width: 0;
    display: flex;
    flex-direction: column;
  }
  .cut {
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  footer {
    display: flex;
    flex-wrap: wrap;
    gap: 8px;
    margin-top: 12px;
  }
  footer a.button {
    height: 32px;
    padding: 0 12px;
    font-weight: inherit;
    border-color: var(--border);
  }
  footer:empty {
    display: none;
  }
  @media (max-width: 720px) {
    .panel {
      top: auto;
      left: 8px;
      right: 8px;
      bottom: 8px;
      width: auto;
      max-height: 60%;
    }
  }
</style>
