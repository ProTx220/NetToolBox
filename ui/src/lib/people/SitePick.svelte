<script lang="ts">
  // Which devices somebody sees: all of them, or those of some sites.
  let { known, limited = $bindable(), sites = $bindable() }: { known: string[]; limited: boolean; sites: string[] } = $props()

  function pick(site: string, on: boolean) {
    sites = on ? [...sites, site] : sites.filter((s) => s !== site)
  }
</script>

<fieldset>
  <legend>Devices</legend>
  <label class="check"><input type="radio" name="limited" value={false} bind:group={limited} /><span>All</span></label>
  <label class="check">
    <input type="radio" name="limited" value={true} bind:group={limited} disabled={!known.length} />
    <span>Only some sites{#if !known.length}<small>No device has a site yet</small>{/if}</span>
  </label>
  {#if limited}
    <div class="sites">
      {#each known as s (s)}
        <label class="check">
          <input type="checkbox" checked={sites.includes(s)} onchange={(e) => pick(s, e.currentTarget.checked)} /><span>{s}</span>
        </label>
      {/each}
    </div>
  {/if}
</fieldset>

<style>
  fieldset {
    border: 0;
    margin: 0;
    padding: 0;
    min-width: 0;
    display: flex;
    flex-direction: column;
    gap: 10px;
  }
  legend {
    padding: 0;
    margin-bottom: 8px;
    font-weight: 500;
  }
  .check small {
    display: block;
  }
  .sites {
    display: grid;
    grid-template-columns: repeat(auto-fill, minmax(160px, 1fr));
    gap: 8px 16px;
    padding-left: 26px;
    max-height: 200px;
    overflow: auto;
  }
</style>
