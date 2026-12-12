import { request, type Memo, type MemoPage, type TreeNode } from './api';

export async function archive(token: string) {
  const result: Memo[] = [];
  let cursor = '';
  do {
    const page: MemoPage = await request(token, '/memos?limit=100&cursor=' + cursor);
    result.push(...page.items);
    cursor = page.next_cursor;
  } while (cursor);
  return result;
}

export function dateKey(date: Date) {
  return [
    date.getFullYear(),
    String(date.getMonth() + 1).padStart(2, '0'),
    String(date.getDate()).padStart(2, '0'),
  ].join('-');
}

export function yearbook(items: Memo[], year: number) {
  const days = new Map<string, Memo[]>(),
    tags = new Map<string, number>();
  const terms = new Map<string, number>();
  const segmenter =
    typeof Intl.Segmenter === 'function' ? new Intl.Segmenter('zh', { granularity: 'word' }) : null;
  const hours = Array<number>(24).fill(0);
  let chars = 0,
    count = 0;
  for (const item of items) {
    const date = new Date(item.created_at);
    if (date.getFullYear() !== year) continue;
    const key = dateKey(date);
    const bucket = days.get(key) ?? [];
    bucket.push(item);
    days.set(key, bucket);
    hours[date.getHours()]++;
    chars += [...item.body.replace(/\s/g, '')].length;
    count++;
    const body = item.body.replace(/<!--[\s\S]*?-->|!\[[^\]]*\]\([^)]*\)|https?:\/\/\S+/g, '');
    if (segmenter)
      for (const part of segmenter.segment(body)) {
        if (!part.isWordLike || part.segment.length < 2 || /^\d+$/.test(part.segment)) continue;
        const term = part.segment.toLowerCase();
        terms.set(term, (terms.get(term) ?? 0) + 1);
      }
    for (const [, tag] of item.body.matchAll(/#([\p{L}\p{N}_-]+)/gu)) {
      tags.set(tag, (tags.get(tag) ?? 0) + 1);
    }
  }
  const calendar = [];
  for (let d = new Date(year, 0, 1); d.getFullYear() === year; d.setDate(d.getDate() + 1)) {
    const key = dateKey(d),
      list = days.get(key) ?? [];
    calendar.push({
      key,
      list,
      mood: list.map((m) => m.body.match(/#心情(🙂|🥰|😐|😢|😠)/u)?.[1]).find(Boolean),
    });
  }
  return {
    calendar,
    count,
    chars,
    days: days.size,
    hour: hours.indexOf(Math.max(...hours)),
    words: [...terms]
      .sort((a, b) => b[1] - a[1])
      .slice(0, 8)
      .map(([term]) => term),
    tags: [...tags.entries()].sort((a, b) => b[1] - a[1]).slice(0, 6),
  };
}

export function paths(tree: TreeNode[]): string[] {
  return tree.flatMap((node) => (node.type === 'directory' ? paths(node.children ?? []) : [node.path]));
}

export function saveFile(name: string, body: string, type = 'text/markdown') {
  const link = document.createElement('a');
  link.href = URL.createObjectURL(new Blob([body], { type }));
  link.download = name;
  link.click();
  setTimeout(() => URL.revokeObjectURL(link.href), 30000);
}

export async function webp(file: File): Promise<File> {
  if (!/^image\/(png|jpeg)$/.test(file.type)) return file;
  const bitmap = await createImageBitmap(file);
  try {
    const canvas = document.createElement('canvas');
    const scale = Math.min(1, 2560 / Math.max(bitmap.width, bitmap.height));
    canvas.width = Math.max(1, Math.round(bitmap.width * scale));
    canvas.height = Math.max(1, Math.round(bitmap.height * scale));
    const graphics = canvas.getContext('2d');
    if (!graphics) return file;
    graphics.drawImage(bitmap, 0, 0, canvas.width, canvas.height);
    const result = await new Promise<Blob | null>((resolve) => canvas.toBlob(resolve, 'image/webp', 0.85));
    return result?.type === 'image/webp'
      ? new File([result], file.name.replace(/\.\w+$/, '') + '.webp', { type: result.type })
      : file;
  } finally {
    bitmap.close();
  }
}
