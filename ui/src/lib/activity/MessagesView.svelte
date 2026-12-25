<script lang="ts">
  // SMS of the device's modems: the inbox on the left, the open message on the right.
  import { untrack } from 'svelte'
  import { Reply, SquarePen, Trash2 } from '@lucide/svelte'
  import { api, errorText, type Inbox, type Message, type Modem } from '../api'
  import Confirm from '../Confirm.svelte'
  import Compose from './Compose.svelte'

  let { deviceId, online, modems }: { deviceId: string; online: boolean; modems: Modem[] } = $props()

  const RELOAD_MS = 30_000

  let box = $state<Inbox | null>(null)
  let error = $state('')
  let notice = $state('')
  let openKey = $state('')
  let picked = $state<Record<string, boolean>>({})
  let composing = $state<{ to: string; modem: string } | null>(null)
  let removing = $state<Message[] | null>(null)

  const key = (m: Message) => `${m.modem}|${m.id}|${m.time}`
  const messages = $derived(box?.messages ?? [])
  const current = $derived(messages.find((m) => key(m) === openKey))
  const chosen = $derived(messages.filter((m) => picked[key(m)]))
  const full = $derived(box?.storage.some((s) => s.used >= s.total) ?? false)
  const storage = $derived(
    box?.storage.map((s) => `${box!.storage.length > 1 ? `${modemName(s.modem)}: ` : ''}${s.used} of ${s.total}`).join(', ') ?? '',
  )
  const canReply = (m: Message) => /^\+?\d{3,20}$/.test(m.sender) // "Kyivstar" is a name, not a number

  function modemName(id: string) {
    return modems.find((m) => m.id === id)?.name ?? id
  }

  async function load() {
    try {
      box = await api.messages(deviceId)
      error = ''
    } catch (e) {
      error = errorText(e)
    }
  }

  async function open(m: Message) {
    openKey = key(m)
    if (!m.unread) return
    m.unread = false
    try {
      await api.messageRead(deviceId, m)
      await load() // also brings the unread counter up to date
    } catch (e) {
      m.unread = true
      error = errorText(e)
    }
  }

  async function remove(list: Message[]) {
    try {
      await api.messagesDelete(deviceId, list)
    } finally {
      await load() // some may be gone even when one modem failed
    }
    for (const m of list) delete picked[key(m)]
  }

  $effect(() => {
    if (!online || !deviceId) return
    untrack(load)
    const t = setInterval(load, RELOAD_MS)
    return () => clearInterval(t)
  })
</script>

<div class="toolbar">
  <button class="primary" disabled={!online || !modems.length} onclick={() => (composing = { to: '', modem: '' })}>
    <SquarePen size={16} strokeWidth={1.5} />New message
  </button>
  {#if chosen.length}
    <button class="danger" disabled={!online} onclick={() => (removing = chosen)}>
      <Trash2 size={16} strokeWidth={1.5} />Delete {chosen.length}
    </button>
  {/if}
  <span class="spacer"></span>
  {#if storage}
    <span class={full ? 'bad' : 'muted'}>SIM storage {storage}{full ? '. It is full: new messages may be lost' : ''}</span>
  {/if}
</div>

{#if notice}<p class="muted" role="status">{notice}</p>{/if}
{#if error}<p class="bad" role="alert">{error}</p>{/if}

<div class="card box">
  {#if !box}
    <p class="muted pad">{error ? 'No messages yet' : 'Reading from the device'}</p>
  {:else if !messages.length}
    <p class="muted pad">No messages</p>
  {:else}
    <ul>
      {#each messages as m (key(m))}
        <li class:current={key(m) === openKey} class:unread={m.unread}>
          <input type="checkbox" bind:checked={picked[key(m)]} aria-label="Select message from {m.sender}, {m.time}" />
          <button class="item" onclick={() => open(m)} aria-current={key(m) === openKey}>
            <span class="top"><span class="from">{m.sender}</span><span class="mono">{m.time.slice(0, 16)}</span></span>
            <span class="text">{#if m.unread}<span class="sr">Unread: </span>{/if}{m.text}</span>
          </button>
        </li>
      {/each}
    </ul>
    <article>
      {#if current}
        <header>
          <div>
            <h2>{current.sender}</h2>
            <p class="muted">{current.time}{modems.length > 1 ? `, ${modemName(current.modem)}` : ''}</p>
          </div>
          <div class="acts">
            {#if canReply(current)}
              <button disabled={!online} onclick={() => (composing = { to: current.sender, modem: current.modem })}>
                <Reply size={16} strokeWidth={1.5} />Reply
              </button>
            {/if}
            <button class="quiet danger" disabled={!online} aria-label="Delete this message" onclick={() => (removing = [current])}>
              <Trash2 size={16} strokeWidth={1.5} />
            </button>
          </div>
        </header>
        <p class="body">{current.text}</p>
      {:else}
        <p class="muted">Choose a message to read it</p>
      {/if}
    </article>
  {/if}
</div>

{#if composing}
  <Compose
    {deviceId}
    {modems}
    to={composing.to}
    modem={composing.modem}
    onSent={(t) => (notice = t)}
    onClose={() => (composing = null)}
  />
{/if}
{#if removing}
  {@const list = removing}
  <Confirm
    title={list.length === 1 ? 'Delete this message?' : `Delete ${list.length} messages?`}
    text="They are deleted on the device and cannot be brought back."
    action="Delete"
    danger
    onConfirm={() => remove(list)}
    onClose={() => (removing = null)}
  />
{/if}

<style>
  .box {
    padding: 0;
    display: grid;
    grid-template-columns: minmax(280px, 2fr) minmax(0, 3fr);
    min-height: 320px;
    overflow: hidden;
  }
  .pad {
    padding: 20px;
  }
  ul {
    margin: 0;
    padding: 8px;
    list-style: none;
    border-right: 1px solid var(--border);
    max-height: calc(100vh - 320px);
    min-height: 320px;
    overflow: auto;
  }
  :global(.win-body) ul {
    max-height: calc(var(--win-h) - 170px);
  }
  li {
    display: flex;
    align-items: flex-start;
    gap: 4px;
    border-radius: var(--r-control);
    padding-left: 12px;
  }
  li:hover {
    background: var(--raised);
  }
  li.current {
    background: var(--accent-soft);
  }
  li > input {
    width: 16px;
    height: 16px;
    margin: 12px 0 0;
    flex: none;
    accent-color: var(--accent);
  }
  .item {
    all: unset;
    box-sizing: border-box;
    cursor: pointer;
    flex: 1;
    min-width: 0;
    display: flex;
    flex-direction: column;
    gap: 2px;
    padding: 10px 12px 10px 8px;
    border-radius: var(--r-control);
  }
  .item:focus-visible {
    outline: 2px solid var(--accent);
    outline-offset: -2px;
  }
  .top {
    display: flex;
    justify-content: space-between;
    gap: 12px;
    color: var(--text-2);
  }
  .text {
    color: var(--text-3);
    font-size: 13px;
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .unread .from {
    color: var(--text);
    font-weight: 600;
  }
  .unread .text {
    color: var(--text);
  }
  article {
    padding: 20px;
    min-width: 0;
  }
  header {
    display: flex;
    justify-content: space-between;
    gap: 16px;
    margin-bottom: 16px;
  }
  h2 {
    font-size: 15px;
    line-height: 20px;
    font-weight: 500;
  }
  .acts {
    display: flex;
    gap: 8px;
  }
  .body {
    max-width: 64ch;
    white-space: pre-wrap;
    overflow-wrap: anywhere;
  }
  .bad {
    color: var(--negative);
  }
  .sr {
    position: absolute;
    width: 1px;
    height: 1px;
    overflow: hidden;
    clip: rect(0 0 0 0);
  }
  @media (max-width: 900px) {
    .box {
      grid-template-columns: 1fr;
    }
    ul {
      border-right: none;
      border-bottom: 1px solid var(--border);
      max-height: 320px;
    }
  }
</style>
