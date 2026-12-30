<script lang="ts">
  // What stands at the chosen point, or goes between two of them.
  import { X } from '@lucide/svelte'
  import type { Device, MapLink, MapNode } from '../api'
  import { compare, fleet } from '../fleet/fleet.svelte'
  import { bitRate, stateText } from '../format'
  import Led from '../Led.svelte'
  import { live } from '../live.svelte'
  import { kindText, moodOf } from '../map/mood'
  import { me } from '../me.svelte'
  import { link as follow, router } from '../router.svelte'
  import { lengthText, metres, placeText, type Stand } from './geo'
  import type { Pick } from './GeoMap.svelte'

  let {
    picked = $bindable(),
    stands,
    names,
    ledOf,
    onMove,
    onRemove,
  }: {
    picked: Pick
    stands: Map<string, Stand>
    names: Map<string, MapNode>
    ledOf: (d: Device) => 'on' | 'warn' | 'fault' | 'off'
    onMove: (s: Stand) => void
    onRemove: (s: Stand) => void
  } = $props()

  const list = $derived(picked && 'stands' in picked ? picked.stands.flatMap((k) => stands.get(k) ?? []) : [])
  const one = $derived(list.length === 1 ? list[0] : undefined)
  const links = $derived(picked && 'links' in picked ? picked.links : [])
  const ends = $derived(picked && 'line' in picked ? picked.line.map((keys) => keys.flatMap((k) => stands.get(k) ?? [])) : [])
  const title = (l: Stand[]) => (l.length > 1 ? `${l[0].name} and ${l.length - 1} more` : (l[0]?.name ?? '—'))

  const RANK = { fault: 0, warn: 1, on: 2, off: 3 }
  const sorted = (l: Device[]) => l.toSorted((a, b) => RANK[ledOf(a)] - RANK[ledOf(b)] || compare(a.group ?? '', b.group ?? '') || compare(a.name, b.name))
  const about = (d: Device) => (live.snapshots[d.id]?.state === 'online' ? live.issues(d.id).map((i) => i.text).join(', ') : stateText[live.snapshots[d.id]?.state ?? 'unknown'])
  const count = (n: number) => (n === 1 ? '1 device' : `${n} devices`)
  const down = (l: Device[]) => l.filter((d) => ledOf(d) === 'fault').length

  function inList(site: string) {
    fleet.clear()
    fleet.site = site
    router.go('/devices')
  }
  function inLinks(site: string) {
    localStorage.setItem('ntb.map.site', site)
    router.go('/map')
  }
  const name = (id: string) => names.get(id)?.name ?? '—'
  const moodText = { ok: '', old: 'Not heard any more', busy: 'Loaded over 80%', down: 'A device at its end does not answer' }
  function traffic(l: MapLink): string {
    const port = (id: string, p?: string) => (p ? live.snapshots[id]?.interfaces?.find((i) => i.id === p || i.name === p) : undefined)
    const [a, b] = [port(l.a, l.portA), port(l.b, l.portB)]
    const [rx, tx] = a?.rxBps !== undefined && !a.uncounted ? [a.rxBps, a.txBps] : b && !b.uncounted ? [b.txBps, b.rxBps] : []
    return rx !== undefined ? `↓ ${bitRate(rx)}  ↑ ${bitRate(tx)}` : ''
  }
</script>

{#snippet head(text: string)}
  <header>
    <h2>{text}</h2>
    <button class="quiet close" onclick={() => (picked = null)} aria-label="Close" title="Close"><X size={16} strokeWidth={1.5} /></button>
  </header>
{/snippet}

{#if one}
  <aside class="panel" aria-label="Details">
    {@render head(one.name)}
    <p class="sub">
      {one.device ? [one.device.site, 'has a place of its own'].filter(Boolean).join(' · ') : count(one.devices.length)}{!one.device && down(one.devices)
        ? ` · ${down(one.devices)} not answering`
        : ''}
    </p>
    <p class="sub mono">{placeText(one.place)}</p>
    {#if one.devices.length}
      <ul>
        {#each sorted(one.devices) as d (d.id)}
          <li>
            <a class="row" href="/devices/{d.id}" onclick={follow}>
              <Led state={ledOf(d)} label={stateText[live.snapshots[d.id]?.state ?? 'unknown']} />
              <span class="who">
                <span class="cut">{d.name}</span>
                {#if about(d)}<span class="sub">{about(d)}</span>{:else if d.group && !one.device}<span class="sub">{d.group}</span>{/if}
              </span>
            </a>
          </li>
        {/each}
      </ul>
    {:else}
      <p class="sub">All its devices have places of their own</p>
    {/if}
    <footer>
      {#if one.site}
        <button onclick={() => inList(one.site!)}>Show in the list</button>
        <button onclick={() => inLinks(one.site!)}>Its links</button>
      {/if}
      {#if me.can('admin')}
        <button onclick={() => onMove(one)}>Move</button>
        <button class="quiet" onclick={() => onRemove(one)}>{one.device?.site ? 'Back to its site' : 'Take off the map'}</button>
      {/if}
    </footer>
  </aside>
{:else if list.length}
  <aside class="panel" aria-label="Details">
    {@render head(`${list.length} at one place`)}
    <ul>
      {#each list as s (s.key)}
        <li>
          <button class="row" onclick={() => (picked = { stands: [s.key] })}>
            <span class="who">
              <span class="cut">{s.name}</span>
              <span class="sub">{s.device ? 'Device' : count(s.devices.length)}{down(s.devices) ? ` · ${s.device ? '' : `${down(s.devices)} `}not answering` : ''}</span>
            </span>
          </button>
        </li>
      {/each}
    </ul>
  </aside>
{:else if links.length}
  <aside class="panel" aria-label="Details">
    {@render head(ends.map(title).join(' – '))}
    {#if ends.every((e) => e.length === 1)}<p class="sub">{lengthText(metres(ends[0][0].place, ends[1][0].place))} apart</p>{/if}
    <ul>
      {#each links as l (l.id)}
        {@const mood = moodText[moodOf(l)]}
        {@const t = traffic(l)}
        <li class="link">
          <span class="ends"><a href="/devices/{l.a}" onclick={follow}>{name(l.a)}</a> – <a href="/devices/{l.b}" onclick={follow}>{name(l.b)}</a></span>
          <span class="sub">{[l.guess ? 'Somewhere behind it' : kindText[l.kind], l.note].filter(Boolean).join(' · ')}</span>
          {#if t}<span class="sub mono">{t}</span>{/if}
          {#if mood}<span class="warn">{mood}</span>{/if}
        </li>
      {/each}
    </ul>
  </aside>
{/if}

<style>
  .panel {
    position: absolute;
    top: 12px;
    right: 12px;
    width: 336px;
    max-height: calc(100% - 48px); /* the authors of the map stay in sight below */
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
    font-weight: 400;
    overflow-wrap: anywhere;
  }
  .sub.mono {
    font-size: 12px;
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
    max-height: 340px;
    overflow: auto;
    flex: none;
  }
  .row {
    display: flex;
    align-items: baseline;
    width: 100%;
    height: auto;
    min-height: 36px;
    padding: 8px;
    gap: 10px;
    text-align: start;
    color: var(--text);
    text-decoration: none;
    font-weight: 400;
    white-space: normal;
    background: none;
    border-color: transparent;
    border-radius: 6px;
  }
  .row:hover {
    background: var(--raised);
  }
  .row:focus-visible {
    outline-offset: -2px;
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
  .link {
    display: flex;
    flex-direction: column;
    padding: 8px;
  }
  .ends {
    overflow-wrap: anywhere;
  }
  footer {
    display: flex;
    flex-wrap: wrap;
    gap: 8px;
    margin-top: 12px;
  }
  footer:empty {
    display: none;
  }
  @media (max-width: 720px) {
    .panel {
      top: auto;
      left: 8px;
      right: 8px;
      bottom: 28px;
      width: auto;
      max-height: 58%;
    }
  }
</style>
