import { parseDocument, stringify } from 'yaml';

const boundary = /^---\r?\n([\s\S]*?)\r?\n---(?:\r?\n|$)/;

export function readFrontmatter(source: string) {
  const match = boundary.exec(source);
  return {
    document: parseDocument(match?.[1] ?? '{}'),
    body: match ? source.slice(match[0].length) : source
  };
}

export function setFrontmatter(source: string, key: string, value: string | string[] | boolean) {
  const { document, body } = readFrontmatter(source);
  if (document.errors.length > 0) throw new Error('请先在源码中修正 YAML Frontmatter。');
  document.set(key, value);
  return '---\n' + document.toString() + '---\n' + body;
}

export function newBlog(title: string) {
  const local = new Date();
  const date = [local.getFullYear(), String(local.getMonth() + 1).padStart(2, '0'),
    String(local.getDate()).padStart(2, '0')].join('-');
  return '---\n' + stringify({ title, date, tags: [], draft: true }) + '---\n\n';
}
