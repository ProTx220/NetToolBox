<script lang="ts">
  // One's own account: password, second factor, where one is signed in.
  import { LogOut } from '@lucide/svelte'
  import { onMount } from 'svelte'
  import { api, type SessionView } from '../api'
  import { ago, dateTime } from '../format'
  import { me } from '../me.svelte'
  import PasswordDialog from './PasswordDialog.svelte'
  import { browserName, roleName, sitesText } from './people'
  import SecondFactor from './SecondFactor.svelte'

  let { onSignOut, reload }: { onSignOut: () => void; reload: () => Promise<void> } = $props()

  let dialog = $state<'' | 'password' | 'factor'>('')
  let sessions = $state<SessionView[]>([])
  let notice = $state('')
  let error = $state('')
  const user = $derived(me.user)

  async function load() {
    try {
      sessions = await api.sessions()
      error = ''
    } catch (e) {
      error = (e as Error).message
    }
  }
  onMount(load)

  async function endOthers() {
    try {
      await api.endSessions()
      notice = 'Signed out everywhere else'
      await load()
    } catch (e) {
      error = (e as Error).message
    }
  }

  async function changed(text: string) {
    notice = text
    await Promise.all([reload(), load()])
  }
</script>

{#if notice}<p class="muted" role="status">{notice}</p>{/if}
{#if error}<p class="bad" role="alert">{error}</p>{/if}

{#if user}
  <div class="card">
    <dl class="facts">
      <div><dt>Name</dt><dd>{user.name}</dd></div>
      <div><dt>Role</dt><dd>{roleName(user.role)}</dd></div>
      <div><dt>Sites</dt><dd title={sitesText(user)}>{sitesText(user)}</dd></div>
      <div><dt>Password</dt><dd class="with"><button onclick={() => (dialog = 'password')}>Change</button></dd></div>
      <div>
        <dt>Second factor</dt>
        <dd class="with">
          <span>{user.totp ? 'On' : 'Off'}</span>
          <button onclick={() => (dialog = 'factor')}>{user.totp ? 'Turn off' : 'Turn on'}</button>
        </dd>
      </div>
    </dl>
  </div>

  <div class="card">
    <div class="row">
      <h2>Signed in</h2>
      {#if sessions.length > 1}<button onclick={endOthers}>Sign out everywhere else</button>{/if}
    </div>
    <ul>
      {#each sessions as s (s.id)}
        <li>
          <div>
            <p>{browserName(s.agent)}</p>
            <p class="sub">{s.ip}, since {dateTime(s.created)}</p>
          </div>
          <span class="muted">{s.this ? 'This browser' : ago(s.used)}</span>
        </li>
      {/each}
    </ul>
  </div>

  <div><button onclick={onSignOut}><LogOut size={16} strokeWidth={1.5} />Sign out</button></div>
{/if}

{#if dialog === 'password'}
  <PasswordDialog onSaved={() => changed('The password is changed, and you are signed out everywhere else')} onClose={() => (dialog = '')} />
{:else if dialog === 'factor'}
  <SecondFactor on={!!user?.totp} onChanged={changed} onClose={() => (dialog = '')} />
{/if}

<style>
  .card {
    max-width: 720px;
  }
  .facts > div {
    min-height: 48px;
  }
  .with {
    display: flex;
    align-items: center;
    gap: 12px;
    overflow: visible;
  }
  .row {
    display: flex;
    align-items: center;
    justify-content: space-between;
    flex-wrap: wrap;
    gap: 8px;
    min-height: 32px;
    margin-bottom: 8px;
  }
  h2 {
    font-size: 15px;
    line-height: 20px;
    font-weight: 500;
  }
  ul {
    list-style: none;
    margin: 0;
    padding: 0;
  }
  li {
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 16px;
    min-height: 56px;
    border-top: 1px solid var(--border);
  }
  li:first-child {
    border-top: none;
  }
  .sub {
    color: var(--text-3);
    font-size: 13px;
    line-height: 16px;
  }
  .bad {
    color: var(--negative);
  }
</style>
