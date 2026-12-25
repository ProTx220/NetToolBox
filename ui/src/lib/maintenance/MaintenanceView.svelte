<script lang="ts">
  import Backup from './Backup.svelte'
  import Kept from '../backups/Kept.svelte'
  import Firmware from './Firmware.svelte'

  let { deviceId, caps, online, name, restoreNote = '' }: { deviceId: string; caps: string[]; online: boolean; name: string; restoreNote?: string } = $props()
</script>

<div class="cols">
  {#if caps.includes('firmware')}<Firmware {deviceId} {online} {name} fromFile={caps.includes('firmware-file')} />{/if}
  {#if caps.includes('backup')}<Backup {deviceId} {online} {name} restore={caps.includes('restore')} plain={caps.includes('backup-plain')} {restoreNote} />
    <Kept {deviceId} {online} {name} restore={caps.includes('restore')} />{/if}
</div>

<style>
  .cols {
    display: grid;
    grid-template-columns: minmax(0, 3fr) minmax(320px, 2fr);
    gap: 16px;
    align-items: start;
  }
  @media (max-width: 1100px) {
    .cols {
      grid-template-columns: 1fr;
    }
  }
</style>
