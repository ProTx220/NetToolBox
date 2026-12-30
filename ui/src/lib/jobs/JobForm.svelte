<script lang="ts">
  // A new bulk job: what to do, on which devices, how carefully and when.
  import { onMount, untrack } from 'svelte'
  import { api, type Device, type DriverInfo, type Job, type JobSpec, type MaintenanceWindow, type SavedCommand } from '../api'
  import { compare, groupsOf, groupText, hasTag, inGroup, sitesOf, tagsOf } from '../fleet/fleet.svelte'
  import { own } from '../fleet/own.svelte'
  import { me } from '../me.svelte'
  import { router } from '../router.svelte'
  import { nextFor, uncovered } from '../updates/updates'
  import { kindText, plural } from './jobs'

  let {
    devices,
    drivers,
    chosen = null,
    like = null,
    template = like?.kind === 'template' ? { id: like.template ?? '', name: like.title } : null,
    what = 'command',
    given = null,
    onClose,
  }: {
    devices: Device[]
    drivers: DriverInfo[]
    chosen?: string[] | null // null: the form asks which
    like?: Job | null // the job to repeat
    template?: { id: string; name: string } | null // bring the devices to it, and nothing else
    what?: Job['kind'] // chosen to begin with
    given?: { driver: string; command: string } | null // a command that is written already
    onClose: () => void
  } = $props()

  let dialog: HTMLDialogElement
  // The page goes on refreshing under the form; the form keeps what it was opened with.
  const all = untrack(() => devices)
  const picked = untrack(() => (chosen ? all.filter((d) => chosen.includes(d.id)) : null))
  const sites = sitesOf(all)
  const groups = groupsOf(all)
  const tags = tagsOf(all)

  let where = $state('all') // all, s:<site>, g:<number of a group>, t:<tag>
  let driver = $state(untrack(() => given?.driver ?? ''))
  let kind = $state<Job['kind']>(untrack(() => (template ? 'template' : (like?.kind ?? what))))
  let command = $state(untrack(() => like?.command ?? given?.command ?? ''))
  let timeout = $state(untrack(() => like?.timeout || 60))
  let keep = $state(untrack(() => (like?.kind === 'firmware' ? !!like.keepSettings : true)))
  let backup = $state(untrack(() => (like ? !!like.backupFirst : !!template || what === 'firmware')))
  let undo = $state(untrack(() => (like ? !!like.undo : !!template || what === 'template')))
  let careful = $state(untrack(() => like?.careful ?? true))
  let ask = $state(untrack(() => like?.ask ?? false))
  let atOnce = $state(untrack(() => like?.atOnce ?? 5))
  let allowed = $state(untrack(() => like?.allowed ?? 0))
  let when = $state<'now' | 'windows' | 'later'>(untrack(() => (like?.windowed ? 'windows' : 'now')))
  let windows = $state<MaintenanceWindow[]>([])
  let start = $state('')
  let until = $state('')
  let saved = $state<SavedCommand[]>([])
  let savedId = $state('')
  let naming = $state(false)
  let name = $state('')
  let busy = $state(false)
  let error = $state('')

  const area = $derived(
    picked ??
      all.filter((d) => {
        const what = where.slice(2)
        if (where === 'all') return true
        if (where.startsWith('s:')) return (d.site ?? '') === what
        return where.startsWith('g:') ? inGroup(d, groups[+what]) : hasTag(d, what)
      }),
  )
  const kinds = $derived(drivers.filter((v) => area.some((d) => d.driver === v.id)))
  // A command is written for one kind of device; with several of them here the form asks which.
  const type = $derived(kinds.some((v) => v.id === driver) ? driver : (kinds[0]?.id ?? ''))
  const targets = $derived(kind === 'command' ? area.filter((d) => d.driver === type) : area)
  // Some of these devices can take a change back that cuts them off.
  const canUndo = $derived((kind === 'command' || kind === 'template') && targets.some((d) => drivers.find((v) => v.id === d.driver)?.undo))
  const fitting = $derived(saved.filter((c) => c.driver === type))
  const current = $derived(fitting.find((c) => c.id === savedId))
  const missing = $derived(uncovered(targets, windows))
  const opens = $derived([...new Set(targets.map((d) => d.site ?? ''))].map((s) => ({ site: s, next: nextFor(s, windows) })))
  const ready = $derived(
    targets.length > 0 && (kind !== 'command' || !!command.trim()) && (when !== 'later' || !!start) && (when !== 'windows' || !missing.length),
  )
  const tenth = $derived(Math.ceil(targets.length / 10))

  function pick(k: Job['kind']) {
    kind = k
    // A firmware update is worth a backup; a command mostly only reads.
    backup = k === 'firmware'
    undo = k === 'template'
  }

  function choose(w: typeof when) {
    when = w
    if (w === 'windows') ask = false // nobody is there at night to be asked
  }

  onMount(() => {
    dialog.showModal()
    api
      .updates()
      .then((u) => {
        windows = u.windows
        // Whoever comes to update firmware and has windows means them.
        if (!like && what === 'firmware' && !uncovered(targets, windows).length) choose('windows')
        if (!windows.length && when === 'windows') when = 'now'
      })
      .catch((e) => (error = (e as Error).message))
    api
      .commands()
      .then((l) => (saved = l))
      .catch((e) => (error = (e as Error).message))
  })

  async function act(f: () => Promise<void>) {
    busy = true
    error = ''
    try {
      await f()
    } catch (e) {
      error = (e as Error).message
    } finally {
      busy = false
    }
  }

  const keepCommand = () =>
    act(async () => {
      saved = await api.saveCommand({ name, driver: type, text: command })
      savedId = saved.find((c) => c.driver === type && c.name.toLowerCase() === name.trim().toLowerCase())?.id ?? ''
      naming = false
    })
  const dropCommand = () =>
    act(async () => {
      saved = await api.deleteCommand(savedId)
      savedId = ''
    })

  function submit(e: SubmitEvent) {
    e.preventDefault()
    act(async () => {
      const spec: JobSpec = {
        kind,
        title: kind === 'command' && current?.text === command.trim() ? current.name : '',
        devices: targets.toSorted((a, b) => compare(a.name, b.name)).map((d) => d.id),
        careful,
        ask: careful && ask,
        atOnce,
        allowed,
        backupFirst: backup,
        ...(canUndo && undo ? { undo } : {}),
        ...(kind === 'command' ? { command, timeout } : {}),
        ...(template ? { template: template.id } : {}),
        ...(kind === 'firmware' ? { keepSettings: keep } : {}),
        ...(when === 'windows' ? { windowed: true } : {}),
        ...(when === 'later' ? { start: new Date(start).toISOString() } : {}),
        ...(when === 'later' && until ? { until: new Date(until).toISOString() } : {}),
      }
      const j = await api.createJob(spec)
      dialog.close()
      router.go(`/jobs/${j.id}`)
    })
  }
</script>

<dialog class="sheet" bind:this={dialog} onclose={onClose} aria-labelledby="job-title">
  <form onsubmit={submit}>
    <h2 id="job-title">{template ? `Bring to “${template.name}”` : picked ? `Run on ${picked.length === 1 ? picked[0].name : plural(picked.length)}` : 'New job'}</h2>
    <div class="body">
      {#if !picked}
        <label class="field">
          <span>Devices</span>
          <select bind:value={where}>
            <option value="all">All devices ({all.length})</option>
            {#if sites.length}
              <optgroup label="Site">{#each sites as s (s)}<option value="s:{s}">{s}</option>{/each}</optgroup>
            {/if}
            {#if groups.length}
              <optgroup label="Group">{#each groups as g, i (i)}<option value="g:{i}">{groupText(g)}</option>{/each}</optgroup>
            {/if}
            {#if tags.length}
              <optgroup label="Tag">{#each tags as t (t)}<option value="t:{t}">{t}</option>{/each}</optgroup>
            {/if}
          </select>
        </label>
      {/if}

      {#if !template}<div class="segmented what" role="group" aria-label="What to do">
        {#each ['command', 'reboot', 'firmware'] as const as k (k)}
          <button type="button" aria-pressed={kind === k} onclick={() => pick(k)}>{kindText[k]}</button>
        {/each}
      </div>{/if}

      {#if kind === 'command'}
        {#if kinds.length > 1}
          <label class="field">
            <span>Written for</span>
            <select value={type} onchange={(e) => (driver = e.currentTarget.value)}>
              {#each kinds as v (v.id)}
                <option value={v.id}>{v.name} ({area.filter((d) => d.driver === v.id).length})</option>
              {/each}
            </select>
            <small>The other devices are left out.</small>
          </label>
        {/if}
        {#if fitting.length}
          <div class="field">
            <label for="job-saved">Saved commands</label>
            <div class="line">
              <select
                id="job-saved"
                value={current?.id ?? ''}
                onchange={(e) => {
                  savedId = e.currentTarget.value
                  if (current) command = current.text
                }}
              >
                <option value="">Choose one, or write below</option>
                {#each fitting as c (c.id)}<option value={c.id}>{c.name}</option>{/each}
              </select>
              {#if current && !me.limited}<button type="button" class="quiet" disabled={busy} onclick={dropCommand}>Forget it</button>{/if}
            </div>
          </div>
        {/if}
        <div class="field">
          <label for="job-command">Command</label>
          <textarea
            id="job-command"
            rows="4"
            spellcheck="false"
            autocapitalize="off"
            bind:value={command}
            placeholder={type === 'routeros' ? '/system identity print' : 'uptime'}
          ></textarea>
          <small>
            Sent over SSH with the saved login. {['name', 'site', 'group', 'host', ...own.list.map((f) => f.name)].map((n) => `{{${n}}}`).join(', ')} are filled in for each device.
          </small>
          {#if naming}
            <div class="line">
              <!-- svelte-ignore a11y_autofocus -->
              <input bind:value={name} placeholder="Name of the command" aria-label="Name of the command" autofocus />
              <button type="button" disabled={busy || !name.trim()} onclick={keepCommand}>Save</button>
              <button type="button" class="quiet" onclick={() => (naming = false)}>Cancel</button>
            </div>
          {:else if !me.limited && command.trim() && command.trim() !== current?.text}
            <div>
              <button
                type="button"
                class="quiet slim"
                onclick={() => {
                  name = current?.name ?? ''
                  naming = true
                }}>Save this command</button
              >
            </div>
          {/if}
        </div>
      {:else if kind === 'template'}
        <p class="muted">
          Each device is compared again, and only what differs is changed. If addresses, VLANs or firewall rules are among it, a device
          may stop answering here.
        </p>
      {:else if kind === 'firmware'}
        <p class="muted">Every device takes the newest version its own update server offers. Those that have it are skipped.</p>
        <label class="check"><input type="checkbox" bind:checked={keep} /><span>Keep the settings</span></label>
        {#if !keep}<p class="caution">The devices go back to factory settings and may not be reachable at their address any more.</p>{/if}
      {:else}
        <p class="muted">The job waits until each device is back.</p>
      {/if}

      <label class="check">
        <input type="checkbox" bind:checked={backup} />
        <span>Make a backup first<small>A device whose backup fails is left as it is</small></span>
      </label>
      {#if canUndo}
        <label class="check">
          <input type="checkbox" bind:checked={undo} />
          <span>
            Undo what cuts a device off
            <small>
              A MikroTik router that cannot be reached afterwards goes back to its former settings and restarts.
              {#if kind === 'command'}Leave this off for commands that restart the router or change its address.{/if}
            </small>
          </span>
        </label>
      {/if}

      <fieldset>
        <legend>Order</legend>
        {#if (kind === 'reboot' || kind === 'firmware') && targets.length > 1}
          <small>A device that feeds others or connects them goes after them, as far as the map knows.</small>
        {/if}
        <label class="check">
          <input type="radio" name="order" checked={careful} onchange={() => (careful = true)} />
          <span>
            Carefully
            <small>
              {targets.length > 12
                ? `One device, then ${tenth} more, then the other ${targets.length - 1 - tenth}`
                : 'One device, then a tenth of them, then the rest'}
            </small>
          </span>
        </label>
        {#if careful}
          <label class="check inner"><input type="checkbox" bind:checked={ask} /><span>Ask me before each next step</span></label>
        {/if}
        <label class="check">
          <input type="radio" name="order" checked={!careful} onchange={() => (careful = false)} />
          <span>All in one go</span>
        </label>
      </fieldset>

      <div class="numbers">
        <label class="field"><span>At once, at most</span><input type="number" min="1" max="50" bind:value={atOnce} required /></label>
        <label class="field"><span>Failures allowed</span><input type="number" min="0" max="1000" bind:value={allowed} required /></label>
        {#if kind === 'command'}
          <label class="field"><span>Seconds to wait</span><input type="number" min="5" max="3600" bind:value={timeout} required /></label>
        {/if}
      </div>
      <small>With more failures than allowed the job pauses and begins no other device until you say so.</small>

      <fieldset>
        <legend>When</legend>
        <div class="segmented what" role="group" aria-label="When">
          <button type="button" aria-pressed={when === 'now'} onclick={() => choose('now')}>Now</button>
          {#if windows.length}
            <button type="button" aria-pressed={when === 'windows'} onclick={() => choose('windows')}>In maintenance windows</button>
          {/if}
          <button type="button" aria-pressed={when === 'later'} onclick={() => choose('later')}>At a set time</button>
        </div>
      </fieldset>
      {#if when === 'windows'}
        {#if missing.length}
          <p class="caution">There is no window for {missing.join(', ')}. Leave these devices out, or have an administrator add one.</p>
        {:else}
          <small>
            {#if opens.length === 1}
              {opens[0].next?.open ? 'The window is open now.' : `The next one opens ${opens[0].next?.text}.`}
            {:else}
              {opens.map((x) => `${x.site || 'Without a site'}: ${x.next?.open ? 'open now' : x.next?.text}`).join('. ')}.
            {/if}
            What is not begun when a window ends waits for the next one. NetToolBox has to be running then.
          </small>
        {/if}
      {:else if when === 'later'}
        <div class="numbers">
          <label class="field"><span>Begin</span><input type="datetime-local" bind:value={start} required /></label>
          <label class="field"><span>No new device after</span><input type="datetime-local" bind:value={until} min={start} /></label>
        </div>
        <small>NetToolBox has to be running then. Times are those of this computer.</small>
      {/if}
    </div>
    <div class="foot">
      {#if error}<p class="error" role="alert">{error}</p>{/if}
      <footer>
        <span class="spacer"></span>
        <button type="button" class="quiet" onclick={() => dialog.close()}>Cancel</button>
        <button class="primary" disabled={busy || !ready}>
          {when !== 'now' ? 'Schedule for' : kind === 'reboot' ? 'Restart' : kind === 'firmware' ? 'Update' : kind === 'template' ? 'Change' : 'Run on'}
          {plural(targets.length)}
        </button>
      </footer>
    </div>
  </form>
</dialog>

<style>
  .what {
    align-self: flex-start;
    max-width: 100%;
  }
  textarea {
    font: 13px/20px var(--mono);
    color: var(--text);
    padding: 8px 12px;
    background: var(--raised);
    border: 1px solid var(--border);
    border-radius: var(--r-control);
    resize: vertical;
    min-height: 76px;
  }
  textarea:hover {
    border-color: var(--border-strong);
  }
  .line {
    display: flex;
    gap: 8px;
  }
  .line select,
  .line input {
    flex: 1;
    min-width: 0;
  }
  .line button {
    height: 36px;
  }
  .slim {
    margin-left: -12px;
  }
  .check span {
    display: flex;
    flex-direction: column;
  }
  fieldset {
    margin: 0;
    padding: 0;
    border: none;
    display: flex;
    flex-direction: column;
    gap: 10px;
  }
  legend {
    padding: 0 0 8px;
    font-weight: 500;
  }
  .inner {
    margin-left: 26px;
  }
  .numbers {
    display: grid;
    grid-template-columns: repeat(auto-fit, minmax(140px, 1fr));
    gap: 16px;
  }
  .numbers input {
    width: 100%;
    min-width: 0;
  }
  .numbers + small {
    margin-top: -8px;
  }
  .caution {
    color: var(--warning);
  }
</style>
