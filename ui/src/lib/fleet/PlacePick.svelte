<script lang="ts">
  // Sites, and groups in them. A chosen site has all its groups in it.
  import type { Device, Group } from '../api'
  import { compare, groupsOf, sameGroup, sitesOf } from './fleet.svelte'

  let {
    devices,
    sites = $bindable(),
    groups = $bindable(),
  }: { devices: Device[]; sites: string[]; groups: Group[] } = $props()

  // What was chosen before stays in the list when no device is there any more.
  // svelte-ignore state_referenced_locally
  const [oldSites, oldGroups] = [[...sites], [...groups]]
  const places = $derived.by(() => {
    const all = groupsOf(devices)
    for (const g of oldGroups) if (!all.some((x) => sameGroup(x, g))) all.push(g)
    const names = [...new Set([...sitesOf(devices), ...oldSites, ...all.map((g) => g.site).filter(Boolean)])].sort(compare)
    if (all.some((g) => !g.site)) names.push('')
    return names.map((site) => ({ site, groups: all.filter((g) => g.site === site) }))
  })

  function pickSite(site: string, on: boolean) {
    sites = on ? [...sites, site] : sites.filter((s) => s !== site)
    if (on) groups = groups.filter((g) => g.site !== site) // they are in it
  }
  function pickGroup(g: Group, on: boolean) {
    groups = on ? [...groups, { site: g.site, name: g.name }] : groups.filter((x) => !sameGroup(x, g))
  }
</script>

<div class="places">
  {#each places as p (p.site)}
    <div class="place">
      {#if p.site}
        <label class="check"><input type="checkbox" checked={sites.includes(p.site)} onchange={(e) => pickSite(p.site, e.currentTarget.checked)} />{p.site}</label>
      {:else}
        <span class="muted">Without a site</span>
      {/if}
      {#each p.groups as g (g.name)}
        {@const whole = !!p.site && sites.includes(p.site)}
        <label class="check group">
          <input
            type="checkbox"
            checked={whole || groups.some((x) => sameGroup(x, g))}
            disabled={whole}
            onchange={(e) => pickGroup(g, e.currentTarget.checked)}
          />{g.name}
        </label>
      {/each}
    </div>
  {/each}
</div>

<style>
  .places {
    display: flex;
    flex-wrap: wrap;
    align-items: flex-start;
    gap: 8px 24px;
    max-height: 200px;
    overflow: auto;
    padding: 2px;
  }
  .place {
    display: flex;
    flex-direction: column;
    gap: 6px;
    min-width: 0;
  }
  .check {
    display: inline-flex;
    align-items: center;
    gap: 8px;
    font-weight: 400;
  }
  .check input {
    width: 16px;
    height: 16px;
    margin: 0;
    flex: none;
    accent-color: var(--accent);
  }
  .group {
    padding-left: 24px;
  }
</style>
