<script lang="ts">
  import { ChevronRight, FileText, Folder } from 'lucide-svelte';
  import type { TreeNode } from './api';

  let { items, selected, open }: {
    items: TreeNode[];
    selected: string;
    open: (path: string) => void;
  } = $props();

  const rootLabels: Record<string, string> = { projects: '项目', blog: '博客草稿' };
</script>

{#snippet branch(nodes: TreeNode[])}
  <ul class="tree-list">
    {#each nodes as node (node.path)}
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
          <button class="tree-file" class:selected={node.path === selected} onclick={() => open(node.path)}
            aria-current={node.path === selected ? 'page' : undefined} title={node.path}>
            <FileText size={15} /><span>{node.name.replace(/\.md$/, '')}</span>
          </button>
        {/if}
      </li>
    {/each}
  </ul>
{/snippet}

{@render branch(items)}
