<script lang="ts">
  // Who may sign in.
  import { Plus } from '@lucide/svelte'
  import { onMount } from 'svelte'
  import { api, type Device, type User } from '../api'
  import { ago } from '../format'
  import Led from '../Led.svelte'
  import { me } from '../me.svelte'
  import { roleName, sitesText } from './people'
  import UserForm from './UserForm.svelte'

  let { devices, reload }: { devices: Device[]; reload: () => Promise<void> } = $props()

  let users = $state<User[] | null>(null)
  let editing = $state<User | 'new' | null>(null)
  let notice = $state('')
  let error = $state('')

  async function load() {
    try {
      users = await api.users()
      error = ''
    } catch (e) {
      error = (e as Error).message
    }
  }
  onMount(load)

  async function saved(text: string) {
    notice = text
    await Promise.all([load(), reload()])
  }

  const remark = (u: User) =>
    u.off ? 'Switched off' : u.renew ? 'Has not chosen a password yet' : u.id === me.user?.id ? 'You' : ''
</script>

<div class="toolbar">
  <p class="muted" role="status">{notice || (users ? (users.length === 1 ? '1 user' : `${users.length} users`) : '')}</p>
  <span class="spacer"></span>
  <button onclick={() => (editing = 'new')}><Plus size={16} strokeWidth={1.5} />Add user</button>
</div>
{#if error}<p class="bad" role="alert">{error}</p>{/if}

{#if users}
  <div class="card list">
    <div class="table-wrap">
      <table class="data">
        <thead><tr><th>Name</th><th>Role</th><th>Sites</th><th>Second factor</th><th>Last seen</th></tr></thead>
        <tbody>
          {#each users as u (u.id)}
            <tr class="click" tabindex="0" onclick={() => (editing = u)} onkeydown={(e) => e.key === 'Enter' && (editing = u)}>
              <td>
                <div class="who">
                  <Led state={u.off ? 'off' : u.renew ? 'warn' : 'on'} label="" />
                  <div>
                    <p class="name">{u.name}</p>
                    {#if remark(u)}<p class="sub">{remark(u)}</p>{/if}
                  </div>
                </div>
              </td>
              <td>{roleName(u.role)}</td>
              <td class="sites" title={sitesText(u)}>{sitesText(u)}</td>
              <td>{u.totp ? 'On' : 'Off'}</td>
              <td>{u.seen ? ago(u.seen) : 'Never'}</td>
            </tr>
          {/each}
        </tbody>
      </table>
    </div>
  </div>
{/if}

{#if editing}
  <UserForm user={editing === 'new' ? null : editing} {devices} onSaved={saved} onClose={() => (editing = null)} />
{/if}

<style>
  .list {
    padding: 8px;
  }
  .click td {
    height: 56px;
  }
  .who {
    display: flex;
    align-items: center;
    gap: 12px;
  }
  .name {
    font-weight: 500;
  }
  .sub {
    color: var(--text-3);
    font-size: 13px;
    line-height: 16px;
  }
  .data .sites {
    max-width: 280px;
    overflow: hidden;
    text-overflow: ellipsis;
  }
  .bad {
    color: var(--negative);
  }
</style>
