<script lang="ts">
  // Alerts as they come: what is open now, and what has been.
  import { isEvent } from './kinds'
  import { BellOff } from '@lucide/svelte'
  import { api, type Alert, type Device, type Mute } from '../api'
  import { ago, dateTime, duration } from '../format'
  import Led from '../Led.svelte'
  import { live } from '../live.svelte'
  import { me } from '../me.svelte'
  import { link, router } from '../router.svelte'

  let { devices, channels }: { devices: Device[]; channels: number | null } = $props()

  let all = $state(false)
  let q = $state('')
  let error = $state('')
  let shownRows = $state(100)

  const now = $derived(live.tick ? Date.parse(live.tick.time) : Date.now())
  const open = $derived(live.alerts.filter((a) => !a.end))
  const shown = $derived.by(() => {
    const t = q.trim().toLowerCase()
    return (all ? live.alerts : open).filter((a) => !t || [a.device, a.site, a.host, a.text].some((v) => v?.toLowerCase().includes(t)))
  })
  const known = $derived(new Set(devices.map((d) => d.id)))
  const mutes = $derived(live.mutes.filter((m) => Date.parse(m.until) > now))

  // Whoever sees the journal has seen what is in it.
  $effect(() => {
    if (live.alerts.length) live.markSeen()
  })

  const who = (m: Mute) =>
    m.scope === 'all' ? 'Everything' : m.scope === 'site' ? m.site : (devices.find((d) => d.id === m.deviceId)?.name ?? 'A removed device')
  const lasted = (a: Alert) =>
    isEvent(a.kind) ? '—' : duration(Math.max(0, ((a.end ? Date.parse(a.end) : now) - Date.parse(a.start)) / 1000))

  async function unmute(m: Mute) {
    error = ''
    try {
      await api.removeMute(m.id)
      live.mutes = live.mutes.filter((x) => x.id !== m.id)
    } catch (e) {
      error = (e as Error).message
    }
  }

  // Where more is said about it than on the page of the device.
  const PAGE: Record<string, string> = { vulnerable: '/updates/vulnerabilities/', exposed: '/updates/services/', log: '/logs/messages/' }
  function go(a: Alert) {
    if (known.has(a.deviceId)) router.go((PAGE[a.kind] ?? '/devices/') + a.deviceId)
  }
</script>

{#if channels === 0}
  <p class="card note">
    Alerts are only written down here. <a href="/alerts/channels" onclick={link}>Add a channel</a> to get them in Telegram, by e-mail,
    through a webhook or ntfy.
  </p>
{/if}
{#if mutes.length}
  <ul class="card mutes">
    {#each mutes as m (m.id)}
      <li>
        <BellOff size={16} strokeWidth={1.5} />
        <p><strong>{who(m)}</strong> <span class="muted">muted until {dateTime(m.until)}{m.note ? ` · ${m.note}` : ''}</span></p>
        {#if me.can('operator') && !(me.limited && m.scope === 'all')}<button class="quiet" onclick={() => unmute(m)}>Unmute</button>{/if}
      </li>
    {/each}
  </ul>
{/if}
{#if error}<p class="bad" role="alert">{error}</p>{/if}

<div class="toolbar">
  <div class="segmented" role="group" aria-label="Which alerts">
    <button aria-pressed={!all} onclick={() => (all = false)}>Open <span class:warn={open.length > 0}>{open.length}</span></button>
    <button aria-pressed={all} onclick={() => (all = true)}>All</button>
  </div>
  <input class="grow" type="search" bind:value={q} placeholder="Device, site or text" aria-label="Filter alerts" />
</div>

<div class="card list">
  {#if !shown.length}
    <p class="muted none">
      {q.trim() ? 'No alert matches.' : all ? 'No alerts yet. They appear when a device has a trouble that lasts.' : 'No open alerts.'}
    </p>
  {:else}
    <div class="table-wrap">
      <table class="data">
        <thead><tr><th>Device</th><th>What</th><th>Began</th><th class="num">Lasted</th></tr></thead>
        <tbody>
          {#each shown.slice(0, shownRows) as a (a.id)}
            <tr
              class:click={known.has(a.deviceId)}
              tabindex={known.has(a.deviceId) ? 0 : undefined}
              onclick={() => go(a)}
              onkeydown={(e) => e.key === 'Enter' && go(a)}
            >
              <td>
                <div class="who">
                  <Led state={a.end ? 'off' : a.level === 'fault' ? 'fault' : 'warn'} label={a.end ? 'Over' : 'Open'} />
                  <div>
                    <p class="name">{a.device}</p>
                    <p class="sub">{[a.site, a.host].filter(Boolean).join(' · ')}</p>
                  </div>
                </div>
              </td>
              <td>
                <span class="what">
                  {a.text}{#if !a.told}<span class="quietly" title="Muted, nobody was told"><BellOff size={14} strokeWidth={1.5} /></span>{/if}
                </span>
              </td>
              <td title={ago(a.start, now)}>{dateTime(a.start)}</td>
              <td class="num">{lasted(a)}</td>
            </tr>
          {/each}
        </tbody>
      </table>
    </div>
    {#if shown.length > shownRows}
      <button class="quiet more" onclick={() => (shownRows += 200)}>Show more, {shown.length - shownRows} left</button>
    {/if}
  {/if}
</div>

<style>
  .note {
    color: var(--text-2);
  }
  .note a {
    color: var(--accent);
  }
  .mutes {
    list-style: none;
    margin: 0;
    padding: 8px 12px 8px 20px;
  }
  .mutes li {
    display: flex;
    align-items: center;
    gap: 12px;
    min-height: 40px;
  }
  .mutes li :global(svg) {
    flex: none;
    color: var(--text-3);
  }
  .mutes p {
    flex: 1;
    min-width: 0;
  }
  strong {
    font-weight: 500;
  }
  .list {
    padding: 8px;
  }
  .who {
    display: flex;
    align-items: center;
    gap: 12px;
    height: 56px;
  }
  .name {
    font-weight: 500;
  }
  .sub {
    color: var(--text-3);
    font-size: 13px;
    line-height: 16px;
  }
  .what {
    display: inline-flex;
    align-items: center;
    gap: 8px;
  }
  .quietly {
    display: inline-flex;
    color: var(--text-3);
  }
  .none {
    padding: 16px 12px;
  }
  .more {
    margin: 8px 4px 4px;
  }
  .bad {
    color: var(--negative);
  }
</style>
