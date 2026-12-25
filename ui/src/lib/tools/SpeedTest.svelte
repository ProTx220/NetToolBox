<script lang="ts">
  // The device measures its own internet speed. The backend follows the test, so it finishes and is
  // kept when this page is closed.
  import { onDestroy, untrack } from 'svelte'
  import { Download, Gauge, Search } from '@lucide/svelte'
  import { api, ApiError, errorText, type SpeedJob, type SpeedResult, type SpeedServer } from '../api'
  import { saveCsv } from '../csv'
  import { bitRate, bytes, dateTime, rateUnit } from '../format'
  import Led from '../Led.svelte'
  import LiveChart from '../LiveChart.svelte'

  let { deviceId, online, name }: { deviceId: string; online: boolean; name: string } = $props()

  let servers = $state<SpeedServer[] | null>(null)
  let serverError = $state('')
  let missing = $state(false)
  let url = $state('')
  let search = $state('')
  let searching = $state(false)
  let job = $state<SpeedJob | null>(null)
  let results = $state<SpeedResult[]>([])
  let error = $state('')
  let starting = $state(false)
  let timer: ReturnType<typeof setTimeout> | undefined
  let gone = false

  const running = $derived(starting || !!job?.running)
  const st = $derived(job?.status)
  const phaseText: Record<string, string> = {
    idle: 'Waiting for the device to begin',
    connecting: 'Connecting to the server',
    download: 'Measuring download',
    upload: 'Measuring upload',
    done: 'Done',
    failed: 'Failed',
  }
  const down = $derived((job?.samples ?? []).flatMap((s) => (s.down ? [{ t: Date.parse(s.time), v: s.down }] : [])))
  const up = $derived((job?.samples ?? []).flatMap((s) => (s.up ? [{ t: Date.parse(s.time), v: s.up }] : [])))
  const unit = $derived(rateUnit(Math.max(1, ...down.map((p) => p.v), ...up.map((p) => p.v))))
  const serverName = (s: SpeedServer) => `${s.name}${s.place ? `, ${s.place}` : ''}${s.km !== undefined ? ` · ${Math.round(s.km)} km` : ''}`

  async function load() {
    try {
      const r = await api.speed(deviceId)
      job = r.job
      results = r.results
      if (job?.running) follow()
    } catch (e) {
      error = errorText(e)
    }
  }

  function follow() {
    clearTimeout(timer)
    timer = setTimeout(async () => {
      if (gone) return
      await load()
    }, 700)
  }

  async function loadServers(q = '') {
    serverError = ''
    searching = true
    try {
      const list = await api.speedServers(deviceId, q)
      servers = list
      if (!q || list.length) url = (list.find((s) => s.selected) ?? list[0])?.url ?? ''
    } catch (e) {
      missing = e instanceof ApiError && e.notInstalled
      serverError = errorText(e)
    } finally {
      searching = false
    }
  }

  async function start() {
    error = ''
    starting = true
    try {
      const s = servers?.find((x) => x.url === url)
      await api.speedStart(deviceId, url, s ? serverName(s).replace(/ · \d+ km$/, '') : 'Picked by the device')
      await load()
    } catch (e) {
      error = errorText(e)
    } finally {
      starting = false
    }
  }

  function find(e: SubmitEvent) {
    e.preventDefault()
    loadServers(search.trim())
  }

  function save() {
    saveCsv(
      `${name}_speed_tests`,
      ['Time', 'Server', 'Download, bit/s', 'Upload, bit/s', 'Received, bytes', 'Sent, bytes', 'WAN', 'Provider', 'Public IP'],
      results.map((r) => [r.time, r.server, Math.round(r.downBps), Math.round(r.upBps), r.downBytes, r.upBytes, r.wan, r.isp, r.externalIp]),
    )
  }

  $effect(() => {
    if (!deviceId) return
    untrack(load)
  })
  $effect(() => {
    if (online && servers === null && !serverError) untrack(() => loadServers())
  })
  onDestroy(() => {
    gone = true
    clearTimeout(timer)
  })
</script>

{#if missing}
  <div class="card empty">
    <Gauge size={24} strokeWidth={1.5} />
    <p>This device has no speed test. Its model or firmware does not offer one.</p>
  </div>
{:else}
  <div class="card ask">
    <label class="server">
      <span class="label">Server</span>
      <select bind:value={url} disabled={running || !servers}>
        {#if !servers?.length}<option value="">{servers ? 'Picked by the device' : 'Reading the list from the device'}</option>{/if}
        {#each servers ?? [] as s (s.url)}
          <option value={s.url}>{serverName(s)}{s.selected ? ' · nearest' : ''}</option>
        {/each}
      </select>
    </label>
    <form class="find" onsubmit={find}>
      <label class="search">
        <span class="label">Find other servers</span>
        <input bind:value={search} placeholder="City or provider" disabled={running || !online} />
      </label>
      <button type="submit" disabled={running || !online || searching || !search.trim()}>
        <Search size={16} strokeWidth={1.5} />{searching ? 'Searching' : 'Find'}
      </button>
    </form>
    <span class="spacer"></span>
    <button class="primary" onclick={start} disabled={!online || running}>
      <Gauge size={16} strokeWidth={1.5} />{running ? 'Testing' : 'Start test'}
    </button>
  </div>
  <p class="muted small">
    The test fills the device's internet line for about half a minute and its traffic counts against the data plan: on a fast
    mobile line that can be hundreds of megabytes.
  </p>
  {#if serverError}<p class="muted small">Server list: {serverError}</p>{/if}
  {#if error}<p class="bad" role="alert">{error}</p>{/if}

  {#if job}
    <section class="stats two" aria-label="Speed">
      <div class="card stat">
        <p class="label">Download</p>
        <p class="figure" class:live={st?.phase === 'download'}>{st?.downBps ? bitRate(st.downBps) : '—'}</p>
        <p class="note">{st?.downBytes ? `${bytes(st.downBytes)} received` : 'from the server to the device'}</p>
      </div>
      <div class="card stat">
        <p class="label">Upload</p>
        <p class="figure" class:live={st?.phase === 'upload'}>{st?.upBps ? bitRate(st.upBps) : '—'}</p>
        <p class="note">{st?.upBytes ? `${bytes(st.upBytes)} sent` : 'from the device to the server'}</p>
      </div>
    </section>

    <div class="card">
      <div class="card-head">
        <h2 class="phase">
          <Led state={job.running ? 'warn' : job.error ? 'fault' : 'on'} />
          {job.running ? phaseText[st?.phase ?? 'connecting'] : job.error ? 'The test failed' : 'Done'}
        </h2>
        <p>
          {job.error ? job.error : [job.server, st?.wan && `through ${st.wan}`, st?.isp, st?.externalIp].filter(Boolean).join(' · ')}
        </p>
      </div>
      {#if down.length + up.length > 1}
        <LiveChart
          series={[
            { label: 'Download', points: down, lead: true },
            { label: 'Upload', points: up },
          ]}
          windowSec={180}
          minSec={10}
          height={220}
          format={(v) => bitRate(v)}
          axisFormat={(v) => (v / unit.div).toFixed(v / unit.div >= 10 || v === 0 ? 0 : 1)}
        />
      {:else if job.running}
        <div class="wait muted">The speed shows here once data flows</div>
      {/if}
    </div>
  {/if}

  <div class="card list">
    <div class="card-head pad row">
      <div>
        <h2>Earlier tests</h2>
        <p>{results.length ? `The last ${results.length} kept by NetToolBox` : 'Finished tests are kept here'}</p>
      </div>
      <button class="quiet" onclick={save} disabled={!results.length}><Download size={16} strokeWidth={1.5} />CSV</button>
    </div>
    {#if results.length}
      <div class="table-wrap">
        <table class="data">
          <thead>
            <tr><th>Time</th><th>Server</th><th class="num">Download</th><th class="num">Upload</th><th class="num">Data used</th><th>Through</th></tr>
          </thead>
          <tbody>
            {#each results as r (r.time)}
              <tr>
                <td>{dateTime(r.time)}</td>
                <td>{r.server}</td>
                <td class="num">{bitRate(r.downBps)}</td>
                <td class="num">{bitRate(r.upBps)}</td>
                <td class="num">{bytes(r.downBytes + r.upBytes)}</td>
                <td class="muted">{[r.wan, r.isp].filter(Boolean).join(' · ') || '—'}</td>
              </tr>
            {/each}
          </tbody>
        </table>
      </div>
    {/if}
  </div>
{/if}

<style>
  .ask {
    display: flex;
    flex-wrap: wrap;
    align-items: flex-end;
    gap: 16px;
  }
  .server,
  .search {
    display: flex;
    flex-direction: column;
    gap: 6px;
  }
  .server {
    flex: 1 1 280px;
    max-width: 420px;
  }
  .server select {
    height: 36px;
  }
  .find {
    display: flex;
    align-items: flex-end;
    gap: 8px;
  }
  .find button {
    height: 36px;
  }
  .spacer {
    flex: 1;
  }
  .label {
    color: var(--text-2);
    font-size: 13px;
  }
  .small {
    font-size: 13px;
  }
  .bad {
    color: var(--negative);
  }
  .two {
    grid-template-columns: repeat(2, minmax(0, 1fr));
  }
  .figure.live {
    color: var(--accent);
  }
  .phase {
    display: inline-flex;
    align-items: center;
    gap: 8px;
  }
  .wait {
    display: grid;
    place-items: center;
    min-height: 120px;
  }
  .list {
    padding: 8px;
  }
  .pad {
    padding: 12px 12px 0;
  }
  .row {
    flex-direction: row;
    justify-content: space-between;
    align-items: flex-start;
  }
</style>
