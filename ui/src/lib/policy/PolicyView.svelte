<script lang="ts">
  import { onMount } from 'svelte'
  import { Download, FileText, Pencil, Plus } from '@lucide/svelte'
  import { api, typeName, type Device, type DriverInfo, type Policy, type PolicyDevice, type PolicyResult, type PolicyRule, type PolicyState } from '../api'
  import AsideDialog from '../AsideDialog.svelte'
  import { saveCsv } from '../csv'
  import { sitesOf } from '../fleet/fleet.svelte'
  import { dateTime } from '../format'
  import Led from '../Led.svelte'
  import { me } from '../me.svelte'
  import { link } from '../router.svelte'
  import { COMMON, LIGHT, place, STATE } from './policy'
  import RuleForm from './RuleForm.svelte'

  let { devices, drivers }: { devices: Device[]; drivers: DriverInfo[] } = $props()

  const FEW = 20
  const admin = me.can('admin') && !me.limited
  let p = $state.raw<Policy | null>(null)
  let error = $state('')
  let busy = $state(false)
  let site = $state('*') // '*' all, '' without one
  let show = $state<'' | PolicyState>('')
  let only = $state('') // a rule
  let all = $state(false)
  let editing = $state<{ rule: PolicyRule | null } | null>(null)
  let excusing = $state<{ d: PolicyDevice; r: PolicyResult } | null>(null)
  let asked = 0

  const sites = $derived(sitesOf(devices))
  const chosen = $derived(site === '*' ? [] : [site])
  const rules = $derived(new Map(p?.rules.map((r) => [r.id, r]) ?? []))
  const found = $derived(
    (p?.devices ?? [])
      .map((d) => ({ d, results: d.results.filter((r) => (!show || r.state === show) && (!only || r.rule === only)) }))
      .filter((x) => x.results.length),
  )
  const keepers = $derived(p?.devices.filter((d) => d.state === 'kept' && !d.results.length) ?? [])

  async function load() {
    const mine = ++asked
    try {
      const x = await api.policy(chosen)
      if (mine !== asked) return
      p = x
      error = ''
      if (only && !x.rules.some((r) => r.id === only)) only = ''
    } catch (e) {
      if (mine === asked) error = (e as Error).message
    }
  }
  onMount(() => {
    load()
    const t = setInterval(() => !document.hidden && load(), 20_000)
    return () => clearInterval(t)
  })

  async function act(f: () => Promise<unknown>) {
    busy = true
    let failed = ''
    try {
      await f()
    } catch (e) {
      failed = (e as Error).message
    }
    await load()
    if (failed) error = failed
    busy = false
  }
  const start = () =>
    act(async () => {
      for (const c of COMMON) await api.savePolicyRule(c.rule)
    })
  const again = (d: PolicyDevice, r: PolicyResult) => act(() => api.exceptPolicyRule(r.rule, { device: d.id, on: false, note: '' }))

  function csv() {
    if (!p) return
    saveCsv(
      `policy-${new Date().toLocaleDateString('sv-SE')}`,
      ['Device', 'Site', 'Rule', 'Result', 'Details', 'Exception'],
      p.devices.flatMap((d) =>
        d.results.length
          ? d.results.map((r) => [d.name, d.site ?? '', rules.get(r.rule)?.title ?? '', STATE[r.state], r.text, r.except?.note ?? ''])
          : [[d.name, d.site ?? '', '', STATE[d.state], '', '']],
      ),
    )
  }
  const about = (r: PolicyRule) =>
    [r.drivers?.map((x) => typeName(drivers, x)).join(', '), r.sites?.join(', ')].filter(Boolean).join('; ') || 'All devices'
</script>

{#snippet add()}
  <button class="primary" onclick={() => (editing = { rule: null })}><Plus size={16} strokeWidth={1.5} />Add a rule</button>
{/snippet}

{#if error}<p class="bad" role="alert">{error}</p>{/if}

{#if !p}
  {#if !error}<p class="muted">Loading</p>{/if}
{:else if !p.rules.length}
  <div class="card empty">
    <h2>There are no rules yet</h2>
    {#if admin}
      <p>Say what every device has to keep, and see here which do not. These suit most networks, and each can be changed later:</p>
      <ul>
        {#each COMMON as c (c.text)}<li>{c.text}</li>{/each}
      </ul>
      <div class="buttons">
        <button class="primary" disabled={busy} onclick={start}>Start with these</button>
        <button disabled={busy} onclick={() => (editing = { rule: null })}>Write my own</button>
      </div>
    {:else}
      <p>An administrator sets them.</p>
    {/if}
  </div>
{:else}
  <div class="toolbar">
    {#if sites.length}
      <select bind:value={site} onchange={load} aria-label="Site">
        <option value="*">All sites</option>
        {#each sites as s (s)}<option value={s}>{s}</option>{/each}
        {#if devices.some((d) => !d.site)}<option value="">No site</option>{/if}
      </select>
    {/if}
    <span class="spacer"></span>
    <button class="quiet" onclick={csv}><Download size={16} strokeWidth={1.5} />CSV</button>
    <button disabled={busy} onclick={() => act(() => api.policyFile(chosen))} title="One file to send or to print"><FileText size={16} strokeWidth={1.5} />Save report</button>
    {#if admin}{@render add()}{/if}
  </div>

  <section class="card">
    <div class="stats">
      <div class="stat"><span class="label">Keep the policy</span><span class="figure">{p.count.kept}</span><span class="note">of {p.devices.length} device{p.devices.length === 1 ? '' : 's'}</span></div>
      <div class="stat"><span class="label">Break it</span><span class="figure">{p.count.broken}</span><span class="note">At least one rule</span></div>
      <div class="stat"><span class="label">Cannot tell</span><span class="figure">{p.count.unknown}</span><span class="note">Not read, or it does not say</span></div>
      <div class="stat"><span class="label">Without a rule</span><span class="figure">{p.count.none ?? 0}</span><span class="note">No rule is about them</span></div>
    </div>
  </section>

  <section class="card list">
    <h2>Rules</h2>
    <div class="table-wrap">
      <table class="data">
        <thead><tr><th>Rule</th><th class="num">Broken</th><th class="num late">Cannot tell</th><th class="num late">Exceptions</th><th class="num late">Kept</th>{#if admin}<th><span class="sr">Change</span></th>{/if}</tr></thead>
        <tbody>
          {#each p.rules as r (r.id)}
            <tr class:chosen={only === r.id}>
              <td class="wrap">
                <button class="name" aria-pressed={only === r.id} title="Show only this rule below" onclick={() => (only = only === r.id ? '' : r.id)}>{r.title}</button>
                <div class="sub">{about(r)}</div>
              </td>
              <td class="num" class:bad={r.count.broken}>{r.count.broken}</td>
              <td class="num late">{r.count.unknown}</td><td class="num late">{r.count.excepted}</td><td class="num late">{r.count.kept}</td>
              {#if admin}<td class="end"><button class="quiet icon" aria-label="Change the rule: {r.title}" title="Change" onclick={() => (editing = { rule: r })}><Pencil size={16} strokeWidth={1.5} /></button></td>{/if}
            </tr>
          {/each}
        </tbody>
      </table>
    </div>
  </section>

  <section class="card list">
    <div class="head">
      <h2>Devices</h2>
      <select bind:value={only} aria-label="Rule">
        <option value="">All rules</option>
        {#each p.rules as r (r.id)}<option value={r.id}>{r.title}</option>{/each}
      </select>
      <select bind:value={show} aria-label="Result">
        <option value="">All but kept</option>
        <option value="broken">Broken</option>
        <option value="unknown">Cannot tell</option>
        <option value="excepted">Exceptions</option>
      </select>
    </div>
    {#if !found.length}
      <p class="muted">{show || only ? 'No device has such a result.' : 'Nothing is broken, and nothing is unclear.'}</p>
    {/if}
    <ul class="devices">
      {#each all ? found : found.slice(0, FEW) as { d, results } (d.id)}
        <li>
          <div class="who"><a class="name" href="/devices/{d.id}" onclick={link}>{d.name}</a>{#if d.site}<div class="sub">{d.site}</div>{/if}</div>
          <ul>
            {#each results as r (r.rule)}
              {@const rule = rules.get(r.rule)}
              {@const to = rule && place(rule.kind, d.id, r)}
              <li class="result">
                <span class="light"><Led state={LIGHT[r.state]} label={STATE[r.state]} /></span>
                <div class="text" class:muted={r.state === 'excepted'}>
                  {#if to}<a href={to} onclick={link}>{r.text}</a>{:else}{r.text}{/if}
                  <div class="sub">{rule?.title}</div>
                  {#if r.except}<div class="sub">Exception{r.except.by ? ` by ${r.except.by}` : ''}, {dateTime(r.except.at)}: {r.except.note}</div>{/if}
                </div>
                {#if admin && r.except}
                  <button class="quiet" disabled={busy} onclick={() => again(d, r)}>Count it again</button>
                {:else if admin}
                  <button class="quiet" onclick={() => (excusing = { d, r })} aria-label="Make an exception for {d.name}: {rule?.title}">Make an exception</button>
                {/if}
              </li>
            {/each}
          </ul>
        </li>
      {/each}
    </ul>
    {#if found.length > FEW}<button class="quiet more" onclick={() => (all = !all)}>{all ? 'Show fewer' : `Show all ${found.length}`}</button>{/if}
    {#if keepers.length && !show && !only}
      <p class="muted">
        Every rule is kept by {#each keepers.slice(0, FEW) as d, i (d.id)}{i ? ', ' : ''}<a href="/devices/{d.id}" onclick={link}>{d.name}</a>{/each}{keepers.length > FEW ? ` and ${keepers.length - FEW} more` : ''}.
      </p>
    {/if}
  </section>
{/if}

{#if editing}
  <RuleForm rule={editing.rule} {drivers} {sites} onSaved={load} onClose={() => (editing = null)} />
{/if}
{#if excusing}
  {@const x = excusing}
  <AsideDialog
    name={x.d.name}
    title="Make an exception for {x.d.name}"
    action="Make an exception"
    help="{rules.get(x.r.rule)?.title}. It may break this rule from now on; the report names the exception and the reason."
    example="Will be replaced in January"
    save={(b) => api.exceptPolicyRule(x.r.rule, { device: x.d.id, on: true, note: b.note })}
    onSaved={load}
    onClose={() => (excusing = null)}
  />
{/if}

<style>
  .list {
    padding: 8px;
  }
  .list h2 {
    padding: 12px 12px 4px;
    font-size: 15px;
    line-height: 20px;
    font-weight: 500;
  }
  .list > p {
    padding: 8px 12px;
    font-size: 13px;
  }
  .head {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 8px;
    padding-right: 12px;
  }
  .head h2 {
    margin-right: auto;
  }
  .head select {
    height: 36px;
    max-width: 280px;
  }
  .data td {
    height: 44px;
  }
  .data td.wrap {
    white-space: normal;
    overflow-wrap: anywhere;
    padding-block: 8px;
  }
  .chosen td {
    background: var(--raised);
  }
  .icon {
    width: 36px;
    padding: 0;
  }
  .devices,
  .devices ul {
    list-style: none;
    margin: 0;
    padding: 0;
  }
  .devices > li {
    display: grid;
    grid-template-columns: minmax(96px, 168px) minmax(0, 1fr);
    gap: 4px 16px;
    margin: 0 12px;
    padding: 12px 0;
    border-top: 1px solid var(--border);
  }
  .devices > li:first-child {
    border-top: none;
  }
  .who {
    padding-top: 8px;
    overflow-wrap: anywhere;
  }
  .result {
    display: flex;
    align-items: flex-start;
    gap: 12px;
  }
  .result .text {
    flex: 1;
    min-width: 0;
    padding: 8px 0;
    overflow-wrap: anywhere;
  }
  .result button {
    flex: none;
  }
  .light {
    display: flex;
    align-items: center;
    height: 36px;
  }
  .list a {
    color: inherit;
    text-decoration: none;
  }
  .list p a,
  .list a:hover,
  button.name:hover {
    text-decoration: underline;
  }
  button.name {
    all: unset;
    cursor: pointer;
  }
  button.name:focus-visible {
    outline: 2px solid var(--accent);
    outline-offset: 2px;
    border-radius: 4px;
  }
  .sub {
    color: var(--text-3);
    font-size: 13px;
    line-height: 18px;
  }
  .more {
    margin: 8px 0 0 4px;
  }
  .empty h2 {
    font-size: 18px;
    font-weight: 500;
    color: var(--text);
  }
  .empty p,
  .empty ul {
    max-width: 52ch;
  }
  .empty ul {
    margin: 0;
    padding-left: 20px;
    text-align: left;
    color: var(--text);
  }
  .buttons {
    display: flex;
    flex-wrap: wrap;
    justify-content: center;
    gap: 8px;
  }
  .bad {
    color: var(--negative);
  }
  @media (max-width: 640px) {
    .late {
      display: none;
    }
    .stats {
      grid-template-columns: repeat(2, minmax(0, 1fr));
    }
    .devices > li {
      grid-template-columns: minmax(0, 1fr);
    }
    .result {
      flex-wrap: wrap;
      column-gap: 12px;
    }
    .result .text {
      flex-basis: calc(100% - 20px);
    }
    .result button {
      margin-left: 8px;
    }
  }
</style>
