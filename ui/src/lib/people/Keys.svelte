<script lang="ts">
  // API keys: how programs get in.
  import { Plus } from '@lucide/svelte'
  import { onMount } from 'svelte'
  import { api, type ApiKey, type Device } from '../api'
  import Confirm from '../Confirm.svelte'
  import { ago, date } from '../format'
  import KeyForm from './KeyForm.svelte'
  import { keyRoleName, sitesText } from './people'

  let { devices }: { devices: Device[] } = $props()

  let keys = $state<ApiKey[] | null>(null)
  let adding = $state(false)
  let removing = $state<ApiKey | null>(null)
  let notice = $state('')
  let error = $state('')

  async function load() {
    try {
      keys = await api.keys()
      error = ''
    } catch (e) {
      error = (e as Error).message
    }
  }
  onMount(load)

  async function saved(text: string) {
    notice = text
    await load()
  }

  const lately = (iso: string) => (Date.now() - Date.parse(iso) < 48 * 3600_000 ? ago(iso) : date(iso))
  const over = (k: ApiKey) => !!k.expires && new Date(k.expires).getTime() <= Date.now()
</script>

<div class="toolbar">
  <p class="muted" role="status">{notice || (keys?.length ? (keys.length === 1 ? '1 key' : `${keys.length} keys`) : '')}</p>
  <span class="spacer"></span>
  <button onclick={() => (adding = true)}><Plus size={16} strokeWidth={1.5} />Add key</button>
</div>
{#if error}<p class="bad" role="alert">{error}</p>{/if}

{#if keys}
  <div class="card list">
    {#if !keys.length}
      <p class="muted none">No keys yet. A key lets a program read this server without a user's password: Prometheus, a dashboard, a script.</p>
    {:else}
      <div class="table-wrap">
        <table class="data">
          <thead><tr><th>Name</th><th>Access</th><th>Sites</th><th>Last used</th><th>Expires</th><th aria-label="Actions"></th></tr></thead>
          <tbody>
            {#each keys as k (k.id)}
              <tr>
                <td>
                  <p class="name">{k.name}</p>
                  <p class="sub"><span class="mono">{k.start}…</span> by {k.by}, {date(k.created)}</p>
                </td>
                <td>{keyRoleName(k.role)}</td>
                <td class="sites" title={sitesText(k)}>{sitesText(k)}</td>
                <td><p>{k.used ? lately(k.used) : 'Never'}</p>{#if k.ip}<p class="sub">{k.ip}</p>{/if}</td>
                <td class:bad={over(k)}>{over(k) ? 'Expired' : k.expires ? date(k.expires) : 'Never'}</td>
                <td class="end"><button class="quiet" onclick={() => (removing = k)} aria-label="Remove {k.name}">Remove</button></td>
              </tr>
            {/each}
          </tbody>
        </table>
      </div>
    {/if}
  </div>
{/if}

{#if adding}
  <KeyForm {devices} onSaved={saved} onClose={() => (adding = false)} />
{/if}
{#if removing}
  {@const k = removing}
  <Confirm
    title="Remove {k.name}?"
    text="The program that uses this key is refused at once. A removed key cannot be brought back."
    action="Remove"
    danger
    onConfirm={async () => {
      await api.deleteKey(k.id)
      await saved(`${k.name} is removed`)
    }}
    onClose={() => (removing = null)}
  />
{/if}

<style>
  .list {
    padding: 8px;
  }
  .data td {
    height: 56px;
  }
  .name {
    font-weight: 500;
  }
  .sub {
    color: var(--text-3);
    font-size: 13px;
    line-height: 16px;
  }
  .none {
    padding: 16px 12px;
  }
  .data .sites {
    max-width: 240px;
    overflow: hidden;
    text-overflow: ellipsis;
  }
  .end {
    text-align: end;
  }
  .bad {
    color: var(--negative);
  }
</style>
