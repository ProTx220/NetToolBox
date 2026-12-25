<script lang="ts">
  // SSH to the device. The app makes the connection, so it works the same in the window and in a browser.
  import { onDestroy, onMount, untrack } from 'svelte'
  import { Eraser, Plug, Unplug } from '@lucide/svelte'
  import '@xterm/xterm/css/xterm.css'
  import { api, errorText } from '../api'
  import Led from '../Led.svelte'
  import { terminalOf, themeNow, type TermTarget } from './terminal.svelte'

  let { deviceId, online }: { deviceId: string; online: boolean } = $props()

  const t = untrack(() => terminalOf(deviceId)) // the device page is made anew for another device
  let host: HTMLDivElement
  let target = $state<TermTarget | null>(null)
  let problem = $state('')
  let trusting = $state(false)

  const busy = $derived(t.phase === 'connecting' || t.phase === 'connected')
  // A password field when there is none saved or the saved one was refused.
  const askPassword = $derived(!busy && (t.auth || (target !== null && !target.hasPassword)))
  const led = $derived(t.phase === 'connected' ? 'on' : t.phase === 'connecting' ? 'warn' : t.keyChanged || t.error ? 'fault' : 'off')
  const stateText = $derived(
    t.phase === 'connected'
      ? t.title || 'Connected'
      : t.phase === 'connecting'
        ? 'Connecting'
        : t.keyChanged
          ? 'Key changed'
          : t.auth
            ? 'Login refused'
            : t.phase === 'closed'
              ? 'Closed'
              : 'Not connected',
  )

  function go() {
    if (!target) return
    t.connect(target)
  }

  async function trust() {
    trusting = true
    try {
      await api.terminalForget(deviceId, Number(t.port) || 22)
      t.keyChanged = null
      go()
    } catch (e) {
      problem = errorText(e)
    } finally {
      trusting = false
    }
  }

  let ro: ResizeObserver | undefined
  const scheme = matchMedia('(prefers-color-scheme: light)')
  const retheme = () => (t.term.options.theme = themeNow())

  let gone = false
  onMount(() => {
    scheme.addEventListener('change', retheme)
    void (async () => {
      try {
        // xterm measures the font once, when it opens: with a font still loading every row comes out too wide.
        await Promise.all([document.fonts.load("14px 'IBM Plex Mono'"), document.fonts.load("600 14px 'IBM Plex Mono'")])
        if (gone) return
        t.attach(host)
        ro = new ResizeObserver(() => t.fitNow())
        ro.observe(host)
        target = await api.terminalTarget(deviceId)
        if (t.phase === 'idle' && online) go() // the first visit connects at once
      } catch (e) {
        problem = errorText(e)
      }
    })()
  })
  onDestroy(() => {
    gone = true
    ro?.disconnect()
    scheme.removeEventListener('change', retheme)
    t.detach()
  })
</script>

<form
  class="toolbar"
  onsubmit={(e) => {
    e.preventDefault()
    if (busy) t.disconnect()
    else go()
  }}
>
  <span class="state"><Led state={led} label={stateText} /><span class="title" title={stateText}>{stateText}</span></span>
  <label class="field">
    <span class="muted">User</span>
    <input bind:value={t.user} disabled={busy} autocomplete="off" spellcheck="false" size="8" aria-label="SSH user" />
  </label>
  <label class="field">
    <span class="muted">Port</span>
    <input bind:value={t.port} disabled={busy} type="number" min="1" max="65535" class="port" aria-label="SSH port" />
  </label>
  {#if askPassword}
    <label class="field">
      <span class="muted">Password</span>
      <input bind:value={t.password} type="password" autocomplete="off" size="12" aria-label="SSH password" />
    </label>
  {/if}
  <button class:primary={!busy} type="submit" disabled={!target || (!busy && !online)}>
    {#if busy}<Unplug size={16} strokeWidth={1.5} />Disconnect{:else}<Plug size={16} strokeWidth={1.5} />Connect{/if}
  </button>
  <span class="spacer"></span>
  <button type="button" class="quiet" onclick={() => (t.term.clear(), t.term.focus())} aria-label="Clear the screen" title="Clear the screen">
    <Eraser size={16} strokeWidth={1.5} />
  </button>
</form>

{#if problem}<p class="bad" role="alert">{problem}</p>{/if}

{#if t.keyChanged}
  <div class="card key" role="alert">
    <div class="card-head">
      <h2>The device shows another SSH key</h2>
      <p>
        That is expected after a factory reset, a firmware change or a new device at this address. It is also what it
        looks like when something sits between this app and the device. Trust the new key only if you know why it changed.
      </p>
    </div>
    <dl>
      <dt>Remembered</dt>
      <dd class="mono">{t.keyChanged.old}</dd>
      <dt>Shown now</dt>
      <dd class="mono">{t.keyChanged.new}</dd>
    </dl>
    <div class="row">
      <button class="primary" onclick={trust} disabled={trusting || !online}>Trust the new key and connect</button>
    </div>
  </div>
{/if}

<div class="screen card" bind:this={host}></div>

<p class="muted small">
  {#if t.newKey && t.phase === 'connected'}
    First connection: the device's key {t.fingerprint} is remembered now, and a different key later is refused.
  {:else if t.phase === 'connected'}
    Key {t.fingerprint} · Ctrl+C copies when text is selected · Ctrl+V pastes
  {:else if askPassword && t.auth}
    The device did not take this user and password. Type the password and connect again.
  {:else}
    The app connects to the device at {target?.host ?? 'its address'}; nothing else is reachable from here.
  {/if}
</p>

<style>
  .state {
    display: inline-flex;
    align-items: center;
    gap: 8px;
    min-width: 120px;
    max-width: 240px;
  }
  .title {
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .field {
    display: inline-flex;
    align-items: center;
    gap: 8px;
  }
  .field input {
    height: 36px;
  }
  .port {
    width: 84px;
  }
  .screen {
    height: max(360px, calc(100dvh - 330px));
    padding: 8px 4px 8px 12px;
    overflow: hidden;
  }
  /* In a window the screen takes whatever height the window has. */
  :global(.win-body) .screen {
    flex: 1 1 0;
    height: auto;
    min-height: 160px;
  }
  .screen :global(.term-host),
  .screen :global(.xterm) {
    height: 100%;
  }
  .screen :global(.xterm-viewport) {
    background: transparent !important;
  }
  .bad {
    color: var(--negative);
  }
  .small {
    font-size: 13px;
    overflow-wrap: anywhere; /* a key fingerprint is one long word */
  }
  .key dl {
    display: grid;
    grid-template-columns: max-content minmax(0, 1fr);
    gap: 4px 24px;
    margin-bottom: 16px;
    font-size: 13px;
  }
  .key dt {
    color: var(--text-3);
  }
  .key dd {
    overflow-wrap: anywhere;
  }
  .row {
    display: flex;
    gap: 8px;
  }
</style>
