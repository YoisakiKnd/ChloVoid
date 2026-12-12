<script lang="ts">
  import { ChevronRight, FileText, Folder } from 'lucide-svelte';
  import type { TreeNode } from './api';

  let {
    items,
    selected,
    open,
  }: {
    items: TreeNode[];
    selected: string;
    open: (path: string) => void;
  } = $props();

  const rootLabels: Record<string, string> = { projects: '项目', blog: '博客草稿' };
  let order = $state<string[]>([]);
  $effect(() => {
    order = JSON.parse(localStorage.getItem('chlovoid.order') ?? '[]');
  });
  function ordered(nodes: TreeNode[]) {
    const rank = (n: TreeNode) => (order.includes(n.path) ? order.indexOf(n.path) : Infinity);
    return [...nodes].sort((a, b) => rank(a) - rank(b));
  }
  function drop(e: DragEvent, target: string, nodes: TreeNode[]) {
    const from = e.dataTransfer?.getData('application/x-chlovoid');
    const group = ordered(nodes).map((n) => n.path);
    if (!from || !group.includes(from) || from === target) return;
    group.splice(group.indexOf(from), 1);
    group.splice(group.indexOf(target), 0, from);
    order = [...group, ...order.filter((p) => !group.includes(p))];
    localStorage.setItem('chlovoid.order', JSON.stringify(order));
  }
</script>

{#snippet branch(nodes: TreeNode[])}
  <ul class="tree-list">
    {#each ordered(nodes) as node (node.path)}
      <li>
        {#if node.type === 'directory'}
          <details open={!node.path.includes('/') || selected.startsWith(node.path + '/')}>
            <summary class="tree-branch">
              <ChevronRight size={13} class="tree-arrow" />
              <Folder size={16} />
              <span>{rootLabels[node.path] ?? node.name}</span>
            </summary>
            {@render branch(node.children ?? [])}
          </details>
        {:else}
          <button
            draggable="true"
            ondragstart={(e) => e.dataTransfer?.setData('application/x-chlovoid', node.path)}
            ondragover={(e) => e.preventDefault()}
            ondrop={(e) => {
              e.preventDefault();
              drop(e, node.path, nodes);
            }}
            class="tree-file"
            class:selected={node.path === selected}
            onclick={() => open(node.path)}
            aria-current={node.path === selected ? 'page' : undefined}
            title={node.path}
          >
            <FileText size={15} /><span>{node.name.replace(/\.md$/, '')}</span>
          </button>
        {/if}
      </li>
    {/each}
  </ul>
{/snippet}

{@render branch(items)}
