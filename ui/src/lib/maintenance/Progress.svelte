<script lang="ts">
  // percent = null: something is going on, but nobody can say how far it is.
  let { text, percent = null }: { text: string; percent?: number | null } = $props()
</script>

<div class="progress" role="status">
  <div class="line">
    <span>{text}</span>
    {#if percent !== null}<span class="mono">{Math.round(percent)}%</span>{/if}
  </div>
  {#if percent !== null}
    <div class="track" role="progressbar" aria-valuenow={Math.round(percent)} aria-valuemin="0" aria-valuemax="100">
      <div class="bar" style="transform: scaleX({Math.max(0, Math.min(100, percent)) / 100})"></div>
    </div>
  {/if}
</div>

<style>
  .progress {
    display: flex;
    flex-direction: column;
    gap: 8px;
  }
  .line {
    display: flex;
    justify-content: space-between;
    color: var(--text-2);
  }
  .track {
    height: 4px;
    border-radius: 2px;
    background: var(--raised);
    overflow: hidden;
  }
  .bar {
    height: 100%;
    background: var(--accent);
    transform-origin: left;
    transition: transform var(--mid) var(--ease);
  }
</style>
