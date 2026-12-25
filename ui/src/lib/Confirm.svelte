<script lang="ts">
  import { onMount, type Snippet } from 'svelte'

  let {
    title,
    text,
    action,
    danger = false,
    details,
    onConfirm,
    onClose,
  }: {
    title: string
    text: string
    action: string
    danger?: boolean
    details?: Snippet // more to know before deciding, under the text
    onConfirm: () => Promise<void> | void
    onClose: () => void
  } = $props()

  let dialog: HTMLDialogElement
  let busy = $state(false)
  let error = $state('')

  onMount(() => dialog.showModal())

  async function confirm() {
    busy = true
    error = ''
    try {
      await onConfirm()
      dialog.close()
    } catch (e) {
      error = (e as Error).message
    } finally {
      busy = false
    }
  }
</script>

<dialog bind:this={dialog} onclose={onClose} aria-labelledby="confirm-title">
  <h2 id="confirm-title">{title}</h2>
  <p class="muted">{text}</p>
  {@render details?.()}
  {#if error}<p class="error" role="alert">{error}</p>{/if}
  <footer>
    <button class="quiet" onclick={() => dialog.close()}>Cancel</button>
    <button class="primary" class:danger-fill={danger} onclick={confirm} disabled={busy}>{action}</button>
  </footer>
</dialog>

<style>
  dialog {
    white-space: normal; /* it may be asked from inside a table */
    text-align: start;
    width: min(420px, calc(100vw - 32px));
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
  h2 {
    font-size: 18px;
    line-height: 24px;
    font-weight: 500;
    margin-bottom: 8px;
  }
  .error {
    color: var(--negative);
    margin-top: 12px;
  }
  footer {
    display: flex;
    justify-content: flex-end;
    gap: 8px;
    margin-top: 24px;
  }
  .danger-fill {
    background: var(--negative);
    color: #fff;
  }
</style>
