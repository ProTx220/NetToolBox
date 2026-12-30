<script lang="ts" module>
  import type { CfgTree } from '../api'
  // The menu belongs to a device and its firmware version: read it once for each.
  const trees = new Map<string, Promise<CfgTree>>()
</script>

<script lang="ts">
  // The device's own settings menu (from its API specification) with search, and the open page.
  import { ChevronRight, Search } from '@lucide/svelte'
  import { api, type CfgNode, type CfgPage } from '../api'
  import Section from './Section.svelte'
  import { undo } from './undo.svelte'

  let {
    deviceId,
    version,
    menu,
    canUndo = false,
    onNavigate,
  }: { deviceId: string; version: string; menu: string[]; canUndo?: boolean; onNavigate: (menu: string[]) => void } = $props()

  let tree = $state<CfgTree | null>(null)
  let treeError = $state('')
  let page = $state<CfgPage | null>(null)
  let pageError = $state('')
  let query = $state('')
  let open = $state<Record<string, boolean>>({})
  let searchBox: HTMLInputElement | undefined = $state()

  const key = (p: string[]) => p.join('\u001f')
  const pageCount = $derived(tree ? count(tree.root) : 0)
  // A search word this device has: RouterOS menus have no APN.
  const example = $derived(tree?.source.startsWith('RouterOS') ? 'DNS' : 'APN')
  // The menu node of the current address: a group without a page of its own lists its pages.
  const node = $derived.by(() => {
    let n: CfgNode | undefined = tree?.root
    for (const t of menu) n = n?.children?.find((c) => c.title === t)
    return n
  })
  const isGroup = $derived(!!node && !node.page && !!node.children?.length)

  function count(n: CfgNode): number {
    return (n.page ? 1 : 0) + (n.children ?? []).reduce((a, c) => a + count(c), 0)
  }

  $effect(() => {
    const k = `${deviceId} ${version}`
    let p = trees.get(k)
    if (!p) {
      p = api.settingsTree(deviceId)
      trees.set(k, p)
      p.catch(() => trees.delete(k))
    }
    p.then((t) => (tree = t)).catch((e) => (treeError = (e as Error).message))
  })

  $effect(() => {
    // Open the branch of the current page.
    for (let i = 1; i < menu.length; i++) open[key(menu.slice(0, i))] = true
    page = null
    pageError = ''
    if (!menu.length || isGroup) return
    const want = key(menu)
    api
      .settingsPage(deviceId, menu)
      .then((p) => {
        if (key(menu) === want) page = p
      })
      .catch((e) => (pageError = (e as Error).message))
  })

  const results = $derived.by(() => {
    const q = query.trim().toLowerCase()
    if (!tree || q.length < 2) return []
    const out: { path: string[]; hits: string[] }[] = []
    for (const s of tree.search) {
      const inTitle = s.path.some((t) => t.toLowerCase().includes(q))
      const hits = (s.fields ?? []).filter((f) => f.toLowerCase().includes(q)).slice(0, 3)
      if (inTitle || hits.length) out.push({ path: s.path, hits })
    }
    return out.slice(0, 30)
  })

  function go(p: string[]) {
    query = ''
    onNavigate(p)
  }

  function onKey(e: KeyboardEvent) {
    if ((e.ctrlKey || e.metaKey) && e.key.toLowerCase() === 'k') {
      e.preventDefault()
      searchBox?.focus()
    }
  }
</script>

<svelte:window onkeydown={onKey} />

{#snippet branch(nodes: CfgNode[], depth: number)}
  {#each nodes as n (key(n.path))}
    {@const k = key(n.path)}
    {@const kids = n.children ?? []}
    {@const current = key(menu) === k}
    {#if kids.length}
      <div class="node" style="--depth:{depth}">
        <button class="row" class:current aria-expanded={!!open[k]}
          onclick={() => { const was = !!open[k]; open[k] = !was; if (n.page && !was) go(n.path) }}>
          <ChevronRight size={14} strokeWidth={1.5} class={open[k] ? 'chev open' : 'chev'} />
          <span>{n.title}</span>
        </button>
        {#if open[k]}{@render branch(kids, depth + 1)}{/if}
      </div>
    {:else}
      <button class="row leaf" class:current style="--depth:{depth}" aria-current={current ? 'page' : undefined}
        onclick={() => go(n.path)}><span>{n.title}</span></button>
    {/if}
  {/each}
{/snippet}

<div class="settings">
  <aside class="menu" aria-label="Settings menu">
    <label class="search">
      <Search size={16} strokeWidth={1.5} />
      <input bind:this={searchBox} bind:value={query} placeholder="Find a setting" aria-label="Find a page or a setting" />
      <kbd>Ctrl K</kbd>
    </label>

    {#if treeError}
      <p class="bad small">{treeError}</p>
    {:else if !tree}
      <p class="muted small">Reading the device's API specification. The first time it is downloaded from Teltonika</p>
    {:else if query.trim().length >= 2}
      <div class="results">
        {#each results as r (key(r.path))}
          <button class="result" onclick={() => go(r.path)}>
            <span>{r.path.join(' · ')}</span>
            {#if r.hits.length}<small>{r.hits.join(', ')}</small>{/if}
          </button>
        {:else}
          <p class="muted small">Nothing found</p>
        {/each}
      </div>
    {:else}
      <nav>
        {#each tree.root.children ?? [] as top (key(top.path))}
          <p class="top">{top.title}</p>
          {#if top.page}
            <button class="row leaf" class:current={key(menu) === key(top.path)} style="--depth:0" onclick={() => go(top.path)}>
              <span>{top.title}</span>
            </button>
          {/if}
          {@render branch(top.children ?? [], 0)}
        {/each}
      </nav>
    {/if}
  </aside>

  <div class="page-body">
    {#if !menu.length}
      <div class="card intro">
        <h2>Settings of this device</h2>
        <p class="muted">
          {#if tree}{pageCount} pages from {tree.source}, built from what the device itself describes.{:else}Loading the menu.{/if}
          Pick a page on the left, or search by a setting's name: try “MTU” or “{example}”.
        </p>
      </div>
    {:else if isGroup && node}
      <header class="page-title">
        <p class="crumbs">{node.path.slice(0, -1).join(' · ')}</p>
        <h2>{node.title}</h2>
      </header>
      <div class="card group-list">
        {#each node.children ?? [] as c (key(c.path))}
          <button class="row leaf" style="--depth:0" onclick={() => go(c.path)}><span>{c.title}</span></button>
        {/each}
      </div>
    {:else if pageError}
      <div class="card"><p class="bad">{pageError}</p></div>
    {:else if !page}
      <p class="muted">Opening {menu.join(' · ')}</p>
    {:else}
      <header class="page-title">
        <p class="crumbs">{page.path.slice(0, -1).join(' · ')}</p>
        <h2>{page.title}</h2>
      </header>
      {#if canUndo}
        <label class="undo">
          <input type="checkbox" checked={!undo.off[deviceId]} onchange={(e) => (undo.off[deviceId] = !e.currentTarget.checked)} />
          <span>
            Undo a change that cuts the device off
            <small>
              {#if undo.off[deviceId]}Off: after a mistake in an address, a VLAN or the firewall somebody has to go to the device.
              {:else}If it cannot be reached after a change, it goes back to its former settings in 3 minutes and restarts. Untick this to
                change the address it is reached at.{/if}
            </small>
          </span>
        </label>
      {/if}
      {#each page.sections as s (s.path)}
        <Section {deviceId} section={s} />
      {:else}
        <div class="card"><p class="muted">Nothing on this page for this model</p></div>
      {/each}
    {/if}
  </div>
</div>

<style>
  .settings {
    display: grid;
    grid-template-columns: 264px minmax(0, 1fr);
    gap: 24px;
    align-items: start;
  }
  .menu {
    position: sticky;
    top: 0;
    max-height: calc(100vh - 220px);
    overflow: auto;
    display: flex;
    flex-direction: column;
    gap: 8px;
    padding-right: 4px;
  }
  /* In a floating window: as tall as the window, less its title bar and padding. */
  :global(.win-body) .menu {
    max-height: calc(var(--win-h) - 74px);
  }
  .undo {
    display: flex;
    align-items: flex-start;
    gap: 10px;
    max-width: 72ch;
  }
  .undo input {
    flex: none;
    width: 16px;
    height: 16px;
    margin: 2px 0 0;
    accent-color: var(--accent);
  }
  .undo small {
    display: block;
    color: var(--text-3);
    font-size: 12px;
    line-height: 16px;
  }
  .search {
    display: flex;
    align-items: center;
    gap: 8px;
    height: 36px;
    padding: 0 8px 0 12px;
    background: var(--raised);
    border: 1px solid var(--border);
    border-radius: var(--r-control);
    color: var(--text-3);
    flex: none;
  }
  .search input {
    border: none;
    background: transparent;
    height: 34px;
    padding: 0;
    flex: 1;
    min-width: 0;
  }
  .search input:focus-visible {
    outline: none;
  }
  .search:focus-within {
    outline: 2px solid var(--accent);
    outline-offset: 2px;
  }
  kbd {
    font: 11px var(--mono);
    color: var(--text-3);
    border: 1px solid var(--border-strong);
    border-radius: 4px;
    padding: 1px 4px;
  }
  .top {
    margin: 16px 8px 4px;
    font-size: 12px;
    color: var(--text-3);
  }
  nav .top:first-child {
    margin-top: 4px;
  }
  .row {
    display: flex;
    align-items: center;
    gap: 6px;
    width: 100%;
    height: 30px;
    padding: 0 8px 0 calc(8px + var(--depth, 0) * 14px);
    border: none;
    background: transparent;
    color: var(--text-2);
    border-radius: 6px;
    text-align: left;
    font-size: 14px;
  }
  .row span {
    overflow: hidden;
    text-overflow: ellipsis;
    white-space: nowrap;
  }
  .row.leaf {
    padding-left: calc(28px + var(--depth, 0) * 14px);
  }
  .row:hover {
    background: var(--raised);
    color: var(--text);
  }
  .row.current {
    background: var(--nav-active);
    color: var(--text);
    box-shadow: 0 0 0 1px var(--border);
  }
  .row :global(.chev) {
    flex: none;
    color: var(--text-3);
    transition: transform var(--fast) var(--ease);
  }
  .row :global(.chev.open) {
    transform: rotate(90deg);
  }
  .results {
    display: flex;
    flex-direction: column;
    gap: 2px;
  }
  .result {
    display: flex;
    flex-direction: column;
    align-items: flex-start;
    gap: 2px;
    height: auto;
    padding: 8px;
    border: none;
    background: transparent;
    text-align: left;
    border-radius: 6px;
  }
  .result:hover {
    background: var(--raised);
  }
  .result small {
    color: var(--text-3);
    font-size: 12px;
  }
  .page-body {
    display: flex;
    flex-direction: column;
    gap: 16px;
    min-width: 0;
  }
  .page-title h2 {
    font-size: 20px;
    line-height: 28px;
    font-weight: 500;
  }
  .crumbs {
    color: var(--text-3);
    font-size: 13px;
  }
  .group-list {
    padding: 8px;
    display: flex;
    flex-direction: column;
  }
  .group-list .row {
    padding-left: 12px;
  }
  .intro h2 {
    font-size: 15px;
    font-weight: 500;
    margin-bottom: 8px;
  }
  .intro p {
    max-width: 60ch;
  }
  .small {
    font-size: 13px;
    padding: 0 8px;
  }
  .bad {
    color: var(--negative);
  }
  @media (max-width: 900px) {
    .settings {
      grid-template-columns: 1fr;
    }
    .menu {
      position: static;
      max-height: 320px;
    }
  }
</style>
