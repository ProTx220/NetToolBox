<script lang="ts">
  import { link } from '../router.svelte'
  let { tab }: { tab: string } = $props()
  const TABS = [
    { key: '', href: '/map', label: 'Links' },
    { key: 'places', href: '/map/places', label: 'Places' },
  ]
</script>

<nav class="tabs" aria-label="Map">
  {#each TABS as t (t.key)}
    <a href={t.href} onclick={link} class:active={tab === t.key} aria-current={tab === t.key ? 'page' : undefined}>{t.label}</a>
  {/each}
</nav>

<style>
  .tabs {
    display: flex;
    gap: 4px;
    border-bottom: 1px solid var(--border);
    margin-top: -8px;
  }
  .tabs a {
    padding: 8px 12px 12px;
    color: var(--text-2);
    text-decoration: none;
    border-bottom: 2px solid transparent;
    transition: color var(--fast) var(--ease);
  }
  .tabs a:hover,
  .tabs a.active {
    color: var(--text);
  }
  .tabs a.active {
    border-bottom-color: var(--accent);
  }
</style>
