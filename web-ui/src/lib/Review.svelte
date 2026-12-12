<script lang="ts">
  import { dateKey, yearbook } from './journal';
  import type { Memo } from './api';
  let { items, pick, starred }: { items: Memo[]; pick: (m: Memo) => void; starred: string[] } = $props();
  let year = $state(new Date().getFullYear());
  let report = $derived(yearbook(items, year));
  let list = $state<Memo[]>([]);
  let label = $state('那年今日');
  let moods = $state(false);
  const today = dateKey(new Date());
  let memories = $derived(
    items.filter((m) => {
      const key = dateKey(new Date(m.created_at));
      return (
        key !== today &&
        (key.slice(5) === today.slice(5) ||
          [7, 30].includes((Date.parse(today) - Date.parse(key)) / 86400000))
      );
    }),
  );
</script>

<div class="tools">
  <button onclick={() => year--}>‹</button>
  <strong>{year} 年</strong>
  <button onclick={() => year++}>›</button>
  <button onclick={() => (moods = !moods)}>{moods ? '记录热力图' : '心情日历'}</button>
</div>
<p>
  {report.count} 条 · {report.chars} 字 · 记录了 {report.days} 天 {report.count
    ? '· 最活跃在 ' + report.hour + ' 时'
    : ''}
</p>
<div class="heat" class:moods>
  {#each report.calendar as day, i}
    <button
      style:grid-row={i === 0 ? String(((new Date(year, 0, 1).getDay() + 6) % 7) + 1) : undefined}
      title={day.key + ' · ' + day.list.length + ' 条'}
      aria-label={day.key}
      style:background={day.list.length
        ? 'rgba(46,125,81,' + Math.min(1, 0.19 + day.list.length * 0.18) + ')'
        : '#eff2ed'}
      onclick={() => {
        label = day.key;
        list = day.list;
      }}>{moods ? (day.mood ?? '') : ''}</button
    >
  {/each}
</div>
<p>{report.tags.map(([tag, n]) => '#' + tag + ' × ' + n).join('　')}</p>
<div class="tools">
  <button onclick={() => (label = '那年今日')}>那年今日</button>
  <button
    onclick={() => {
      label = '随机漫游';
      list = items.length ? [items[Math.floor(Math.random() * items.length)]] : [];
    }}>随机漫游</button
  >
  <button
    onclick={() => {
      label = '收藏';
      list = items.filter((m) => starred.includes(m.id));
    }}>收藏</button
  >
</div>
<h3>{label}</h3>
{#each label === '那年今日' ? memories : list as item}
  <button class="snippet" onclick={() => pick(item)}>{dateKey(new Date(item.created_at))}　{item.body}</button
  >
{:else}
  <p>这一天还没有记录。</p>
{/each}
