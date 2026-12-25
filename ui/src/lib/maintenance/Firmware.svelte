<script lang="ts">
  // Firmware: what is installed, what the vendor offers, and an upgrade from the server or from a file.
  // Nothing is flashed before the device has checked the image and the person has confirmed.
  import { onDestroy, untrack } from 'svelte'
  import { api, ApiError, errorText, type FirmwareImage, type FirmwareInfo } from '../api'
  import Confirm from '../Confirm.svelte'
  import FilePick from '../FilePick.svelte'
  import { bytes } from '../format'
  import Led from '../Led.svelte'
  import { live } from '../live.svelte'
  import Progress from './Progress.svelte'

  let {
    deviceId,
    online,
    name,
    fromFile = true,
  }: { deviceId: string; online: boolean; name: string; fromFile?: boolean } = $props()

  let info = $state<FirmwareInfo | null>(null)
  let image = $state<FirmwareImage | null>(null)
  let file = $state<File | null>(null)
  let keep = $state(true)
  let step = $state<'' | 'reading' | 'fetching' | 'sending' | 'checking'>('')
  let percent = $state<number | null>(null)
  let error = $state('')
  let asking = $state(false)
  let timer: ReturnType<typeof setTimeout> | undefined
  let gone = false

  const installable = $derived(!!image && image.present && image.valid && image.forThisDevice)
  const busy = $derived(step !== '')

  function fail(e: unknown) {
    error = errorText(e)
    step = ''
    percent = null
  }

  async function read() {
    step = 'reading'
    error = ''
    try {
      info = await api.firmware(deviceId, true)
      const p = await api.firmwareProgress(deviceId)
      if (p.state === 'running') return follow() // a download started earlier, maybe by someone else
      step = ''
    } catch (e) {
      fail(e)
    }
  }

  function follow() {
    step = 'fetching'
    percent ??= 0
    clearTimeout(timer)
    timer = setTimeout(async () => {
      if (gone) return
      try {
        const p = await api.firmwareProgress(deviceId)
        percent = p.percent
        if (p.state === 'running') follow()
        else if (p.state === 'done') await check()
        else if (p.state === 'failed') fail(new Error(`The download did not finish: ${p.text || 'failed'}`))
        else {
          step = ''
          percent = null
        }
      } catch (e) {
        fail(e)
      }
    }, 1000)
  }

  async function fetchFromServer() {
    error = ''
    if (info?.oneStep) return check()
    image = null
    percent = 0
    step = 'fetching'
    try {
      await api.firmwareAction(deviceId, 'fetch')
      follow()
    } catch (e) {
      fail(e)
    }
  }

  async function cancel() {
    clearTimeout(timer)
    try {
      await api.firmwareAction(deviceId, 'cancel')
      step = ''
      percent = null
    } catch (e) {
      fail(e)
    }
  }

  function take(i: FirmwareImage) {
    image = i
    keep = i.keepSettings
    step = ''
    percent = null
  }

  async function check() {
    step = 'checking'
    percent = null
    try {
      take(await api.firmwareVerify(deviceId))
      if (info?.oneStep && installable) asking = true
    } catch (e) {
      fail(e)
    }
  }

  async function send() {
    if (!file) return
    error = ''
    image = null
    step = 'sending'
    percent = 0
    try {
      take(
        await api.firmwareUpload(deviceId, file, (s) => {
          percent = s * 100
          if (s >= 1) percent = null // from here the backend sends it on to the device
        }),
      )
    } catch (e) {
      fail(e)
    }
  }

  async function discard() {
    try {
      await api.firmwareAction(deviceId, 'discard')
    } catch (e) {
      if (!(e instanceof ApiError)) return fail(e)
    }
    image = null
    file = null
  }

  async function upgrade() {
    await api.firmwareUpgrade(deviceId, !!image?.settingsKept || (keep && !!image?.keepSettings))
    live.expectRestart(deviceId)
    image = null
    file = null
  }

  // Read on opening, and again when the device is back from a restart.
  $effect(() => {
    if (online && deviceId) untrack(read)
  })
  onDestroy(() => {
    gone = true
    clearTimeout(timer)
  })

  const checks = $derived.by(() => {
    if (!image) return []
    if (image.unchecked) {
      // The device checks it only while installing: say what is known, nothing more.
      return [
        image.newer
          ? { state: 'on' as const, text: 'Newer than the installed one' }
          : { state: 'warn' as const, text: 'Not newer than the installed one' },
      ]
    }
    const c: { state: 'on' | 'warn' | 'fault'; text: string }[] = [
      image.valid
        ? { state: 'on', text: 'A valid firmware image' }
        : { state: 'fault', text: 'Not a valid firmware image' },
      image.forThisDevice
        ? { state: 'on', text: 'Made for this device' }
        : { state: 'fault', text: 'Made for another device' },
      image.signed ? { state: 'on', text: 'Signed by the vendor' } : { state: 'warn', text: 'Not signed by the vendor' },
      image.newer
        ? { state: 'on', text: 'Newer than the installed one' }
        : { state: 'warn', text: 'Not newer than the installed one' },
    ]
    if (image.passwordWarning) c.push({ state: 'warn', text: 'The device will ask for a new password after the upgrade' })
    return c
  })
</script>

<section class="card">
  <div class="card-head">
    <h2>Firmware</h2>
    <p>Installed version and upgrades</p>
  </div>

  <dl class="facts">
    <div><dt>Installed</dt><dd class="mono">{info?.installed ?? '—'}</dd></div>
    {#if info?.channel}<div><dt>Channel</dt><dd>{info.channel}</dd></div>{/if}
    {#if info?.buildDate}<div><dt>Built</dt><dd class="mono">{info.buildDate}</dd></div>{/if}
    <div>
      <dt>Latest</dt>
      <dd>
        {#if info?.latest}
          <span class="mono">{info.latest}</span>{#if info.latestSize}<span class="muted">{` · ${bytes(info.latestSize)}`}</span>{/if}
          {#if !info.updateAvailable}<span class="muted">{' · installed'}</span>{/if}
        {:else}—{/if}
      </dd>
    </div>
    {#if info?.stable && info.stable !== info.latest}
      <div><dt>Stable</dt><dd class="mono">{info.stable}</dd></div>
    {/if}
  </dl>
  {#if info?.note}<p class="muted note">{info.note}</p>{/if}
  {#if info?.serverError}<p class="muted note">No answer about updates: {info.serverError}</p>{/if}

  {#if step === 'fetching'}
    <div class="block">
      <Progress text="The device is downloading the update" {percent} />
      <button onclick={cancel}>Cancel download</button>
    </div>
  {:else if step === 'sending'}
    <div class="block"><Progress text={percent === null ? 'Sending the image to the device' : 'Uploading the image'} {percent} /></div>
  {:else if step === 'checking'}
    <div class="block"><Progress text="The device is checking the image" /></div>
  {:else if image}
    <div class="block">
      <h3>{image.version || file?.name || 'Firmware image'}{#if image.size}<span class="muted">{` · ${bytes(image.size)}`}</span>{/if}</h3>
      <ul>
        {#each checks as c (c.text)}<li><Led state={c.state} label={c.state} />{c.text}</li>{/each}
      </ul>
      {#if image.unchecked && image.message}<p class="muted small">{image.message}</p>{/if}
      {#if installable && !image.settingsKept}
        <label class="check">
          <input type="checkbox" bind:checked={keep} disabled={!image.keepSettings} />
          <span>
            Keep the settings
            {#if !image.keepSettings}<small>This image cannot keep them: the device starts with defaults</small>{/if}
          </span>
        </label>
      {/if}
      <div class="row">
        {#if installable}<button class="primary" disabled={!online} onclick={() => (asking = true)}>Upgrade</button>{/if}
        <button onclick={discard}>{info?.oneStep ? 'Not now' : 'Discard image'}</button>
      </div>
    </div>
  {:else}
    <div class="block">
      <div class="row">
        {#if info?.updateAvailable}
          <button class="primary" disabled={!online || busy} onclick={fetchFromServer}>Update to {info.latest}</button>
        {/if}
        <button disabled={!online || busy} onclick={read}>{step === 'reading' ? 'Checking' : 'Check for updates'}</button>
      </div>
      {#if fromFile}
        <div class="row from-file">
          <FilePick bind:file label="Choose image file" accept=".bin,.img" disabled={!online || busy} />
          {#if file}<button class="primary" disabled={!online || busy} onclick={send}>Upload and check</button>{/if}
        </div>
      {/if}
    </div>
  {/if}
  {#if error}<p class="bad" role="alert">{error}</p>{/if}
</section>

{#if asking && image}
  <Confirm
    title="Upgrade {name}?"
    text="{info?.installed ?? 'The installed firmware'} is replaced by {image.version || 'this image'}. {keep
      ? 'The settings are kept.'
      : 'All settings are lost, and the device may come up at another address.'} The device restarts; do not cut its power."
    action="Upgrade"
    danger={!keep}
    onConfirm={upgrade}
    onClose={() => (asking = false)}
  />
{/if}

<style>
  /* One height for the buttons that stand next to each other */
  .row button {
    height: 36px;
  }
  .note {
    margin-top: 12px;
    font-size: 13px;
  }
  .small {
    font-size: 13px;
  }
  .block {
    margin-top: 16px;
    padding-top: 16px;
    border-top: 1px solid var(--border);
    display: flex;
    flex-direction: column;
    gap: 12px;
  }
  .block > button {
    align-self: flex-start;
  }
  h3 {
    font-size: 14px;
    font-weight: 500;
  }
  ul {
    margin: 0;
    padding: 0;
    list-style: none;
    display: flex;
    flex-direction: column;
    gap: 8px;
  }
  li {
    display: flex;
    align-items: center;
    gap: 10px;
  }
  .row {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 8px;
  }
  .check {
    display: flex;
    gap: 10px;
    align-items: flex-start;
  }
  .check input {
    width: 16px;
    height: 16px;
    margin: 2px 0 0;
    accent-color: var(--accent);
  }
  .check span {
    display: flex;
    flex-direction: column;
  }
  small {
    color: var(--text-3);
    font-size: 12px;
    line-height: 16px;
  }
  .bad {
    margin-top: 12px;
    color: var(--negative);
  }
</style>
