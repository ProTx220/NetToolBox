<script lang="ts">
  // The signature detail: a panel LED. Used only where a state is live.
  type State = 'on' | 'warn' | 'fault' | 'off'
  let { state = 'off', label }: { state?: State; label?: string } = $props()
</script>

<span class="led {state}" role="img" aria-label={label ?? state}></span>

<style>
  .led {
    display: inline-block;
    width: 8px;
    height: 8px;
    border-radius: 50%;
    flex: none;
    background: var(--text-3);
    opacity: 0.45;
    box-shadow: inset 0 1px 0 rgb(255 255 255 / 0.35), inset 0 -1px 1px rgb(0 0 0 / 0.3);
    transition:
      background-color var(--mid) var(--ease),
      opacity var(--mid) var(--ease);
  }
  .on {
    background: var(--positive);
    opacity: 1;
  }
  .warn {
    background: var(--warning);
    opacity: 1;
  }
  .fault {
    background: var(--negative);
    opacity: 1;
  }
</style>
