<script lang="ts">
  // Read-only data: a table for lists, a list of values for an object.
  import { RefreshCw } from '@lucide/svelte'
  import { api, ApiError, type CfgSection } from '../api'
  import { cell, type Values } from './values'

  let { deviceId, section, path }: { deviceId: string; section: CfgSection; path: string } = $props()

  let data = $state<unknown>(null)
  let phase = $state<'loading' | 'ready' | 'missing' | 'error'>('loading')
  let message = $state('')

  const byKey = $derived(new Map(section.fields.map((f) => [f.key, f])))
  const rows = $derived(Array.isArray(data) ? (data as Values[]) : null)
  const columns = $derived.by(() => {
    if (!rows) return []
    const keys: string[] = []
    for (const f of section.fields) if (rows.some((r) => r && typeof r === 'object' && f.key in r)) keys.push(f.key)
    for (const r of rows.slice(0, 20))
      if (r && typeof r === 'object') for (const k of Object.keys(r)) if (!keys.includes(k)) keys.push(k)
    return keys.filter((k) => rows.some((r) => r && typeof r === 'object' && typeof r[k] !== 'object')).slice(0, 8)
  })
  // An object, flattened one level ("memory.ram_used").
  const pairs = $derived.by(() => {
    if (!data || typeof data !== 'object' || Array.isArray(data)) return []
    const out: [string, unknown][] = []
    for (const [k, v] of Object.entries(data as Values)) {
      if (v && typeof v === 'object' && !Array.isArray(v))
        for (const [k2, v2] of Object.entries(v as Values)) out.push([`${k}.${k2}`, v2])
      else out.push([k, v])
    }
    return out
  })

  const label = (k: string) => byKey.get(k)?.label ?? k.replace(/_/g, ' ').replace(/^./, (c) => c.toUpperCase())

  async function load() {
    phase = 'loading'
    try {
      data = await api.settingsRead(deviceId, path)
      phase = 'ready'
    } catch (e) {
      phase = e instanceof ApiError && e.notInstalled ? 'missing' : 'error'
      message = (e as Error).message
    }
  }

  $effect(() => {
    path
    load()
  })
</script>

<section class="card sec">
  <header>
    <h2>{section.title}</h2>
    <button class="quiet" onclick={load} disabled={phase === 'loading'}><RefreshCw size={16} strokeWidth={1.5} />Refresh</button>
  </header>
  {#if phase === 'loading' && data === null}
    <p class="muted">Reading from the device</p>
  {:else if phase === 'missing'}
    <p class="muted">Not installed on this device</p>
  {:else if phase === 'error'}
    <p class="bad">{message}</p>
  {:else if rows}
    {#if rows.length}
      <div class="table-wrap">
        <table class="data">
          <thead><tr>{#each columns as k (k)}<th>{label(k)}</th>{/each}</tr></thead>
          <tbody>
            {#each rows as r, i (i)}
              <tr>{#each columns as k (k)}<td>{cell(byKey.get(k), r?.[k])}</td>{/each}</tr>
            {/each}
          </tbody>
        </table>
      </div>
    {:else}
      <p class="muted">Nothing to show</p>
    {/if}
  {:else if pairs.length}
    <dl class="facts">
      {#each pairs as [k, v] (k)}<div><dt>{label(k)}</dt><dd>{cell(byKey.get(k), v)}</dd></div>{/each}
    </dl>
  {:else}
    <p class="muted">{data === null || data === undefined || typeof data === 'object' ? 'Nothing to show' : String(data)}</p>
  {/if}
</section>

<style>
  .sec header {
    display: flex;
    align-items: center;
    justify-content: space-between;
    margin-bottom: 12px;
    min-height: 36px;
  }
  h2 {
    font-size: 15px;
    font-weight: 500;
  }
  .bad {
    color: var(--negative);
  }
</style>
