<script lang="ts">
  import { onMount, untrack } from 'svelte'
  import { api, typeName, type DriverInfo, type PolicyKind, type PolicyRule } from '../api'
  import { KINDS, REACH, SERVICES } from './policy'

  let {
    rule,
    drivers,
    sites,
    onSaved,
    onClose,
  }: { rule: PolicyRule | null; drivers: DriverInfo[]; sites: string[]; onSaved: () => void; onClose: () => void } = $props()

  let dialog: HTMLDialogElement
  const p = untrack(() => rule)
  let kind = $state<PolicyKind>(p?.kind ?? 'service')
  let services = $state<string[]>([...(p?.services ?? [])])
  let reach = $state(p?.reach ?? 'off')
  let days = $state(p?.days ?? 7)
  let version = $state(p?.version ?? '')
  let score = $state(p?.score ?? 9)
  let types = $state<string[]>([...(p?.drivers ?? [])])
  let only = $state<string[]>([...(p?.sites ?? [])])
  let busy = $state(false)
  let error = $state('')

  const offered = $derived([...new Set([...sites, ...(p?.sites ?? [])])])
  const ready = $derived(kind === 'service' ? services.length > 0 : kind === 'version' ? !!version.trim() && types.length === 1 : true)
  onMount(() => dialog.showModal())

  const flip = (list: string[], x: string) => (list.includes(x) ? list.filter((y) => y !== x) : [...list, x])

  let before: string[] | undefined // a version needs one type; the other kinds get back what was chosen
  // The number we suggested goes with the kind, one somebody wrote stays.
  function choose(next: PolicyKind) {
    const usual = (k: PolicyKind) => (k === 'update' ? 60 : 7)
    if (days === usual(kind)) days = usual(next)
    if (next === 'version') {
      before = types
      if (types.length !== 1) types = [drivers[0]?.id].filter(Boolean)
    } else if (kind === 'version' && before) types = before
    kind = next
  }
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
    const r: PolicyRule = { id: p?.id ?? '', kind, sites: [...only], drivers: [...types] }
    if (kind === 'service') Object.assign(r, { services: [...services], reach })
    if (kind === 'backup' || kind === 'update') r.days = days
    if (kind === 'version') r.version = version
    if (kind === 'weakness') r.score = score
    act(() => api.savePolicyRule(r))
  }
</script>

{#snippet pick(name: string, all: [string, string][], chosen: string[], set: (x: string[]) => void, help = '')}
  <fieldset>
    <legend>{name}</legend>
    <div class="picks">
      {#each all as [id, text] (id)}
        <label class="check"><input type="checkbox" checked={chosen.includes(id)} onchange={() => set(flip(chosen, id))} />{text}</label>
      {/each}
    </div>
    {#if help}<small>{help}</small>{/if}
  </fieldset>
{/snippet}

<dialog class="sheet" bind:this={dialog} onclose={onClose} aria-labelledby="rule-title">
  <form onsubmit={save}>
    <h2 id="rule-title">{p ? 'Change the rule' : 'Add a rule'}</h2>
    <div class="body">
      <label class="field">
        <span>The rule asks for</span>
        <select value={kind} onchange={(e) => choose(e.currentTarget.value as PolicyKind)}>
          {#each Object.entries(KINDS) as [k, t] (k)}<option value={k}>{t}</option>{/each}
        </select>
      </label>
      {#if kind === 'service'}
        {@render pick('These services', SERVICES, services, (x) => (services = x))}
        <label class="field">
          <span>They have to be</span>
          <select bind:value={reach}>
            {#each Object.entries(REACH) as [k, t] (k)}<option value={k}>{t}</option>{/each}
          </select>
          <small>By the settings and the firewall of the device, as shown under Updates, Open services.</small>
        </label>
      {:else if kind === 'backup'}
        <label class="field"><span>Not older than, days</span><input type="number" min="1" max="3650" bind:value={days} required /></label>
      {:else if kind === 'update'}
        <label class="field">
          <span>Within, days</span><input type="number" min="1" max="3650" bind:value={days} required />
          <small>Counted from the day NetToolBox first saw the new version.</small>
        </label>
      {:else if kind === 'version'}
        <label class="field">
          <span>Type of device</span>
          <select value={types[0]} onchange={(e) => (types = [e.currentTarget.value])} required>
            {#each drivers as d (d.id)}<option value={d.id}>{typeName(drivers, d.id)}</option>{/each}
          </select>
        </label>
        <label class="field"><span>This version or newer</span><input bind:value={version} maxlength="60" placeholder="7.16.2" required /></label>
      {:else if kind === 'weakness'}
        <label class="field">
          <span>Not rated this or higher</span><input type="number" min="0.1" max="10" step="0.1" bind:value={score} required />
          <small>From 0.1 to 10. One that is used in attacks breaks the rule at any rating; one that was set aside does not.</small>
        </label>
      {:else}
        <p class="muted">Every template that is watched for a device counts for it.</p>
      {/if}
      {#if kind !== 'version'}
        {@render pick('Types of devices', drivers.map((d) => [d.id, typeName(drivers, d.id)]), types, (x) => (types = x), types.length ? 'Only these types.' : 'None chosen: all types.')}
      {/if}
      {#if offered.length}
        {@render pick('Sites', offered.map((s) => [s, s]), only, (x) => (only = x), only.length ? 'Only these sites.' : 'None chosen: all devices.')}
      {/if}
    </div>
    <div class="foot">
      {#if error}<p class="error" role="alert">{error}</p>{/if}
      <footer>
        {#if p}<button type="button" class="danger" disabled={busy} onclick={() => act(() => api.deletePolicyRule(p.id))}>Remove</button>{/if}
        <span class="spacer"></span>
        <button type="button" class="quiet" onclick={() => dialog.close()}>Cancel</button>
        <button class="primary" disabled={busy || !ready}>Save</button>
      </footer>
    </div>
  </form>
</dialog>

<style>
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
  .picks {
    display: grid;
    grid-template-columns: repeat(auto-fill, minmax(180px, 1fr));
    gap: 8px 16px;
  }
</style>
