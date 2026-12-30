<script lang="ts">
  import { tick } from 'svelte'
  import { api, type Dashboard } from '../lib/api'
  import type { DashListItem } from '../lib/dashboard-helpers'
  import { toast, toastError } from '../lib/toasts'
  import Modal from './Modal.svelte'
  import Icon from './Icon.svelte'

  let {
    source,
    dashboards,
    onClose,
  }: {
    source: { kind: 'item' | 'group'; id: string; title: string }
    dashboards: DashListItem[]
    onClose: () => void
  } = $props()

  let target = $state<{ dashboard: DashListItem; details: Promise<Dashboard> } | null>(null)
  let copyingId = $state('')
  let backButton = $state<HTMLButtonElement>()

  async function chooseDashboard(dashboard: DashListItem) {
    if (source.kind === 'group') {
      await copy(dashboard)
      return
    }
    target = { dashboard, details: api.getDashboard(dashboard.id) }
    await tick()
    backButton?.focus()
  }

  async function back() {
    const id = target?.dashboard.id
    target = null
    await tick()
    document.getElementById(`copy-target-${id}`)?.focus()
  }

  async function copy(dashboard: DashListItem, group?: { id: string; title: string }) {
    if (copyingId) return
    copyingId = group?.id ?? dashboard.id
    try {
      if (group) {
        await api.cloneItemToGroup(source.id, dashboard.id, group.id)
        toast.success(`Item copied to ${dashboard.name} / ${group.title}`)
      } else {
        await api.cloneGroupToDashboard(source.id, dashboard.id)
        toast.success(`Group copied to ${dashboard.name}`)
      }
      onClose()
    } catch (e) {
      toastError(e, `Could not copy ${source.kind}`)
    } finally {
      copyingId = ''
    }
  }
</script>

{#snippet row(id: string, title: string, subtitle: string, icon: string | undefined, iconDark: string | undefined, select: () => void)}
  <button
    type="button"
    id={`copy-target-${id}`}
    disabled={!!copyingId}
    class="flex w-full items-center gap-3 rounded-btn border border-transparent px-3 py-2.5 text-left hover:border-border hover:bg-surface-2 disabled:cursor-wait disabled:opacity-60"
    onclick={select}
  >
    {#if icon}
      <Icon {icon} {iconDark} size={20} />
    {:else}
      <span class="flex h-5 w-5 shrink-0 items-center justify-center rounded bg-primary-soft text-[10px] font-semibold text-primary"
        >{target ? 'G' : 'D'}</span
      >
    {/if}
    <span class="min-w-0 flex-1">
      <span class="block truncate text-sm font-medium">{title}</span>
      {#if subtitle}<span class="block truncate text-xs text-text-subtle">{subtitle}</span>{/if}
    </span>
    {#if copyingId === id}
      <span class="text-xs text-text-muted">Copying…</span>
    {:else if !target}
      <span class="text-text-subtle" aria-hidden="true">›</span>
    {/if}
  </button>
{/snippet}

<Modal
  open
  title={source.kind === 'item' ? 'Copy item' : 'Copy group'}
  description={target ? `Choose a group on “${target.dashboard.name}” for “${source.title}”.` : `Choose a dashboard for “${source.title}”.`}
  onOpenChange={(open) => {
    if (!open) onClose()
  }}
>
  <div class="space-y-1">
    {#if target}
      {@const dashboard = target.dashboard}
      <button
        bind:this={backButton}
        type="button"
        class="mb-2 flex items-center gap-2 rounded-btn px-3 py-2 text-sm text-primary hover:bg-surface-2"
        disabled={!!copyingId}
        onclick={back}
        aria-label="Back to dashboards"
      >
        <span aria-hidden="true">←</span> Back
      </button>
      {#await target.details}
        <p role="status" class="px-3 py-4 text-sm text-text-muted">Loading groups…</p>
      {:then details}
        {#each details.groups ?? [] as group (group.id)}
          {@render row(group.id, group.title, group.description, group.icon, group.iconDark, () => copy(dashboard, group))}
        {:else}
          <p class="rounded-btn bg-surface-2 p-4 text-sm text-text-muted">
            This dashboard has no groups. Create a group there first or choose another dashboard.
          </p>
        {/each}
      {:catch}
        <p role="alert" class="px-3 py-4 text-sm text-danger">Could not load groups. Go back and try again.</p>
      {/await}
    {:else}
      {#each dashboards as dashboard (dashboard.id)}
        {@render row(dashboard.id, dashboard.name, dashboard.ownerUsername, dashboard.icon, dashboard.iconDark, () => chooseDashboard(dashboard))}
      {:else}
        <p class="rounded-btn bg-surface-2 p-4 text-sm text-text-muted">No other editable dashboards are available.</p>
      {/each}
    {/if}
  </div>
  <div class="mt-4 flex justify-end">
    <button
      type="button"
      disabled={!!copyingId}
      class="rounded-btn px-3 py-2 text-sm text-text-muted hover:bg-surface-2 disabled:opacity-50"
      onclick={onClose}>Cancel</button
    >
  </div>
</Modal>
