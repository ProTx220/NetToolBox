<script lang="ts">
  // The schedule: one plan for all devices, and exceptions for sites and single devices.
  import { Plus } from '@lucide/svelte'
  import type { BackupOverview, BackupPlan, Device } from '../api'
  import { compare } from '../fleet/fleet.svelte'
  import Led from '../Led.svelte'
  import PlanForm from './PlanForm.svelte'
  import { keeps, when, who, works } from './plans'

  let { data, devices, onChange }: { data: BackupOverview; devices: Device[]; onChange: (d: BackupOverview) => void } = $props()

  let editing = $state<BackupPlan | 'new' | null>(null)

  const main = $derived(data.plans.find((p) => p.scope === 'all')!)
  const rest = $derived(
    data.plans
      .filter((p) => p.scope !== 'all')
      .sort((a, b) => b.scope.localeCompare(a.scope) || compare(who(a, devices), who(b, devices))),
  )
  const count = (p: BackupPlan) => data.devices.filter((d) => d.plan === p.id).length
</script>

<section class="card main">
  <div class="card-head">
    <h2>All devices</h2>
    <p>Sites and devices without a rule of their own follow this one</p>
  </div>
  <dl class="facts">
    <div>
      <dt>State</dt>
      <dd class="led"><Led state={works(main) ? 'on' : 'off'} label="" />{works(main) ? 'On' : 'Off'}</dd>
    </div>
    <div><dt>When</dt><dd>{when(main)}</dd></div>
    <div><dt>Kept of each device</dt><dd>{keeps(main) || 'Nothing'}</dd></div>
    <div><dt>Devices</dt><dd>{count(main)}</dd></div>
  </dl>
  <button class:primary={!works(main)} onclick={() => (editing = main)}>{works(main) ? 'Change' : 'Set up and turn on'}</button>
</section>

<section class="card">
  <div class="head">
    <div class="card-head">
      <h2>Exceptions</h2>
      <p>Another time for a site, or no backups for a device. A rule for a device goes before the one for its site.</p>
    </div>
    <button onclick={() => (editing = 'new')} disabled={!devices.length}><Plus size={16} strokeWidth={1.5} />Add exception</button>
  </div>
  {#if rest.length}
    <div class="table-wrap">
      <table class="data">
        <thead><tr><th>For</th><th>When</th><th>Kept of each device</th><th class="num">Devices</th></tr></thead>
        <tbody>
          {#each rest as p (p.id)}
            <tr
              class="click"
              tabindex="0"
              onclick={() => (editing = p)}
              onkeydown={(e) => {
                if (e.key === 'Enter') editing = p
              }}
            >
              <td>{who(p, devices)} <span class="muted">{p.scope}</span></td>
              <td>{works(p) ? when(p) : 'No backups'}</td>
              <td>{works(p) ? keeps(p) : '—'}</td>
              <td class="num">{count(p)}</td>
            </tr>
          {/each}
        </tbody>
      </table>
    </div>
  {:else}
    <p class="muted">None. Every device follows the rule above.</p>
  {/if}
</section>

{#if editing}
  <PlanForm
    plan={editing === 'new' ? null : editing}
    base={main}
    plans={data.plans}
    now={data.now}
    {devices}
    {onChange}
    onClose={() => (editing = null)}
  />
{/if}

<style>
  .main .facts {
    margin-bottom: 20px;
  }
  .led {
    display: flex;
    align-items: baseline;
    gap: 10px;
  }
  .head {
    display: flex;
    align-items: flex-start;
    justify-content: space-between;
    flex-wrap: wrap;
    gap: 0 24px;
  }
  .head button {
    margin-bottom: 20px;
  }
</style>
