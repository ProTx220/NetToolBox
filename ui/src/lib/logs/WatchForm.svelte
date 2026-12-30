<script lang="ts">
  import { onMount, untrack } from 'svelte'
  import { api, type Device, type Group, type LogTrial, type LogWatch } from '../api'
  import PlacePick from '../fleet/PlacePick.svelte'
  import TagInput from '../fleet/TagInput.svelte'
  import { groupsOf, sitesOf, tagsOf } from '../fleet/fleet.svelte'
  import { dateTime } from '../format'

  let { watch: given, devices, onSaved, onClose }: { watch: LogWatch | null; devices: Device[]; onSaved: () => void; onClose: () => void } = $props()

  let dialog: HTMLDialogElement
  const w = untrack(() => given)
  let name = $state(w?.name ?? '')
  let text = $state(w?.text ?? '')
  let level = $state(w?.level ?? '')
  let except = $state(w?.except ?? '')
  let only = $state<string[]>([...(w?.sites ?? [])])
  let groups = $state<Group[]>([...(w?.groups ?? [])])
  let tags = $state<string[]>([...(w?.tags ?? [])])
  let several = $state((w?.count ?? 0) > 1)
  let count = $state((w?.count ?? 0) > 1 ? w!.count! : 5)
  let within = $state(w?.within || 10)
  let quiet = $state(w?.quiet ?? 30)
  let on = $state(!w?.off)
  let busy = $state(false)
  let error = $state('')
  let trial = $state<LogTrial | null>(null)

  const names = $derived(new Map(devices.map((d) => [d.id, d.name])))
  const offered = $derived(sitesOf(devices).length + groupsOf(devices).length + only.length + groups.length > 0)

  onMount(() => dialog.showModal())

  async function act(f: () => Promise<unknown>) {
    busy = true
    error = ''
    try {
      await f()
      onSaved()
      dialog.close()
    } catch (e) {
      error = (e as Error).message
    } finally {
      busy = false
    }
  }
  function save(e: SubmitEvent) {
    e.preventDefault()
    act(() => api.saveLogWatch(input()))
  }
  const input = (): LogWatch => ({
    id: w?.id ?? '',
    name,
    text,
    except,
    level,
    sites: [...only],
    groups: [...groups],
    tags: [...tags],
    count: several ? count : 0,
    within: several ? within : 0,
    quiet,
    off: !on,
  })

  async function tryIt() {
    busy = true
    error = ''
    trial = null
    try {
      trial = await api.tryLogWatch(input())
    } catch (e) {
      error = (e as Error).message
    } finally {
      busy = false
    }
  }
  // What was tried is not what stands in the form any more.
  $effect(() => {
    void [text, except, level, only, groups, tags, several, count, within, quiet]
    untrack(() => (trial = null))
  })
  const some = (n: number, one: string, more: string) => (n === 0 ? `no ${more}` : n === 1 ? `1 ${one}` : `${n} ${more}`)
</script>

<dialog class="sheet" bind:this={dialog} onclose={onClose} aria-labelledby="watch-title">
  <form onsubmit={save}>
    <h2 id="watch-title">{w ? 'Alert on a text' : 'New alert on a text'}</h2>
    <div class="body">
      <label class="field"><span>Name</span><input bind:value={name} maxlength="60" placeholder="Failed logins" required /></label>
      <label class="field">
        <span>Texts in the message or its program</span>
        <textarea bind:value={text} rows="2" spellcheck="false" placeholder="login failure" required={!level}></textarea>
        <small>One on a line; any of them is enough. Upper and lower case are the same. The program of SNMP traps is “trap”.</small>
      </label>
      <label class="field">
        <span>But not with one of these</span>
        <textarea bind:value={except} rows="2" spellcheck="false" placeholder="from 10.0.0.5"></textarea>
      </label>
      <label class="field">
        <span>Level</span>
        <select bind:value={level}>
          <option value="">Any</option>
          <option value="warning">Warnings and errors</option>
          <option value="error">Only errors</option>
        </select>
      </label>
      {#if offered}
        <fieldset>
          <legend>Only these sites and groups</legend>
          <PlacePick {devices} bind:sites={only} bind:groups />
          {#if !only.length && !groups.length}<small>None chosen: all devices</small>{/if}
        </fieldset>
      {/if}
      <div class="field">
        <label for="watch-tags">Only devices with one of these tags</label>
        <TagInput id="watch-tags" bind:tags known={tagsOf(devices)} placeholder="All devices" />
      </div>
      <div class="field">
        <label class="check"><input type="checkbox" bind:checked={several} />Only when it comes several times</label>
        {#if several}
          <p class="times">
            <input type="number" min="2" max="1000" bind:value={count} required aria-label="Messages" /> messages of one device within
            <input type="number" min="1" max="1440" bind:value={within} required aria-label="Minutes" /> minutes
          </p>
        {/if}
      </div>
      <label class="field">
        <span>Pause, minutes</span>
        <input type="number" min="1" max="10080" bind:value={quiet} required />
        <small>After an alert the same device raises no other one with this text for so long.</small>
      </label>
      <label class="check"><input type="checkbox" bind:checked={on} />On</label>
    </div>
    <div class="foot">
      {#if trial}
        <div class="trial" role="status">
          <p>
            {trial.since ? `Since ${dateTime(trial.since)}` : `In the last ${trial.days} days`}:
            <strong>{some(trial.alerts, 'alert', 'alerts')}</strong> from {some(trial.matches, 'message', 'messages')}.
          </p>
          {#if trial.entries.length}
            <ul>
              {#each trial.entries.slice(0, 3) as e (e.id)}
                <li title={e.text}><span class="muted">{dateTime(e.time)}, {names.get(e.device) ?? 'a device'}:</span> {e.text}</li>
              {/each}
            </ul>
          {/if}
        </div>
      {/if}
      {#if error}<p class="error" role="alert">{error}</p>{/if}
      <footer>
        {#if w}<button type="button" class="danger" disabled={busy} onclick={() => act(() => api.deleteLogWatch(w.id))}>Remove</button>{/if}
        <button type="button" disabled={busy || (!text.trim() && !level)} onclick={tryIt}>Try on past messages</button>
        <span class="spacer"></span>
        <button type="button" class="quiet" onclick={() => dialog.close()}>Cancel</button>
        <button class="primary" disabled={busy || !name.trim() || (!text.trim() && !level)}>Save</button>
      </footer>
    </div>
  </form>
</dialog>

<style>
  textarea {
    font: 13px/20px var(--mono);
    color: var(--text);
    padding: 8px 12px;
    background: var(--raised);
    border: 1px solid var(--border);
    border-radius: var(--r-control);
    resize: vertical;
    min-height: 58px;
  }
  textarea:hover {
    border-color: var(--border-strong);
  }
  .field label.check {
    font-weight: 400;
  }
  .times {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 8px;
    padding-left: 26px;
  }
  .times input {
    width: 80px;
  }
  footer {
    flex-wrap: wrap;
  }
  .trial {
    padding: 16px 24px 0;
  }
  .trial strong {
    font-weight: 500;
  }
  .trial ul {
    list-style: none;
    margin: 4px 0 0;
    padding: 0;
    font-size: 13px;
    line-height: 18px;
  }
  .trial li {
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  fieldset {
    margin: 0;
    padding: 0;
    border: none;
    display: flex;
    flex-direction: column;
    gap: 8px;
  }
  legend {
    padding: 0 0 8px;
    font-weight: 500;
  }
</style>
