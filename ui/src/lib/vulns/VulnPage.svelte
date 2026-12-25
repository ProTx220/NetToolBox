<script lang="ts">
  // One device with all that is known against its firmware, or one vulnerability with all devices that have it.
  import { onMount } from 'svelte'
  import { ArrowLeft, ChevronDown, ChevronRight, CircleArrowUp } from '@lucide/svelte'
  import { api, type Device, type DriverInfo, type Vulns } from '../api'
  import AsideDialog from '../AsideDialog.svelte'
  import { dateTime } from '../format'
  import JobForm from '../jobs/JobForm.svelte'
  import { plural } from '../jobs/jobs'
  import Led from '../Led.svelte'
  import { me } from '../me.svelte'
  import { link } from '../router.svelte'
  import { fixText, rating, setAside, standings, vulns } from './vulns'
  import VulnText from './VulnText.svelte'

  let { id, devices, drivers }: { id: string; devices: Device[]; drivers: DriverInfo[] } = $props()

  let o = $state<Vulns | null>(null)
  let error = $state('')
  let updating = $state<string[] | null>(null)
  let aside = $state<{ id: string; device?: Device } | null>(null)
  let open = $state({ aside: false, vague: false })

  const operator = me.can('operator')
  const one = $derived(id.startsWith('CVE-') ? id : '')
  const list = $derived(o ? standings(o, devices) : [])
  const s = $derived(one ? undefined : list.find((x) => x.d.id === id))
  const v = $derived(one ? o?.vulns[one] : undefined)
  const having = $derived(one ? list.filter((x) => x.set?.hits.some((h) => h.id === one)) : [])
  const counted = $derived(having.filter((x) => x.found.some((h) => h.id === one)))
  const everywhere = $derived(o?.accepted.find((a) => a.id === one && !a.device))
  // Those the offered firmware frees of it.
  const freed = $derived(counted.filter((x) => x.row.next && !o!.sets[x.row.next].hits.some((h) => h.id === one)))

  let timer = 0
  let gone = false
  async function follow() {
    clearTimeout(timer)
    try {
      if (!document.hidden || !o) o = await api.vulnerabilities(one ? undefined : id)
      error = ''
    } catch (e) {
      error = (e as Error).message
    }
    clearTimeout(timer)
    if (!gone) timer = window.setTimeout(follow, 20_000)
  }
  onMount(() => {
    follow()
    return () => {
      gone = true
      clearTimeout(timer)
    }
  })

  async function back(cve: string, device: string) {
    try {
      await api.acceptVuln(cve, { on: false, device, note: '' })
      await follow()
    } catch (e) {
      error = (e as Error).message
    }
  }
</script>

{#snippet judged(cve: string, device: string)}
  {@const a = o && setAside(o, cve, device)}
  {#if a}
    <p class="judged">
      Set aside{a.device ? '' : ' for all devices'}{a.by ? ` by ${a.by}` : ''}, {dateTime(a.at)}{a.note ? `: ${a.note}` : ''}
      {#if operator && (a.device || !me.limited)}<button class="quiet" onclick={() => back(a.id, a.device ?? '')}>Count it again</button>{/if}
    </p>
  {/if}
{/snippet}

<div class="page">
  <a class="back" href="/updates/vulnerabilities" onclick={link}><ArrowLeft size={16} strokeWidth={1.5} />Vulnerabilities</a>
  <header class="page-head">
    <div class="titles">
      <h1>{one || s?.d.name || devices.find((d) => d.id === id)?.name || 'Device'}</h1>
      {#if !o}
        {#if !error}<p class="muted">Loading</p>{/if}
      {:else if s?.set}
        <p class="muted">
          {s.set.software} <span class="mono">{s.set.version}</span>: {s.found.length ? vulns(s.found.length) : 'no known vulnerabilities'}{s.attacked
            ? `, ${s.attacked} used in attacks`
            : ''}.
          {#if s.next}Version {s.next.version} is out and leaves {s.next.left || 'none'}.{/if}
        </p>
      {:else if v}
        <p class="muted">{v.score ? `Score ${v.score.toFixed(1)}, ${rating(v.score)}` : 'Not rated'}. {counted.length ? `On ${plural(counted.length)}` : 'It counts on none of your devices'}.</p>
      {/if}
    </div>
    {#if operator && (v || s?.next)}
      <div class="actions">
        {#if v && !everywhere && counted.length && !me.limited}
          <button onclick={() => (aside = { id: one })}>Set aside</button>
        {/if}
        {#if s?.next && s.next.left < s.found.length}
          <button class="primary" onclick={() => (updating = [s!.d.id])}><CircleArrowUp size={16} strokeWidth={1.5} />Update</button>
        {:else if freed.length}
          <button class="primary" onclick={() => (updating = freed.map((x) => x.d.id))}>
            <CircleArrowUp size={16} strokeWidth={1.5} />Update {plural(freed.length)}
          </button>
        {/if}
      </div>
    {/if}
  </header>

  {#if error}<p class="bad" role="alert">{error}</p>{/if}

  {#if s && !s.set}
    <div class="card empty"><p>{s.row.reason}.</p></div>
  {:else if o && !s && !v}
    <div class="card empty"><p>{one ? 'None of your devices has this vulnerability.' : 'There is no such device.'}</p></div>
  {:else if o && s?.set}
    {#if s.found.length}
      <ul class="card vulns">
        {#each s.found as h (h.id)}
          {@const k = o.vulns[h.id]}
          <li>
            <div class="line">
              <a class="name" href="/updates/vulnerabilities/{h.id}" onclick={link}>{h.id}</a>
              <span class="score">{k.score ? `${k.score.toFixed(1)} ` : ''}{rating(k.score)}</span>
              <span class="spacer"></span>
              {#if operator}
                <button class="quiet" onclick={() => (aside = { id: h.id, device: s!.d })} aria-label="Set {h.id} aside">Set aside</button>
              {/if}
            </div>
            <VulnText v={k} fix={fixText(h)} />
          </li>
        {/each}
      </ul>
    {/if}
    {#if s.aside.length}
      <button class="quiet fold" aria-expanded={open.aside} onclick={() => (open.aside = !open.aside)}>
        {#if open.aside}<ChevronDown size={16} strokeWidth={1.5} />{:else}<ChevronRight size={16} strokeWidth={1.5} />{/if}{s.aside.length} set aside
      </button>
      {#if open.aside}
        <ul class="card vulns">
          {#each s.aside as h (h.id)}
            <li>
              <div class="line">
                <a class="name" href="/updates/vulnerabilities/{h.id}" onclick={link}>{h.id}</a>
                <span class="score">{rating(o.vulns[h.id].score)}</span>
              </div>
              {@render judged(h.id, s.d.id)}
              <VulnText v={o.vulns[h.id]} fix={fixText(h)} />
            </li>
          {/each}
        </ul>
      {/if}
    {/if}
    {#if s.set.vague?.length}
      <button class="quiet fold" aria-expanded={open.vague} onclick={() => (open.vague = !open.vague)}>
        {#if open.vague}<ChevronDown size={16} strokeWidth={1.5} />{:else}<ChevronRight size={16} strokeWidth={1.5} />{/if}{s.set.vague.length} more to
        read yourself
      </button>
      {#if open.vague}
        <p class="muted">These records are about the same maker, but give no versions that could be compared. They are not counted.</p>
        <ul class="card vulns">
          {#each s.set.vague as x (x)}
            <li>
              <div class="line"><span class="name">{x}</span><span class="score">{rating(o.vulns[x].score)}</span></div>
              <VulnText v={o.vulns[x]} vague />
            </li>
          {/each}
        </ul>
      {/if}
    {/if}
  {:else if o && v}
    <div class="card about"><VulnText {v} /></div>
    {#if everywhere}{@render judged(one, '')}{/if}
    {#if having.length}
      <div class="card list">
        <div class="table-wrap">
          <table class="data">
            <thead><tr><th>Device</th><th>Firmware</th><th>Fix</th></tr></thead>
            <tbody>
              {#each having as x (x.d.id)}
                {@const own = setAside(o, one, x.d.id)}
                <tr>
                  <td class="wrap">
                    <div class="with-led">
                      <Led state={own ? 'off' : v.exploited ? 'fault' : 'warn'} label="" />
                      <a class="name" href="/updates/vulnerabilities/{x.d.id}" onclick={link}>{x.d.name}</a>
                    </div>
                    {#if x.d.site}<div class="sub indent">{x.d.site}</div>{/if}
                  </td>
                  <td class="mono">{x.set!.version}</td>
                  <td class="wrap">
                    {fixText(x.set!.hits.find((h) => h.id === one)!)}
                    {#if own?.device}<div class="sub">Set aside{own.note ? `: ${own.note}` : ''}</div>{/if}
                  </td>
                </tr>
              {/each}
            </tbody>
          </table>
        </div>
      </div>
    {/if}
  {/if}
</div>

{#if updating}
  <JobForm {devices} {drivers} chosen={updating} what="firmware" onClose={() => (updating = null)} />
{:else if aside}
  {@const cve = aside.id}
  <AsideDialog
    name={cve}
    help="For when it does not matter here, say the weak service is switched off. It is not counted any more and raises no alert."
    example="SSH is closed from outside"
    device={aside.device}
    save={(b) => api.acceptVuln(cve, b)}
    onSaved={follow}
    onClose={() => (aside = null)}
  />
{/if}

<style>
  .back {
    display: inline-flex;
    align-items: center;
    gap: 6px;
    align-self: flex-start;
    color: var(--text-2);
    text-decoration: none;
    margin-bottom: -12px;
  }
  .back:hover {
    color: var(--text);
  }
  .vulns {
    list-style: none;
    margin: 0;
    padding: 4px 20px;
  }
  .vulns li {
    padding: 16px 0;
    border-bottom: 1px solid var(--border);
  }
  .vulns li:last-child {
    border-bottom: none;
  }
  .line {
    display: flex;
    white-space: nowrap;
    align-items: center;
    gap: 12px;
    min-height: 36px;
  }
  .line .spacer {
    flex: 1;
  }
  .score {
    color: var(--text-2);
  }
  .name {
    color: var(--text);
    font-weight: 500;
    text-decoration: none;
  }
  a.name:hover {
    text-decoration: underline;
  }
  .about {
    padding: 20px;
  }
  .judged {
    color: var(--text-2);
    margin-bottom: 4px;
  }
  .judged button {
    height: 28px;
    padding: 0 8px;
  }
  .fold {
    align-self: flex-start;
    padding-left: 8px;
  }
  .list {
    padding: 8px;
  }
  .data td {
    height: 56px;
  }
  .data td.wrap {
    white-space: normal;
    padding-block: 8px;
  }
  .with-led {
    display: flex;
    align-items: baseline;
    gap: 10px;
  }
  .sub {
    color: var(--text-3);
    font-size: 13px;
    line-height: 16px;
  }
  .indent {
    margin-left: 18px;
  }
  .bad {
    color: var(--negative);
  }
</style>
