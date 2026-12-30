<script lang="ts">
  import { untrack } from 'svelte'
  import type { ImportPreview } from '../lib/api'
  import Modal from './Modal.svelte'

  let {
    preview,
    onCancel,
    onImport,
  }: {
    preview: ImportPreview
    onCancel: () => void
    onImport: (targetId?: string) => Promise<void>
  } = $props()

  let targetId = $state(untrack(() => preview.matchId))
  let target = $derived(preview.targets.find((d) => d.id === targetId))
  let busy = $state(false)
  let error = $state('')

  async function submit(id?: string) {
    if (busy) return
    busy = true
    error = ''
    try {
      await onImport(id)
    } catch (e) {
      error = e instanceof Error ? e.message : 'Could not import dashboard'
    } finally {
      busy = false
    }
  }
</script>

<Modal
  open
  title="Import dashboard"
  description={preview.name}
  onOpenChange={(open) => {
    if (!open && !busy) onCancel()
  }}
>
  <div class="space-y-4 text-sm">
    {#if preview.targets.length}
      <label class="block">
        <span class="mb-1 block text-xs text-text-muted">Dashboard to replace</span>
        <select
          class="h-10 w-full rounded-btn border border-border bg-bg-elevated px-3"
          bind:value={targetId}
          disabled={busy}
          onchange={() => (error = '')}
        >
          <option value="">None — create a new dashboard</option>
          {#each preview.targets as d (d.id)}
            <option value={d.id}>{d.name} (/{d.slug})</option>
          {/each}
        </select>
      </label>
      {#if target && preview.matchId === target.id}
        <p class="text-xs text-text-muted">{preview.matchBy === 'id' ? 'Matched by dashboard ID.' : 'This file has no ID. Matched by URL slug.'}</p>
      {/if}
    {/if}

    <table class="w-full text-right tabular-nums">
      <thead class="text-xs text-text-muted">
        <tr
          ><th class="text-left font-normal">Content</th>{#if target}<th class="font-normal">Current</th>{/if}<th class="font-normal">From file</th
          ></tr
        >
      </thead>
      <tbody>
        <tr
          ><th class="pt-2 text-left font-normal">Groups</th>{#if target}<td class="pt-2">{target.groupCount}</td>{/if}<td class="pt-2"
            >{preview.groupCount}</td
          ></tr
        >
        <tr
          ><th class="text-left font-normal">Items</th>{#if target}<td>{target.itemCount}</td>{/if}<td>{preview.itemCount}</td></tr
        >
      </tbody>
    </table>

    {#if target}
      <p class="rounded-btn bg-danger-soft p-3 text-sm break-words">
        <strong>Replace /{target.slug}?</strong> This permanently overwrites the name, settings, groups and items. The URL, visibility, Main and Default
        settings stay the same.
      </p>
    {/if}
    {#if preview.skipCopyHotkey}
      <p class="text-xs text-text-muted">The dashboard shortcut is already in use. A new copy will omit it.</p>
    {/if}
    {#if error}<p role="alert" class="text-danger">{error}</p>{/if}
    <div class="flex flex-wrap justify-end gap-2">
      <button type="button" class="rounded-btn px-3 py-2 text-text-muted hover:bg-surface-2" disabled={busy} onclick={onCancel}>Cancel</button>
      <button
        type="button"
        class="rounded-btn bg-primary px-3 py-2 font-medium text-primary-fg disabled:opacity-50"
        disabled={busy}
        onclick={() => submit()}>Create copy</button
      >
      {#if target}
        <button
          type="button"
          class="rounded-btn bg-danger px-3 py-2 font-medium text-white disabled:opacity-50"
          disabled={busy}
          onclick={() => submit(targetId)}>Replace</button
        >
      {/if}
    </div>
  </div>
</Modal>
