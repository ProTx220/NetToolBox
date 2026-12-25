<script lang="ts">
  // Tags as chips in a field. Enter or a comma adds what is typed, Backspace in the empty field takes the last back.
  import { X } from '@lucide/svelte'

  let {
    tags = $bindable([]),
    known = [],
    id,
    placeholder = 'Optional',
  }: { tags?: string[]; known?: string[]; id: string; placeholder?: string } = $props()

  let text = $state('')
  const has = (t: string) => tags.some((x) => x.toLowerCase() === t.toLowerCase())
  const offer = $derived(known.filter((t) => !has(t)))

  function add() {
    const fresh = text.split(',').map((t) => t.trim()).filter((t) => t && !has(t))
    if (fresh.length) tags = [...tags, ...fresh]
    text = ''
  }

  function onKey(e: KeyboardEvent) {
    if (e.key === 'Enter' && text.trim()) {
      e.preventDefault() // the form is not sent yet
      add()
    } else if (e.key === 'Backspace' && !text && tags.length) {
      tags = tags.slice(0, -1)
    }
  }

  function onInput(e: Event) {
    // A comma, or a suggestion picked from the list (that input event carries no typed character).
    const picked = !(e as InputEvent).inputType || (e as InputEvent).inputType === 'insertReplacementText'
    if (text.includes(',') || (picked && offer.includes(text))) add()
  }
</script>

<div class="tags">
  {#each tags as t (t)}
    <span class="chip">
      {t}
      <button type="button" aria-label="Remove tag {t}" onclick={() => (tags = tags.filter((x) => x !== t))}>
        <X size={14} strokeWidth={1.5} />
      </button>
    </span>
  {/each}
  <input
    {id}
    bind:value={text}
    list="{id}-known"
    placeholder={tags.length ? '' : placeholder}
    onkeydown={onKey}
    oninput={onInput}
    onblur={add}
  />
  <datalist id="{id}-known">{#each offer as t (t)}<option value={t}></option>{/each}</datalist>
</div>

<style>
  .tags {
    display: flex;
    flex-wrap: wrap;
    align-items: center;
    gap: 4px;
    min-height: 36px;
    padding: 3px 4px;
    background: var(--raised);
    border: 1px solid var(--border);
    border-radius: var(--r-control);
  }
  .tags:hover {
    border-color: var(--border-strong);
  }
  .tags:focus-within {
    outline: 2px solid var(--accent);
  }
  .chip {
    display: inline-flex;
    align-items: center;
    gap: 2px;
    height: 28px;
    padding: 0 2px 0 8px;
    background: var(--surface);
    border: 1px solid var(--border);
    border-radius: 6px;
    font-size: 13px;
  }
  .chip button {
    height: 24px;
    width: 24px;
    padding: 0;
    justify-content: center;
    border: none;
    background: transparent;
    color: var(--text-3);
  }
  .chip button:hover {
    color: var(--text);
  }
  input {
    flex: 1 1 80px;
    min-width: 0;
    height: 28px;
    padding: 0 8px;
    border: none;
    background: transparent;
  }
  input:focus-visible {
    outline: none;
  }
</style>
