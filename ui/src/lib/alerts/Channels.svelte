<script lang="ts">
  import { Pencil, Plus, Trash2 } from '@lucide/svelte'
  import { api, type Channel, type ChannelType, type Device } from '../api'
  import Confirm from '../Confirm.svelte'
  import { groupText } from '../fleet/fleet.svelte'
  import { ago } from '../format'
  import Led from '../Led.svelte'
  import { live } from '../live.svelte'
  import ChannelForm from './ChannelForm.svelte'

  let {
    types,
    channels,
    devices,
    reload,
  }: { types: ChannelType[]; channels: Channel[]; devices: Device[]; reload: () => Promise<void> } = $props()

  let form = $state<{ channel: Channel | null } | null>(null)
  let removing = $state<Channel | null>(null)
  let error = $state('')
  const now = $derived(live.tick ? Date.parse(live.tick.time) : Date.now())

  // How deliveries go changes on its own.
  $effect(() => {
    const t = setInterval(() => reload().catch(() => {}), 5000)
    return () => clearInterval(t)
  })

  const where = (c: Channel) =>
    ({ telegram: `chat ${c.config.chat}`, email: c.config.to, ntfy: c.config.topic, webhook: c.config.url })[c.type] ?? ''
  function limits(c: Channel): string {
    const parts = [
      c.faults && 'that do not answer',
      (c.sites?.length || c.groups?.length) && `in ${[...(c.sites ?? []), ...(c.groups ?? []).map(groupText)].join(' or ')}`,
      c.tags?.length && `tagged ${c.tags.join(' or ')}`,
    ].filter(Boolean)
    return parts.length ? `Only devices ${parts.join(', ')}` : ''
  }
  const waiting = (n: number) => (n === 1 ? '1 alert waits' : `${n} alerts wait`)

  function status(c: Channel): string {
    if (!c.on) return 'Off'
    const h = c.health
    const first = h.error || (h.sentAt ? `Last message ${ago(h.sentAt, now)}` : 'Nothing sent since NetToolBox started')
    return h.waiting ? `${first}. ${waiting(h.waiting)}` : first
  }

  async function toggle(c: Channel, on: boolean) {
    error = ''
    try {
      const { secretsSet: _s, health: _h, ...rest } = c
      await api.saveChannel({ ...rest, on })
      await reload()
    } catch (e) {
      error = (e as Error).message
    }
  }
</script>

{#if error}<p class="bad" role="alert">{error}</p>{/if}
{#if !channels.length}
  <div class="card empty">
    <h2>Nobody is told yet</h2>
    <p>
      {types.some((t) => t.id === 'desktop') ? 'Show alerts on this computer, or send them' : 'Send alerts'} to Telegram, by e-mail, to an ntfy
      topic or to your own system through a webhook.
    </p>
    <button class="primary" onclick={() => (form = { channel: null })}><Plus size={16} strokeWidth={1.5} />Add channel</button>
  </div>
{:else}
  <div class="card">
    <div class="top">
      <p class="muted">Many alerts at once arrive as one message. A message that cannot be delivered is tried again for a day.</p>
      <button onclick={() => (form = { channel: null })}><Plus size={16} strokeWidth={1.5} />Add channel</button>
    </div>
    <ul>
      {#each channels as c (c.id)}
        {@const failing = c.on && !!c.health.error}
        <li>
          <Led state={failing ? 'fault' : c.on && c.health.sentAt ? 'on' : 'off'} label={failing ? 'Failing' : c.on ? 'On' : 'Off'} />
          <div class="what">
            <p>
              <strong>{c.name}</strong>
              <span class="muted">{[types.find((t) => t.id === c.type)?.name, where(c)].filter(Boolean).join(', ')}</span>
            </p>
            {#if limits(c)}<p class="sub">{limits(c)}</p>{/if}
            <p class="sub" class:bad={failing}>{status(c)}</p>
          </div>
          <label class="on"><input type="checkbox" checked={c.on} onchange={(e) => toggle(c, e.currentTarget.checked)} />On</label>
          <button class="quiet" onclick={() => (form = { channel: c })} aria-label="Edit {c.name}"><Pencil size={16} strokeWidth={1.5} /></button>
          <button class="quiet danger" onclick={() => (removing = c)} aria-label="Remove {c.name}"><Trash2 size={16} strokeWidth={1.5} /></button>
        </li>
      {/each}
    </ul>
  </div>
{/if}

{#if form}
  <ChannelForm {types} channel={form.channel} {devices} onSaved={reload} onClose={() => (form = null)} />
{/if}
{#if removing}
  <Confirm
    title="Remove {removing.name}?"
    text="Alerts no longer go there, and what still waits is dropped."
    action="Remove"
    danger
    onConfirm={async () => {
      await api.deleteChannel(removing!.id)
      await reload()
    }}
    onClose={() => (removing = null)}
  />
{/if}

<style>
  .empty h2 {
    font-size: 18px;
    font-weight: 500;
    margin: 0;
    color: var(--text);
  }
  .empty p {
    max-width: 44ch;
  }
  .top {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 16px;
    margin-bottom: 12px;
  }
  ul {
    list-style: none;
    margin: 0;
    padding: 0;
  }
  li {
    display: flex;
    align-items: center;
    gap: 8px;
    padding: 12px 0;
    border-top: 1px solid var(--border);
  }
  .what {
    flex: 1;
    min-width: 0;
    margin-left: 4px;
    overflow-wrap: anywhere;
  }
  strong {
    font-weight: 500;
  }
  .sub {
    color: var(--text-3);
    font-size: 13px;
  }
  .bad {
    color: var(--negative);
  }
  .on {
    display: inline-flex;
    align-items: center;
    gap: 8px;
    height: 32px;
    padding: 0 8px;
  }
  .on input {
    width: 16px;
    height: 16px;
    margin: 0;
    accent-color: var(--accent);
  }
  @media (max-width: 560px) {
    .top,
    li {
      flex-wrap: wrap;
    }
    .what {
      flex-basis: calc(100% - 24px);
    }
    .on {
      margin: 0 auto 0 12px;
    }
  }
</style>
