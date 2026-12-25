<script lang="ts">
  // Known vulnerabilities of all devices: by device, and by vulnerability.
  import { CircleArrowUp, RefreshCw } from '@lucide/svelte'
  import type { Device, Vulns } from '../api'
  import { dateTime } from '../format'
  import { plural } from '../jobs/jobs'
  import Led from '../Led.svelte'
  import { me } from '../me.svelte'
  import { link } from '../router.svelte'
  import { rating, standings, worse } from './vulns'

  let {
    o,
    devices,
    busy,
    onCheck,
    onUpdate,
  }: { o: Vulns; devices: Device[]; busy: boolean; onCheck: () => void; onUpdate: (ids: string[]) => void } = $props()

  let by = $state<'device' | 'vuln'>('device')
  let marked = $state<Record<string, boolean>>({})
  let rowsShown = $state(100)

  const operator = me.can('operator')
  const list = $derived(standings(o, devices))
  const each = $derived.by(() => {
    const on = new Map<string, number>()
    for (const s of list) for (const h of s.found) on.set(h.id, (on.get(h.id) ?? 0) + 1)
    return [...on].map(([id, count]) => ({ v: o.vulns[id], count })).sort((a, b) => worse(a.v, b.v))
  })
  const chosen = $derived(list.filter((s) => marked[s.d.id]))
  const better = $derived(list.filter((s) => s.next && s.next.left < s.found.length))
  const choosing = $derived(operator && better.length > 0)
  const helped = $derived(chosen.length ? better.filter((s) => marked[s.d.id]) : better)
  const all = $derived(list.length > 0 && chosen.length === list.length)
  const failed = $derived(o.sources.filter((s) => s.error))
  const oldest = $derived(o.sources.flatMap((s) => s.fetched ?? []).sort()[0])

  function mark(on: boolean) {
    for (const { d } of list) {
      if (on) marked[d.id] = true
      else delete marked[d.id]
    }
  }
</script>

{#each failed as s (s.name)}
  <p class="bad" role="alert">{s.name}: {s.error}{s.fetched ? `. What is shown is from ${dateTime(s.fetched)}` : ''}</p>
{/each}

{#if !list.length}
  <div class="card empty">
    <h2>Nothing to compare yet</h2>
    <p>Add devices first. The versions they run are compared with the public list of vulnerabilities.</p>
  </div>
{:else}
  <div class="toolbar">
    <div class="segmented" role="group" aria-label="Show">
      <button aria-pressed={by === 'device'} onclick={() => (by = 'device')}>By device</button>
      <button aria-pressed={by === 'vuln'} onclick={() => (by = 'vuln')}>By vulnerability <span>{each.length}</span></button>
    </div>
    {#if chosen.length && choosing && by === 'device'}<span role="status">{chosen.length} selected</span>{/if}
    <span class="spacer"></span>
    {#if operator}
      <button disabled={busy || o.busy} onclick={onCheck}><RefreshCw size={16} strokeWidth={1.5} />{o.busy ? 'Fetching the list' : 'Look now'}</button>
      {#if by === 'device' && choosing}
        <button class="primary" disabled={!helped.length} onclick={() => onUpdate(helped.map((s) => s.d.id))}>
          <CircleArrowUp size={16} strokeWidth={1.5} />Update {plural(helped.length)}
        </button>
      {/if}
    {/if}
  </div>

  <div class="card list">
    {#if by === 'device'}
      <div class="table-wrap">
        <table class="data">
          <thead>
            <tr>
              {#if choosing}
                <th class="tick"><input type="checkbox" checked={all} aria-label="Select all" onchange={(e) => mark(e.currentTarget.checked)} /></th>
              {/if}
              <th>Device</th>
              <th class="late">Firmware</th>
              <th>Vulnerabilities</th>
              <th class="late">Worst</th>
              <th class="late">With the update</th>
            </tr>
          </thead>
          <tbody>
            {#each list as s (s.d.id)}
              <tr class:selected={marked[s.d.id]}>
                {#if choosing}
                  <td class="tick"><input type="checkbox" bind:checked={marked[s.d.id]} aria-label="Select {s.d.name}" /></td>
                {/if}
                <td class="wrap">
                  <a class="name" href={s.set ? `/updates/vulnerabilities/${s.d.id}` : `/devices/${s.d.id}`} onclick={link}>{s.d.name}</a>
                  {#if s.d.site}<div class="sub">{s.d.site}</div>{/if}
                </td>
                <td class="late">
                  <span class="mono">{s.set?.version ?? '—'}</span>
                  {#if s.set}<div class="sub">{s.set.software}</div>{/if}
                </td>
                <td class="wrap">
                  <div class="with-led">
                    <Led state={!s.set ? 'off' : s.attacked ? 'fault' : s.found.length ? 'warn' : 'on'} label="" />
                    <span>{!s.set ? s.row.reason : s.found.length ? `${s.found.length} known` : 'None known'}</span>
                  </div>
                  {#if s.attacked}<div class="sub indent">{s.attacked} used in attacks</div>{/if}
                  {#if s.aside.length}<div class="sub indent">{s.aside.length} set aside</div>{/if}
                </td>
                <td class="late">
                  {#if s.top}{s.top.toFixed(1)}<div class="sub">{rating(s.top)}</div>{:else}—{/if}
                </td>
                <td class="late">
                  {#if s.next}
                    <span class="mono">{s.next.version}</span>
                    <div class="sub">leaves {s.next.left || 'none'}</div>
                  {:else}—{/if}
                </td>
              </tr>
            {/each}
          </tbody>
        </table>
      </div>
    {:else if !each.length}
      <p class="muted none">None of the versions your devices run is known to be vulnerable.</p>
    {:else}
      <div class="table-wrap">
        <table class="data">
          <thead><tr><th>Vulnerability</th><th>Score</th><th class="num">Devices</th></tr></thead>
          <tbody>
            {#each each.slice(0, rowsShown) as { v, count } (v.id)}
              <tr>
                <td class="wrap">
                  <a class="name" href="/updates/vulnerabilities/{v.id}" onclick={link}>{v.id}</a>
                  {#if v.exploited}<span class="attacked">used in attacks</span>{/if}
                  <div class="sub short">{v.text}</div>
                </td>
                <td>{v.score ? v.score.toFixed(1) : '—'}<div class="sub">{rating(v.score)}</div></td>
                <td class="num">{count}</td>
              </tr>
            {/each}
          </tbody>
        </table>
      </div>
      {#if each.length > rowsShown}
        <button class="quiet more" onclick={() => (rowsShown += 200)}>Show more, {each.length - rowsShown} left</button>
      {/if}
    {/if}
  </div>
{/if}
<p class="source">
  Compared by version only: whether the weak service is switched on, you have to know.
  {#if oldest}The list was fetched {dateTime(oldest)}; only the names of vendors are sent for it.{/if}
  This product uses data from the NVD API but is not endorsed or certified by the NVD.
</p>

<style>
  .list {
    padding: 8px;
  }
  .data td {
    height: 56px;
  }
  .data td.wrap {
    white-space: normal;
    padding-block: 8px;
    min-width: 140px;
    overflow-wrap: anywhere;
  }
  .data .tick {
    width: 40px;
    padding-right: 0;
  }
  .tick input {
    display: block;
    width: 16px;
    height: 16px;
    margin: 0;
    accent-color: var(--accent);
  }
  .name {
    color: var(--text);
    font-weight: 500;
    text-decoration: none;
  }
  .name:hover {
    text-decoration: underline;
  }
  .mono {
    font: 13px/20px var(--mono);
  }
  .sub {
    color: var(--text-3);
    font-size: 13px;
    line-height: 16px;
  }
  .short {
    display: -webkit-box;
    -webkit-box-orient: vertical;
    -webkit-line-clamp: 2;
    line-clamp: 2;
    overflow: hidden;
    max-width: 72ch;
    margin-top: 2px;
  }
  .indent {
    margin-left: 18px;
  }
  .with-led {
    display: flex;
    align-items: baseline;
    gap: 10px;
  }
  td.late {
    color: var(--text-2);
  }
  .attacked {
    color: var(--negative);
    font-size: 13px;
    margin-left: 8px;
  }
  .none {
    padding: 16px 12px;
  }
  .more {
    margin: 8px 4px 0;
  }
  .source {
    color: var(--text-3);
    font-size: 13px;
    max-width: 90ch;
  }
  .empty h2 {
    font-size: 18px;
    font-weight: 500;
    color: var(--text);
  }
  .empty p {
    max-width: 48ch;
  }
  .bad {
    color: var(--negative);
  }
  @media (max-width: 640px) {
    .late {
      display: none;
    }
    .data td.wrap {
      min-width: 0;
    }
  }
</style>
