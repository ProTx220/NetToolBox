<script lang="ts">
  // The power (PoE) of one port: off, on, and off and on again, which restarts what hangs on it.
  import { Plug, RotateCw, Unplug } from '@lucide/svelte'
  import { api, type Iface } from '../api'
  import Confirm from '../Confirm.svelte'
  import { num } from '../format'

  let { deviceId, name, port, online, onError }: { deviceId: string; name: string; port: Iface; online: boolean; onError: (e: unknown) => void } =
    $props()

  let asking = $state<'' | 'off' | 'cycle'>('')
  let busy = $state(false)
  const off = $derived(port.poeMode === 'off')

  async function on() {
    busy = true
    try {
      await api.portPower(deviceId, 'on', port.id)
    } catch (e) {
      onError(e)
    } finally {
      busy = false
    }
  }
</script>

<span class="power">
  {#if off}
    <button class="quiet" disabled={!online || busy} onclick={on} aria-label="Turn the power of {port.id} on">
      <Plug size={16} strokeWidth={1.5} />Power on
    </button>
  {:else}
    {#if port.poeWatts}
      <button class="quiet" disabled={!online} onclick={() => (asking = 'cycle')} aria-label="Restart the power of {port.id}">
        <RotateCw size={16} strokeWidth={1.5} />Restart
      </button>
    {/if}
    <button class="quiet" disabled={!online} onclick={() => (asking = 'off')} aria-label="Turn the power of {port.id} off">
      <Unplug size={16} strokeWidth={1.5} />Power off
    </button>
  {/if}
</span>

{#if asking}
  <Confirm
    title={asking === 'off' ? `Turn the power of ${port.id} off?` : `Restart the power of ${port.id}?`}
    text="{port.poeWatts
      ? `What hangs on this port of ${name} takes ${num(port.poeWatts, 1, 'W')} from it and ${asking === 'off' ? 'goes out' : 'restarts'}.`
      : `Nothing takes power from this port of ${name} now.`} {asking === 'off' ? 'The port gives no power until it is turned on again. The data link stays.' : 'It takes a minute or two to come back.'}"
    action={asking === 'off' ? 'Power off' : 'Restart power'}
    danger={asking === 'off' && !!port.poeWatts}
    onConfirm={() => api.portPower(deviceId, asking as 'off' | 'cycle', port.id)}
    onClose={() => (asking = '')}
  />
{/if}

<style>
  .power {
    display: inline-flex;
    justify-content: flex-end;
    white-space: nowrap;
  }
</style>
