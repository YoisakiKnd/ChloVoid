<script lang="ts">
  import { diffLines } from 'diff';
  let { original, local, apply }: { original: string; local: string; apply: (s: string) => void } = $props();
  let changes = $derived(
    diffLines(original, local, { timeout: 250 }) ?? [
      { value: original, removed: true, added: false },
      { value: local, added: true, removed: false },
    ],
  );
  let toggles = $state<Record<number, boolean>>({});
  let merged = $derived(
    changes
      .filter((c, i) => toggles[i] ?? !c.removed)
      .map((c) => c.value)
      .join(''),
  );
</script>

<div class="compare">
  <pre>{original}</pre>
  <pre>{local}</pre>
</div>
<p>勾选要保留的差异段落，未变化的内容将自动保留。</p>
{#each changes as c, i}
  {#if c.added || c.removed}
    <label class="chunk" class:removed={c.removed}>
      <input
        type="checkbox"
        checked={toggles[i] ?? !c.removed}
        onchange={(e) => (toggles[i] = e.currentTarget.checked)}
      />
      <pre>{c.removed ? '− ' : '+ '}{c.value}</pre>
    </label>
  {/if}
{/each}
<div class="tools">
  <button onclick={() => apply(original)}>采用左侧</button>
  <button onclick={() => apply(local)}>采用右侧</button>
  <button onclick={() => apply(merged)}>将合并结果放入编辑器</button>
</div>
