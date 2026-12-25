<script lang="ts">
  // Tests the device runs itself, so they show the network as the device sees it.
  import { untrack } from 'svelte'
  import { Play, Square } from '@lucide/svelte'
  import { link } from '../router.svelte'
  import PingChart from './PingChart.svelte'
  import SpeedTest from './SpeedTest.svelte'
  import { pingStats, recentHosts, toolsOf, type Tool } from './tools.svelte'

  let {
    deviceId,
    online,
    caps,
    name,
    pick,
  }: { deviceId: string; online: boolean; caps: string[]; name: string; pick?: string } = $props()

  const tools = $derived(toolsOf(deviceId))
  const list = $derived(
    (
      [
        { key: 'ping', label: 'Ping', cap: 'diagnostics' },
        { key: 'traceroute', label: 'Traceroute', cap: 'diagnostics' },
        { key: 'lookup', label: 'DNS lookup', cap: 'diagnostics' },
        { key: 'speedtest', label: 'Speed test', cap: 'speedtest' },
      ] as const
    ).filter((t) => caps.includes(t.cap)),
  )
  const tool = $derived<Tool>(list.find((t) => t.key === pick)?.key ?? list[0]?.key ?? 'ping')
  $effect(() => {
    tools.tool = tool
  })

  let host = $state(untrack(() => toolsOf(deviceId).host))
  let hosts = $state(recentHosts())
  let now = $state(Date.now())

  const ping = $derived(tools.ping)
  const trace = $derived(tools.trace)
  const lookup = $derived(tools.lookup)
  const run = $derived(tool === 'ping' ? ping : tool === 'traceroute' ? trace : lookup)
  const busy = $derived(run.running || (tool === 'ping' && ping.keepGoing))
  const stats = $derived(pingStats(ping.packets))

  // Seconds a run has taken, for the long ones.
  $effect(() => {
    if (!run.running) return
    const t = setInterval(() => (now = Date.now()), 1000)
    return () => clearInterval(t)
  })
  const took = $derived(Math.max(0, Math.round((now - run.started) / 1000)))

  function start(e: SubmitEvent) {
    e.preventDefault()
    if (busy) {
      tools.stop()
      return
    }
    now = Date.now()
    tools.run(tool as Exclude<Tool, 'speedtest'>, host, tools.again)
    host = tools.host
    hosts = recentHosts()
  }

  const ms = (v: number | undefined | null) => (v === undefined || v === null ? '—' : `${v >= 100 ? v.toFixed(0) : v.toFixed(1)} ms`)
  const lossLed = (pct: number) => (pct === 0 ? 'good' : pct < 20 ? 'warn' : 'bad')
</script>

<div class="toolbar">
  <div class="seg" role="group" aria-label="Tool">
    {#each list as t (t.key)}
      <a
        href={`/devices/${deviceId}/tools/${t.key}`}
        onclick={link}
        class:on={tool === t.key}
        aria-current={tool === t.key ? 'page' : undefined}>{t.label}</a
      >
    {/each}
  </div>
  <span class="spacer"></span>
  <span class="muted small">Runs on {name}, not on this computer</span>
</div>

{#if tool === 'speedtest'}
  <SpeedTest {deviceId} {online} {name} />
{:else}
  <form class="card ask" onsubmit={start}>
    <label class="host">
      <span class="label">{tool === 'lookup' ? 'Name or address' : 'Host'}</span>
      <input
        bind:value={host}
        list="ntb-hosts"
        placeholder={tool === 'lookup' ? 'example.com or 8.8.8.8' : '8.8.8.8 or example.com'}
        autocomplete="off"
        spellcheck="false"
        disabled={busy}
      />
      <datalist id="ntb-hosts">
        {#each hosts as h (h)}<option value={h}></option>{/each}
      </datalist>
    </label>
    {#if tool !== 'lookup'}
      <label class="check"><input type="checkbox" bind:checked={tools.ipv6} disabled={busy} />IPv6</label>
    {/if}
    {#if tool === 'ping'}
      <label class="check" title="Ping again when a round of 5 packets is back, until you stop">
        <input type="checkbox" bind:checked={tools.again} disabled={busy} />Keep pinging
      </label>
    {/if}
    <button class="primary" type="submit" disabled={!online || (!busy && !host.trim())}>
      {#if busy}<Square size={16} strokeWidth={1.5} />Stop{:else}<Play size={16} strokeWidth={1.5} />Start{/if}
    </button>
  </form>

  {#if !online}<p class="muted">The device is not answering, so it cannot run tests now</p>{/if}
  {#if run.error}<p class="bad" role="alert">{run.error}</p>{/if}

  {#if tool === 'ping'}
    {#if ping.packets.length || ping.running}
      <section class="stats" aria-label="Ping results">
        <div class="card stat">
          <p class="label">Packets</p>
          <p class="figure">{stats.sent - stats.lost} of {stats.sent}</p>
          <p class="note">answered{ping.host ? ` by ${ping.host}` : ''}{ping.result?.address && ping.result.address !== ping.host ? ` (${ping.result.address})` : ''}</p>
        </div>
        <div class="card stat">
          <p class="label">Loss</p>
          <p class="figure {stats.sent ? lossLed(stats.lossPct) : ''}">{stats.sent ? `${stats.lossPct.toFixed(stats.lossPct > 0 && stats.lossPct < 10 ? 1 : 0)}%` : '—'}</p>
          <p class="note">{stats.lost ? `${stats.lost} lost` : stats.sent ? 'none lost' : 'waiting for the first round'}</p>
        </div>
        <div class="card stat">
          <p class="label">Reply time</p>
          <p class="figure">{ms(stats.avg)}</p>
          <p class="note">{stats.min !== undefined ? `average · min ${ms(stats.min)} · max ${ms(stats.max)}` : 'average'}</p>
        </div>
        <div class="card stat">
          <p class="label">Jitter</p>
          <p class="figure">{ms(stats.jitter)}</p>
          <p class="note">change between replies in a row</p>
        </div>
      </section>

      <div class="card">
        <div class="card-head">
          <h2>Reply time per packet, ms</h2>
          <p>
            {#if ping.running}Round of 5 packets running, {took} s{:else if ping.keepGoing}Next round in a second{:else}{ping.packets.length} packets{/if}
          </p>
        </div>
        {#if ping.packets.length}
          <PingChart packets={ping.packets} />
        {:else}
          <div class="wait muted">The device answers when all 5 packets are back, in about 5 seconds</div>
        {/if}
      </div>
    {/if}
    {#if ping.result?.problem}<p class="bad" role="alert">{ping.result.problem}</p>{/if}
  {:else if tool === 'traceroute'}
    {#if trace.running}
      <div class="card wait muted" role="status">
        Tracing the way to {trace.host}, {took} s. Hops that stay silent take 15 seconds each, so this can take a few minutes
      </div>
    {:else if trace.result}
      {@const r = trace.result}
      <div class="card list">
        <div class="card-head pad">
          <h2>{r.reached ? `${trace.host} reached in ${r.hops.length} ${r.hops.length === 1 ? 'hop' : 'hops'}` : `${trace.host} not reached`}</h2>
          <p>{r.problem ?? (r.address && r.address !== trace.host ? `Address ${r.address}` : 'Each hop is asked 3 times')}</p>
        </div>
        {#if r.hops.length}
          <div class="table-wrap">
            <table class="data">
              <thead>
                <tr><th class="num">Hop</th><th>Host</th><th>Address</th><th class="num">1</th><th class="num">2</th><th class="num">3</th><th>Note</th></tr>
              </thead>
              <tbody>
                {#each r.hops as h (h.n)}
                  <tr>
                    <td class="num">{h.n}</td>
                    {#if h.nodes.length}
                      <td>{#each h.nodes as n (n.address)}<p class:muted={!n.name}>{n.name || '—'}</p>{/each}</td>
                      <td class="mono-cell">{#each h.nodes as n (n.address)}<p>{n.address}</p>{/each}</td>
                    {:else}
                      <td class="muted" colspan="2">{h.times.some((t) => t !== null) ? 'Answered without an address' : 'No answer'}</td>
                    {/if}
                    {#each [0, 1, 2] as k (k)}
                      <td class="num" class:muted={h.times[k] === null || h.times[k] === undefined}>
                        {h.times[k] === undefined ? '' : h.times[k] === null ? '*' : ms(h.times[k])}
                      </td>
                    {/each}
                    <td class:bad={!!h.note}>{h.note ?? ''}</td>
                  </tr>
                {/each}
              </tbody>
            </table>
          </div>
        {/if}
      </div>
    {/if}
  {:else if lookup.running}
    <div class="card wait muted" role="status">Asking the device's DNS about {lookup.host}</div>
  {:else if lookup.result}
    {@const r = lookup.result}
    <div class="card list">
      <div class="card-head pad">
        <h2>{lookup.host}</h2>
        <p>{r.problem ?? `${r.answers.length} ${r.answers.length === 1 ? 'answer' : 'answers'}`}{r.server ? ` · DNS server ${r.server}` : ''}</p>
      </div>
      {#if r.answers.length}
        <div class="table-wrap">
          <table class="data">
            <thead><tr><th>Name</th><th>Type</th><th>Value</th></tr></thead>
            <tbody>
              {#each r.answers as a, i (i)}
                <tr><td>{a.name}</td><td>{a.type}</td><td class="mono-cell">{a.value}</td></tr>
              {/each}
            </tbody>
          </table>
        </div>
      {/if}
    </div>
  {/if}

  {#if run.result?.output && !run.running}
    <details class="card raw">
      <summary>What the device printed</summary>
      <pre>{run.result.output}</pre>
    </details>
  {/if}
{/if}

<style>
  .small {
    font-size: 13px;
  }
  .ask {
    display: flex;
    flex-wrap: wrap;
    align-items: flex-end;
    gap: 16px;
  }
  .host {
    display: flex;
    flex-direction: column;
    gap: 6px;
    flex: 1 1 280px;
    max-width: 440px;
  }
  .label {
    color: var(--text-2);
    font-size: 13px;
  }
  .check {
    display: inline-flex;
    align-items: center;
    gap: 8px;
    height: 36px;
    white-space: nowrap;
  }
  .check input {
    width: 16px;
    height: 16px;
    accent-color: var(--accent);
  }
  .ask button {
    min-width: 104px;
  }
  .figure.good {
    color: var(--positive);
  }
  .figure.warn {
    color: var(--warning);
  }
  .figure.bad,
  .bad {
    color: var(--negative);
  }
  .wait {
    display: grid;
    place-items: center;
    min-height: 120px;
    text-align: center;
  }
  .list {
    padding: 8px;
  }
  .pad {
    padding: 12px 12px 0;
  }
  .mono-cell {
    font-family: var(--mono);
    font-size: 13px;
  }
  .raw summary {
    cursor: pointer;
    color: var(--text-2);
  }
  .raw pre {
    margin: 16px 0 0;
    font: 400 12px/18px var(--mono);
    white-space: pre-wrap;
    word-break: break-all;
    max-height: 360px;
    overflow: auto;
  }
</style>
