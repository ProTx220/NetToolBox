<script lang="ts">
  import { onMount } from 'svelte'
  import { Plus } from '@lucide/svelte'
  import { api, type Device, type DriverInfo, type TemplateSummary } from '../lib/api'
  import Led from '../lib/Led.svelte'
  import { me } from '../lib/me.svelte'
  import { router } from '../lib/router.svelte'
  import { scopeText, sumState } from '../lib/templates/templates'

  let { devices, drivers }: { devices: Device[]; drivers: DriverInfo[] } = $props()

  let list = $state<TemplateSummary[] | null>(null)
  let every = $state(24)
  let error = $state('')

  const TIMES = [
    { h: 1, text: 'every hour' },
    { h: 6, text: 'every 6 hours' },
    { h: 24, text: 'every day' },
    { h: 168, text: 'every week' },
    { h: 0, text: 'only when asked' },
  ]
  const drifting = $derived(new Set((list ?? []).flatMap((t) => t.devices.filter((r) => r.state === 'drift').map((r) => r.id))).size)

  onMount(() => {
    let timer = 0
    let gone = false
    async function follow() {
      try {
        if (!document.hidden || !list) {
          const o = await api.templates()
          list = o.templates
          every = o.every
        }
        error = ''
      } catch (e) {
        error = (e as Error).message
      }
      if (gone) return
      const busy = list?.some((t) => t.devices.some((r) => r.state === 'checking'))
      timer = window.setTimeout(follow, busy ? 2000 : 10_000)
    }
    follow()
    return () => {
      gone = true
      clearTimeout(timer)
    }
  })

  async function schedule(h: number) {
    const before = every
    every = h
    try {
      await api.templateSchedule(h)
      error = ''
    } catch (e) {
      every = before
      error = (e as Error).message
    }
  }

  const open = (t: TemplateSummary) => router.go(`/templates/${t.id}`)
</script>

<div class="page">
  <header class="page-head">
    <div class="titles">
      <h1>Templates</h1>
      <p class="muted">
        {!list
          ? 'Loading'
          : !list.length
            ? 'How the settings of your devices have to be'
            : drifting
              ? `${drifting} ${drifting === 1 ? 'device differs' : 'devices differ'} from what is set here`
              : 'No differences found'}
      </p>
    </div>
    {#if list?.length && !me.limited}
      <div class="actions">
        <label class="every">
          Compare
          <select value={every} onchange={(e) => schedule(Number(e.currentTarget.value))}>
            {#if !TIMES.some((t) => t.h === every)}<option value={every}>every {every} hours</option>{/if}
            {#each TIMES as t (t.h)}<option value={t.h}>{t.text}</option>{/each}
          </select>
        </label>
        <button class="primary" onclick={() => router.go('/templates/new')}><Plus size={16} strokeWidth={1.5} />New template</button>
      </div>
    {/if}
  </header>

  {#if error}<p class="bad" role="alert">{error}</p>{/if}

  {#if list && !list.length}
    <div class="card empty">
      <h2>No templates yet</h2>
      {#if me.limited}
        <p>None is for the devices you see.</p>
      {:else if devices.length}
        <p>Take settings from a device that is set up well: time servers, DNS, SNMP, firewall rules. NetToolBox tells which devices differ, and changes them when you say so.</p>
        <button class="primary" onclick={() => router.go('/templates/new')}><Plus size={16} strokeWidth={1.5} />New template</button>
      {:else}
        <p>Add devices first, then their settings can be compared.</p>
      {/if}
    </div>
  {:else if list}
    <div class="card list">
      <div class="table-wrap">
        <table class="data">
          <thead><tr><th>Template</th><th>Devices</th><th class="titles-of">Settings</th></tr></thead>
          <tbody>
            {#each list as t (t.id)}
              {@const s = sumState(t.devices)}
              <tr class="click" tabindex="0" onclick={() => open(t)} onkeydown={(e) => e.key === 'Enter' && open(t)}>
                <td class="wrap">
                  <div class="name">{t.name}</div>
                  <div class="sub">{scopeText(t, t.picked ?? 0, drivers)}</div>
                </td>
                <td class="wrap">
                  <div class="with-led"><Led state={s.led} label="" /><span>{s.text}</span></div>
                  {#if !t.watch}<div class="sub">Compared only when asked</div>{/if}
                </td>
                <td class="wrap titles-of">{t.titles.join(', ')}</td>
              </tr>
            {/each}
          </tbody>
        </table>
      </div>
    </div>
  {/if}
</div>

<style>
  .list {
    padding: 8px;
  }
  .click td {
    height: 56px;
  }
  .data td.wrap {
    white-space: normal;
    padding-block: 8px;
    min-width: 160px;
    overflow-wrap: anywhere;
  }
  .name {
    font-weight: 500;
  }
  .sub {
    color: var(--text-3);
    font-size: 13px;
    line-height: 16px;
  }
  .titles-of {
    color: var(--text-2);
  }
  .with-led {
    display: flex;
    align-items: baseline;
    gap: 10px;
  }
  .every {
    display: inline-flex;
    align-items: center;
    gap: 8px;
    color: var(--text-2);
  }
  .every select {
    height: 36px;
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
    .titles-of {
      display: none;
    }
    .data td.wrap {
      min-width: 0;
    }
  }
</style>
