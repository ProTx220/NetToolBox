<script lang="ts">
  // Bulk jobs, newest first.
  import { onMount } from 'svelte'
  import { Plus } from '@lucide/svelte'
  import { api, type Device, type DriverInfo, type JobSummary } from '../lib/api'
  import { dateTime } from '../lib/format'
  import JobForm from '../lib/jobs/JobForm.svelte'
  import { jobState, kindText, plural } from '../lib/jobs/jobs'
  import Led from '../lib/Led.svelte'
  import { router } from '../lib/router.svelte'

  let { devices, drivers }: { devices: Device[]; drivers: DriverInfo[] } = $props()

  let jobs = $state<JobSummary[] | null>(null)
  let error = $state('')
  let adding = $state(false)

  const total = (j: JobSummary) => Object.values(j.counts).reduce((a, b) => a + b, 0)
  const through = (j: JobSummary) => total(j) - (j.counts.waiting ?? 0) - (j.counts.running ?? 0)
  const active = $derived(jobs?.filter((j) => !j.ended).length ?? 0)

  onMount(() => {
    let timer = 0
    let gone = false
    async function follow() {
      if (!document.hidden || !jobs) {
        try {
          jobs = await api.jobs()
          error = ''
        } catch (e) {
          error = (e as Error).message
        }
      }
      if (!gone) timer = window.setTimeout(follow, jobs?.some((j) => j.state === 'running') ? 2000 : 10_000)
    }
    follow()
    return () => {
      gone = true
      clearTimeout(timer)
    }
  })

  const open = (j: JobSummary) => router.go(`/jobs/${j.id}`)
</script>

<div class="page">
  <header class="page-head">
    <div class="titles">
      <h1>Jobs</h1>
      <p class="muted">
        {!jobs ? 'Loading' : active ? `${plural(active, 'job')} not over yet` : 'One thing done on many devices'}
      </p>
    </div>
    {#if devices.length}
      <div class="actions">
        <button class="primary" onclick={() => (adding = true)}><Plus size={16} strokeWidth={1.5} />New job</button>
      </div>
    {/if}
  </header>

  {#if error}<p class="bad" role="alert">{error}</p>{/if}

  {#if jobs && !jobs.length}
    <div class="card empty">
      <h2>No jobs yet</h2>
      <p>
        {devices.length
          ? 'Run a command, restart or update the firmware of a site, a tag or the devices you select in the list.'
          : 'Add devices first, then jobs can be run on them.'}
      </p>
    </div>
  {:else if jobs}
    <div class="card list">
      <div class="table-wrap">
        <table class="data">
          <thead><tr><th>Job</th><th>State</th><th class="num">Devices</th><th>Begun</th></tr></thead>
          <tbody>
            {#each jobs as j (j.id)}
              {@const s = jobState(j, j.counts.failed ?? 0)}
              <tr class="click" tabindex="0" onclick={() => open(j)} onkeydown={(e) => e.key === 'Enter' && open(j)}>
                <td class="what">
                  <div class="name" class:code={j.kind === 'command'}>{j.title}</div>
                  {#if j.title !== kindText[j.kind]}<div class="sub">{kindText[j.kind]}</div>{/if}
                </td>
                <td class="state"><div class="with-led"><Led state={s.led} label="" /><span>{s.text}</span></div></td>
                <td class="num">{j.ended ? total(j) : `${through(j)} of ${total(j)}`}</td>
                <td>{j.began ? dateTime(j.began) : '—'}</td>
              </tr>
            {/each}
          </tbody>
        </table>
      </div>
    </div>
  {/if}
</div>

{#if adding}<JobForm {devices} {drivers} onClose={() => (adding = false)} />{/if}

<style>
  .list {
    padding: 8px;
  }
  .click td {
    height: 56px;
  }
  .data td.what,
  .data td.state {
    white-space: normal;
    padding-block: 8px;
    overflow-wrap: anywhere;
  }
  .what {
    min-width: 200px;
  }
  .state {
    min-width: 180px;
  }
  .name {
    font-weight: 500;
  }
  .name.code {
    font: 400 13px/20px var(--mono);
  }
  .sub {
    color: var(--text-3);
    font-size: 13px;
    line-height: 16px;
  }
  .with-led {
    display: flex;
    align-items: baseline;
    gap: 10px;
  }
  .empty h2 {
    font-size: 18px;
    font-weight: 500;
    color: var(--text);
  }
  .empty p {
    max-width: 44ch;
  }
  .bad {
    color: var(--negative);
  }
</style>
