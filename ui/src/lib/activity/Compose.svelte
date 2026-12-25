<script lang="ts">
  import { onMount } from 'svelte'
  import { api, errorText, type Modem } from '../api'
  import { smsParts } from './sms'

  let {
    deviceId,
    modems,
    to = '',
    modem = '',
    onSent,
    onClose,
  }: {
    deviceId: string
    modems: Modem[]
    to?: string
    modem?: string
    onSent: (text: string) => void
    onClose: () => void
  } = $props()

  let dialog: HTMLDialogElement
  let textBox: HTMLTextAreaElement
  // svelte-ignore state_referenced_locally
  let number = $state(to)
  // svelte-ignore state_referenced_locally
  let via = $state(modem || modems[0]?.id || '')
  let text = $state('')
  let busy = $state(false)
  let error = $state('')

  const p = $derived(smsParts(text))

  onMount(() => {
    dialog.showModal()
    if (to) textBox.focus()
  })

  async function send(e: SubmitEvent) {
    e.preventDefault()
    if (busy) return
    busy = true
    error = ''
    try {
      const r = await api.messageSend(deviceId, via, number, text)
      onSent(`Sent to ${number}${r.parts > 1 ? ` in ${r.parts} SMS` : ''}`)
      dialog.close()
    } catch (err) {
      error = errorText(err)
    } finally {
      busy = false
    }
  }
</script>

<dialog bind:this={dialog} onclose={onClose} aria-labelledby="compose-title">
  <form onsubmit={send}>
    <h2 id="compose-title">New message</h2>
    {#if modems.length > 1}
      <label>
        <span>Modem</span>
        <select bind:value={via}>
          {#each modems as m (m.id)}<option value={m.id}>{[m.name ?? m.id, m.operator].filter(Boolean).join(' · ')}</option>{/each}
        </select>
      </label>
    {/if}
    <label>
      <span>Number</span>
      <!-- svelte-ignore a11y_autofocus -->
      <input bind:value={number} type="tel" required autofocus={!to} placeholder="+380501234567" autocomplete="off" />
    </label>
    <label>
      <span>Message</span>
      <textarea bind:this={textBox} bind:value={text} rows="5" required></textarea>
      <small>
        {#if p.parts}{p.parts} SMS, {p.left} characters left{p.unicode ? '. Letters outside the basic alphabet: 70 per SMS' : ''}{:else}Up to 160 characters fit in one SMS, 70 in Cyrillic{/if}
      </small>
    </label>
    {#if error}<p class="bad" role="alert">{error}</p>{/if}
    <footer>
      <button type="button" class="quiet" onclick={() => dialog.close()}>Cancel</button>
      <button class="primary" disabled={busy || !via || !number.trim() || !text.trim()}>{busy ? 'Sending' : 'Send'}</button>
    </footer>
  </form>
</dialog>

<style>
  dialog {
    width: min(460px, calc(100vw - 32px));
    padding: 24px;
    border: 1px solid var(--border-strong);
    border-radius: 16px;
    background: var(--surface);
    color: var(--text);
    box-shadow: 0 24px 64px rgb(0 0 0 / 0.35);
  }
  dialog::backdrop {
    background: rgb(0 0 0 / 0.5);
  }
  form {
    display: flex;
    flex-direction: column;
    gap: 16px;
  }
  h2 {
    font-size: 18px;
    line-height: 24px;
    font-weight: 500;
  }
  label {
    display: flex;
    flex-direction: column;
    gap: 6px;
  }
  label > span {
    font-weight: 500;
  }
  select {
    height: 36px;
  }
  textarea {
    font: inherit;
    color: var(--text);
    padding: 8px 12px;
    background: var(--raised);
    border: 1px solid var(--border);
    border-radius: var(--r-control);
    resize: vertical;
  }
  small {
    color: var(--text-3);
    font-size: 12px;
    line-height: 16px;
  }
  .bad {
    color: var(--negative);
  }
  footer {
    display: flex;
    justify-content: flex-end;
    gap: 8px;
  }
  footer button {
    height: 36px;
  }
</style>
