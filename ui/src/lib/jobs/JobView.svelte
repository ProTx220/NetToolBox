<script lang="ts">
  // One job: how far it is, and what came of each device.
  import { onMount } from 'svelte'
  import { ArrowLeft, ChevronDown, ChevronRight, Pause, Play, RotateCcw, Square, Trash2 } from '@lucide/svelte'
  import { api, type Device, type DriverInfo, type Job, type JobItem } from '../api'
  import Confirm from '../Confirm.svelte'
  import { dateTime, duration } from '../format'
  import Led from '../Led.svelte'
  import { link, router } from '../router.svelte'
  import JobForm from './JobForm.svelte'
  import { itemState, jobState, kindText, plural } from './jobs'

  let { id, devices, drivers }: { id: string; devices: Device[]; drivers: DriverInfo[] } = $props()

  let job = $state<Job | null>(null)
  let error = $state('')
  let busy = $state(false)
  let dialog = $state<'' | 'stop' | 'delete' | 'again'>('')
  let view = $state<'all' | 'failed'>('all')
  let open = $state<Record<string, string>>({}) // device -> what it printed

  const items = $derived(job?.items ?? [])
  const count = (s: JobItem['state']) => items.filter((i) => i.state === s).length
  const failed = $derived(count('failed'))
  const finished = $derived(items.length - count('waiting') - count('running'))
  const shown = $derived(view === 'failed' ? items.filter((i) => i.state === 'failed') : items)
  const status = $derived(job ? jobState(job, failed) : null)
  const summary = $derived(
    [
      count('running') && `${count('running')} running`,
      count('done') && `${count('done')} done`,
      failed && `${failed} failed`,
      count('skipped') && `${count('skipped')} skipped`,
      count('left') && `${count('left')} not begun`,
      count('waiting') && `${count('waiting')} waiting`,
    ]
      .filter(Boolean)
      .join(', '),
  )
  // Those worth another try: failed, skipped and never begun, as long as they are still in the list.
  const again = $derived(
    items.filter((i) => ['failed', 'skipped', 'left'].includes(i.state) && devices.some((d) => d.id === i.id)).map((i) => i.id),
  )
  const how = $derived(
    !job
      ? []
      : [
          job.careful ? (job.ask ? 'Carefully, asking before each step' : 'Carefully') : 'All in one go',
          `${job.atOnce} at once`,
          job.allowed ? `${plural(job.allowed, 'failure')} allowed` : 'no failures allowed',
          job.backupFirst ? 'backup first' : '',
          job.undo ? 'undone where it cuts a device off' : '',
          job.kind === 'firmware' ? (job.keepSettings ? 'settings kept' : 'settings not kept') : '',
          job.windowed ? 'in maintenance windows' : '',
          job.until ? `no new device after ${dateTime(job.until)}` : '',
        ].filter(Boolean),
  )

  let timer = 0
  let gone = false
  async function follow() {
    clearTimeout(timer)
    try {
      if (!document.hidden || !job) job = await api.job(id)
      error = ''
    } catch (e) {
      error = (e as Error).message
    }
    clearTimeout(timer)
    if (gone) return
    const live = !job || job.state === 'running' || job.items?.some((i) => i.state === 'running')
    timer = window.setTimeout(follow, live ? 1500 : 10_000)
  }
  onMount(() => {
    follow()
    return () => {
      gone = true
      clearTimeout(timer)
    }
  })

  async function act(action: 'hold' | 'continue' | 'stop') {
    busy = true
    error = ''
    try {
      job = await api.jobAction(id, action)
      follow()
    } catch (e) {
      error = (e as Error).message
      throw e
    } finally {
      busy = false
    }
  }

  async function toggle(i: JobItem) {
    if (i.id in open) {
      delete open[i.id]
      return
    }
    try {
      open[i.id] = (await api.jobOutput(id, i.id)).text
    } catch (e) {
      error = (e as Error).message
    }
  }

  const took = (i: JobItem) =>
    i.began && i.ended ? duration(Math.max(1, Math.round((Date.parse(i.ended) - Date.parse(i.began)) / 1000))) : '—'
</script>

<div class="page">
  <a class="back" href="/jobs" onclick={link}><ArrowLeft size={16} strokeWidth={1.5} />Jobs</a>
  <header class="page-head">
    <div class="titles">
      <h1 class:code={job?.kind === 'command'}>{job?.title ?? 'Job'}</h1>
      {#if job && status}
        <p class="muted now">
          <Led state={status.led} label="" /><span role="status">{status.text}{summary ? `. ${summary}` : ''}</span>
        </p>
      {:else if !error}
        <p class="muted">Loading</p>
      {/if}
    </div>
    {#if job}
      <div class="actions">
        {#if job.state === 'running'}
          <button disabled={busy} onclick={() => act('hold').catch(() => {})}><Pause size={16} strokeWidth={1.5} />Pause</button>
        {:else if job.state === 'held' || job.state === 'scheduled'}
          <button class="primary" disabled={busy} onclick={() => act('continue').catch(() => {})}>
            <Play size={16} strokeWidth={1.5} />{job.state === 'held' ? 'Continue' : 'Begin now'}
          </button>
        {/if}
        {#if job.state !== 'done' && job.state !== 'stopped'}
          <button class="danger" disabled={busy} onclick={() => (dialog = 'stop')}><Square size={16} strokeWidth={1.5} />Stop</button>
        {/if}
        {#if job.ended}
          {#if again.length}
            <button onclick={() => (dialog = 'again')}><RotateCcw size={16} strokeWidth={1.5} />Run again on {again.length}</button>
          {/if}
          <button class="quiet" onclick={() => (dialog = 'delete')}><Trash2 size={16} strokeWidth={1.5} />Delete</button>
        {/if}
      </div>
    {/if}
  </header>

  {#if error}<p class="bad" role="alert">{error}</p>{/if}

  {#if job}
    <div class="card about">
      <div class="bar" role="progressbar" aria-valuemin="0" aria-valuemax={items.length} aria-valuenow={finished} aria-label="Devices finished">
        <i style:width="{((finished - failed) / items.length) * 100}%"></i>
        <i class="fail" style:width="{(failed / items.length) * 100}%"></i>
      </div>
      <p class="muted">
        {#if job.kind === 'template'}Settings brought to <a href="/templates/{job.template}" onclick={link}>the template</a>{:else}{kindText[job.kind]}{/if} on {plural(items.length)}. {how.join(', ')}.
        {#if job.waves.length > 1 && !job.ended}Step {job.wave + 1} of {job.waves.length}.{/if}
        {#if job.began}Begun {dateTime(job.began)}{job.by ? ` by ${job.by}` : ''}{job.ended ? `, over ${dateTime(job.ended)}` : ''}.{/if}
      </p>
      {#if job.command && (job.command.includes('\n') || job.command !== job.title)}<pre>{job.command}</pre>{/if}
    </div>

    {#if failed && failed < items.length}
      <div class="toolbar">
        <div class="segmented" role="group" aria-label="Show">
          <button aria-pressed={view === 'all'} onclick={() => (view = 'all')}>All <span>{items.length}</span></button>
          <button aria-pressed={view === 'failed'} onclick={() => (view = 'failed')}>Failed <span class="warn">{failed}</span></button>
        </div>
      </div>
    {/if}

    <div class="card list">
      <div class="table-wrap">
        <table class="data">
          <thead><tr><th>Device</th><th>Result</th><th class="num">Took</th></tr></thead>
          <tbody>
            {#each shown as i (i.id)}
              {@const s = itemState(i, items)}
              <tr>
                <td>
                  <a class="name" href="/devices/{i.id}" onclick={link}>{i.name}</a>
                  {#if i.site}<div class="sub">{i.site}</div>{/if}
                </td>
                <td class="result">
                  <div class="with-led"><Led state={s.led} label="" /><span class:faint={s.led === 'off'}>{s.text}</span></div>
                  {#if i.output}
                    <button class="quiet more" aria-expanded={i.id in open} onclick={() => toggle(i)}>
                      {#if i.id in open}<ChevronDown size={16} strokeWidth={1.5} />{:else}<ChevronRight size={16} strokeWidth={1.5} />{/if}Output
                    </button>
                  {/if}
                  {#if i.id in open}<pre class="out">{open[i.id]}</pre>{/if}
                </td>
                <td class="num">{took(i)}</td>
              </tr>
            {/each}
          </tbody>
        </table>
      </div>
    </div>
  {/if}
</div>

{#if dialog === 'stop' && job}
  <Confirm
    title="Stop this job?"
    text="{count('waiting') ? `${plural(count('waiting'))} will not be begun. ` : ''}{count('running')
      ? 'Commands already sent and updates already installing are finished, not cut off.'
      : ''}"
    action="Stop the job"
    danger
    onConfirm={() => act('stop')}
    onClose={() => (dialog = '')}
  />
{:else if dialog === 'delete' && job}
  <Confirm
    title="Delete this job?"
    text="Its results and what the devices printed are deleted. Nothing changes on the devices."
    action="Delete"
    danger
    onConfirm={async () => {
      await api.deleteJob(id)
      router.go('/jobs')
    }}
    onClose={() => (dialog = '')}
  />
{:else if dialog === 'again' && job}
  <JobForm {devices} {drivers} chosen={again} like={job} onClose={() => (dialog = '')} />
{/if}

<style>
  .back {
    display: inline-flex;
    align-items: center;
    align-self: flex-start;
    gap: 8px;
    color: var(--text-2);
    text-decoration: none;
    margin-bottom: -8px;
  }
  .back:hover {
    color: var(--text);
  }
  .titles {
    min-width: 0;
  }
  h1 {
    overflow-wrap: anywhere;
  }
  h1.code {
    font-family: var(--mono);
    font-size: 18px;
  }
  .now,
  .with-led {
    display: flex;
    align-items: baseline;
    gap: 10px;
    overflow-wrap: anywhere;
  }
  .about {
    display: flex;
    flex-direction: column;
    gap: 12px;
  }
  .bar {
    display: flex;
    height: 6px;
    border-radius: 3px;
    background: var(--raised);
    overflow: hidden;
  }
  .bar i {
    background: var(--accent);
    transition: width var(--mid) var(--ease);
  }
  .bar .fail {
    background: var(--negative);
  }
  pre {
    margin: 0;
    padding: 12px;
    max-height: 320px;
    overflow: auto;
    border-radius: var(--r-control);
    background: var(--bg-deep);
    font: 13px/20px var(--mono);
    white-space: pre-wrap;
    overflow-wrap: anywhere;
  }
  .list {
    padding: 8px;
  }
  .name {
    font-weight: 500;
    color: var(--text);
    text-decoration: none;
  }
  .name:hover {
    text-decoration: underline;
  }
  .sub {
    color: var(--text-3);
    font-size: 13px;
    line-height: 16px;
  }
  .data td {
    vertical-align: top;
    padding-block: 12px;
  }
  .data td.result {
    white-space: normal;
    width: 100%;
    min-width: 160px;
  }
  .faint {
    color: var(--text-2);
  }
  .more {
    height: 28px;
    margin: 4px 0 0 8px;
    padding: 0 8px;
  }
  .out {
    margin: 8px 0 0 18px;
  }
  .bad {
    color: var(--negative);
  }
</style>
