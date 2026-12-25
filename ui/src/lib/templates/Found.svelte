<script lang="ts">
  // What differs on one device: how it has to be, and how it is.
  import { onMount } from 'svelte'
  import { api, type Change, type TemplateFound } from '../api'
  import { link } from '../router.svelte'

  let { template, device }: { template: string; device: string } = $props()

  let found = $state<TemplateFound | null>(null)
  let error = $state('')

  onMount(async () => {
    try {
      found = await api.templateFound(template, device)
    } catch (e) {
      error = (e as Error).message
    }
  })

  const groups = $derived.by(() => {
    const out: { path: string; menu: string[]; section: string; rows: Change[] }[] = []
    for (const c of found?.changes ?? []) {
      if (out[out.length - 1]?.path !== c.path) out.push({ path: c.path, menu: c.menu, section: c.section, rows: [] })
      out[out.length - 1].rows.push(c)
    }
    return out
  })
  const say = (v: string) => (v === 'true' ? 'On' : v === 'false' ? 'Off' : v || 'not set')
  const whole = (c: Change) => (c.kind === 'reordered' ? 'Order' : c.kind === 'removed' ? 'Missing' : 'Should not be there')
</script>

{#if error}
  <p class="bad">{error}</p>
{:else if !found}
  <p class="muted">Loading</p>
{:else}
  {#each groups as g (g.path)}
    <section>
      <h3>
        <a href={`/devices/${device}/settings/${g.menu.map(encodeURIComponent).join('/')}`} onclick={link}>{g.menu.join(' / ')}</a>
        {#if g.section && g.section !== g.menu[g.menu.length - 1]}<span>{g.section}</span>{/if}
      </h3>
      <dl>
        {#each g.rows as c, i (i)}
          <div class:entry={!c.field && c.kind !== 'reordered'}>
            <dt>
              {#if c.item}<b>{c.item}</b>{/if}
              <span>{c.field ? c.label : whole(c)}</span>
            </dt>
            {#if c.field || c.kind === 'reordered'}
              <dd><small>Should be</small><span class="value">{say(c.before)}</span></dd>
              <dd><small>Is</small><span class="value now">{say(c.after)}</span></dd>
            {:else}
              <dd class="wide">{c.before || c.after}</dd>
            {/if}
            {#if c.blocked}<p>Cannot be changed from here: {c.blocked}</p>{/if}
          </div>
        {/each}
      </dl>
    </section>
  {/each}
  {#if found.count > found.changes.length}<p class="muted">And {found.count - found.changes.length} more</p>{/if}
  {#each found.skipped as s, i (i)}
    <p class="muted">{[...s.menu, ...(s.section && s.section !== s.menu[s.menu.length - 1] ? [s.section] : [])].join(' / ')}: {s.reason}</p>
  {/each}
  {#if !found.changes.length && !found.skipped.length}<p class="muted">No differences</p>{/if}
{/if}

<style>
  section + section {
    margin-top: 16px;
  }
  h3 {
    font-size: 13px;
    font-weight: 500;
    display: flex;
    flex-wrap: wrap;
    gap: 4px 12px;
  }
  h3 a {
    color: var(--text);
    text-decoration: none;
  }
  h3 a:hover {
    text-decoration: underline;
  }
  h3 span {
    color: var(--text-2);
    font-weight: 400;
  }
  dl {
    margin: 4px 0 0;
  }
  dl > div {
    display: grid;
    grid-template-columns: minmax(0, 1.2fr) minmax(0, 1fr) minmax(0, 1fr);
    gap: 4px 16px;
    padding: 8px 0;
    border-top: 1px solid var(--border);
    overflow-wrap: anywhere;
    white-space: normal;
  }
  dl > .entry {
    grid-template-columns: minmax(0, 1.2fr) minmax(0, 2fr);
  }
  dt b,
  dt span {
    display: block;
    font-weight: 400;
  }
  dt b {
    font-weight: 500;
  }
  dt b + span {
    color: var(--text-2);
  }
  dd {
    margin: 0;
    font-size: 13px;
  }
  dd small {
    display: block;
    color: var(--text-3);
    font-size: 12px;
    line-height: 16px;
  }
  .value {
    white-space: pre-line;
    font-family: var(--mono);
  }
  .now {
    color: var(--warning);
  }
  dl p {
    grid-column: 1 / -1;
    color: var(--text-3);
    font-size: 13px;
  }
  section ~ p {
    margin-top: 12px;
    font-size: 13px;
    white-space: normal;
  }
  .bad {
    color: var(--negative);
  }
  @media (max-width: 640px) {
    dl > div,
    dl > .entry {
      grid-template-columns: minmax(0, 1fr) minmax(0, 1fr);
    }
    dt,
    dd.wide {
      grid-column: 1 / -1;
    }
  }
</style>
