<script lang="ts">
  // What is known of one vulnerability, in words.
  import type { KnownVuln } from '../api'
  import { day } from './vulns'

  let { v, fix = '', vague = false }: { v: KnownVuln; fix?: string; vague?: boolean } = $props()

  const host = (u: string) => new URL(u).hostname.replace(/^www\./, '')
  const facts = $derived(
    [
      fix,
      v.published ? `Published ${day(v.published)}` : '',
      v.claimed && !vague ? 'Versions as the vendor or the finder told them, not checked by NVD' : '',
    ].filter(Boolean),
  )
</script>

<div class="text">
  {#if v.exploited}<p class="attacked">Used in attacks, known since {day(v.exploited)}</p>{/if}
  <p>{v.text}</p>
  {#if facts.length}<p class="when">{facts.join('. ')}.</p>{/if}
  {#if v.links?.length}
    <p class="links">
      {#each v.links as u (u)}<a href={u} target="_blank" rel="noreferrer noopener" title={u}>{host(u)}</a>{/each}
    </p>
  {/if}
</div>

<style>
  .text {
    display: flex;
    flex-direction: column;
    gap: 4px;
    max-width: 76ch;
    overflow-wrap: anywhere;
    color: var(--text-2);
  }
  .attacked {
    color: var(--negative);
  }
  .when {
    font-size: 13px;
    color: var(--text-3);
  }
  .links {
    display: flex;
    flex-wrap: wrap;
    gap: 4px 16px;
    font-size: 13px;
  }
</style>
