<script lang="ts">
  // Reports that are sent by themselves.
  import { onMount } from 'svelte'
  import { Plus, Send } from '@lucide/svelte'
  import { api, type Channel, type Device, type ReportPlan } from '../api'
  import { sitesOf } from '../fleet/fleet.svelte'
  import { dateTime } from '../format'
  import Led from '../Led.svelte'
  import { link } from '../router.svelte'
  import PlanForm from './PlanForm.svelte'
  import { EVERY } from './reports'

  let { devices }: { devices: Device[] } = $props()

  let list = $state<ReportPlan[] | null>(null)
  let channels = $state<Channel[]>([])
  let editing = $state<{ plan: ReportPlan | null } | null>(null)
  let sending = $state('')
  let error = $state('')
  let note = $state('')

  async function load() {
    try {
      const [a, b] = await Promise.all([api.reportPlans(), api.channels()])
      list = a
      channels = b.channels.filter((c) => c.type === 'email' || c.type === 'telegram')
    } catch (e) {
      error = (e as Error).message
    }
  }
  onMount(() => {
    load()
    const t = setInterval(() => !document.hidden && load(), 20_000)
    return () => clearInterval(t)
  })

  async function send(p: ReportPlan) {
    sending = p.id
    error = note = ''
    try {
      await api.sendReport(p.id)
      note = `${p.name} was sent, with what there is so far.`
    } catch (e) {
      error = `${p.name} was not sent. ${(e as Error).message}`
    } finally {
      sending = ''
    }
  }
</script>

{#snippet add()}
  <button class="primary" onclick={() => (editing = { plan: null })}><Plus size={16} strokeWidth={1.5} />Send a report</button>
{/snippet}

{#if error}<p class="bad" role="alert">{error}</p>{:else if note}<p class="muted" role="status">{note}</p>{/if}
{#if list && !list.length}
  <div class="card empty">
    <h2>No report is sent by itself</h2>
    {#if channels.length}
      <p>Have one sent after every day, week or month, as a file by e-mail or Telegram.</p>
      {@render add()}
    {:else}
      <p>Reports go through the same channels as alerts. Add an e-mail or Telegram channel first.</p>
      <a class="button primary" href="/alerts/channels" onclick={link}>Add a channel</a>
    {/if}
  </div>
{:else if list}
  <div class="toolbar"><span class="spacer"></span>{@render add()}</div>
  <div class="card list">
    <div class="table-wrap">
      <table class="data">
        <thead><tr><th>Name</th><th class="late">Through</th><th class="late">About</th><th>Next</th><th><span class="sr">Send now</span></th></tr></thead>
        <tbody>
          {#each list as p (p.id)}
            <tr>
              <td class="wrap">
                <div class="with-led">
                  <Led state={p.off ? 'off' : p.error ? 'fault' : 'on'} label={p.off ? 'Off' : p.error ? 'Not sent' : 'On'} />
                  <div>
                    <button class="name" onclick={() => (editing = { plan: p })}>{p.name}</button>
                    <div class="sub">{EVERY[p.every]}</div>
                    {#if p.error}<div class="sub bad">Not sent: {p.error}</div>{/if}
                  </div>
                </div>
              </td>
              <td class="late">{channels.find((c) => c.id === p.channel)?.name ?? 'Removed channel'}</td>
              <td class="late wrap">{p.sites?.length ? p.sites.join(', ') : 'All devices'}</td>
              <td>{p.next ? dateTime(p.next) : 'Off'}{#if p.sent}<div class="sub">Sent {dateTime(p.sent)}</div>{/if}</td>
              <td class="end"><button class="quiet" disabled={!!sending} onclick={() => send(p)} title="With what there is so far"><Send size={16} strokeWidth={1.5} />{sending === p.id ? 'Sending' : 'Send now'}</button></td>
            </tr>
          {/each}
        </tbody>
      </table>
    </div>
  </div>
{/if}

{#if editing}
  <PlanForm plan={editing.plan} {channels} sites={sitesOf(devices)} onSaved={load} onClose={() => (editing = null)} />
{/if}

<style>
  .list {
    padding: 8px;
  }
  .data td {
    height: 56px;
  }
  .data td.wrap {
    white-space: normal;
    overflow-wrap: anywhere;
    padding-block: 8px;
  }
  .data td.end {
    text-align: right;
  }
  .with-led {
    display: flex;
    align-items: baseline;
    gap: 10px;
  }
  .name {
    all: unset;
    cursor: pointer;
    font-weight: 500;
  }
  .name:hover {
    text-decoration: underline;
  }
  .name:focus-visible {
    outline: 2px solid var(--accent);
    outline-offset: 2px;
    border-radius: 4px;
  }
  .sub {
    color: var(--text-3);
    font-size: 13px;
    line-height: 18px;
  }
  .bad {
    color: var(--negative);
  }
  .empty h2 {
    font-size: 18px;
    font-weight: 500;
    color: var(--text);
  }
  .empty p {
    max-width: 48ch;
  }
  .sr {
    position: absolute;
    width: 1px;
    height: 1px;
    overflow: hidden;
    clip: rect(0 0 0 0);
  }
  @media (max-width: 640px) {
    .late {
      display: none;
    }
  }
</style>
