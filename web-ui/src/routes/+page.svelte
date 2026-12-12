<script lang="ts">
  import {
    ArrowDown,
    ArrowUpRight,
    ArrowRight,
    BookOpen,
    CircleAlert,
    Cloud,
    CodeXml,
    Eye,
    FilePlus2,
    Hash,
    LogOut,
    MessageCircle,
    Paperclip,
    Plus,
    RefreshCw,
    Search,
    Send,
    Settings2,
    Trash2,
    X,
  } from 'lucide-svelte';
  import { onMount, tick } from 'svelte';
  import { HttpError, noteRoute, nowMemo, request } from '../lib/api';
  import type { Hit, Memo, MemoPage, Note, NoteResult, TreeNode } from '../lib/api';
  import FileTree from '../lib/FileTree.svelte';
  import MarkdownPreview from '../lib/MarkdownPreview.svelte';
  import { newBlog, readFrontmatter, setFrontmatter } from '../lib/frontmatter';
  import './app.css';

  type View = 'memos' | 'notes' | 'search';
  type EditorMode = 'source' | 'preview' | 'split';
  let view: View = $state('memos');
  let token = $state('');
  let tokenInput = $state('');
  let connected = $state(false);
  let starting = $state(true);
  let working = $state(false);
  let error = $state('');
  let notice = $state('');
  let memos: Memo[] = $state([]);
  let nextCursor = $state('');
  let tag = $state('');
  let memoText = $state('');
  let pendingMemo: Memo | undefined;
  let compose = $state(false);
  let memoInput = $state<HTMLTextAreaElement>();
  let attachments = $state(false);
  let timelineVersion = 0;

  let tree: TreeNode[] = $state([]);
  let path = $state('');
  let source = $state('');
  let saved = $state('');
  let base = $state('');
  let mode: EditorMode = $state('source');
  let adding = $state(false);
  let newPath = $state('projects/');
  let conflict = $state('');
  let currentServerNote: Note | undefined = $state();
  let frontmatterOpen = $state(true);
  let fields = $derived(readFrontmatter(source));
  let query = $state('');
  let submittedQuery = $state('');
  let hits: Hit[] = $state([]);
  let dirty = $derived(source !== saved);
  let canEdit = $derived(path !== '' && !working);
  let groups = $derived.by(() => {
    const byDay = new Map<string, Memo[]>();
    for (const memo of memos) {
      const label = formatDate(memo.created_at);
      const list = byDay.get(label) ?? [];
      list.push(memo);
      byDay.set(label, list);
    }
    return Array.from(byDay.entries());
  });

  function formatDate(value: string) {
    return new Intl.DateTimeFormat('zh-CN', { month: 'long', day: 'numeric', year: 'numeric' }).format(
      new Date(value),
    );
  }
  function formatTime(value: string) {
    return new Intl.DateTimeFormat('zh-CN', { hour: '2-digit', minute: '2-digit' }).format(new Date(value));
  }
  function textProperty(key: string) {
    return String(fields.document.get(key) ?? '');
  }
  function listTags() {
    const list = fields.document.toJS()?.tags;
    return Array.isArray(list) ? list.join(', ') : '';
  }
  function failure(reason: unknown) {
    error = reason instanceof Error ? reason.message : '操作失败，请重试。';
    if (reason instanceof HttpError && reason.status === 401) {
      connected = false;
      sessionStorage.removeItem('chlovoid.token');
      error = '访问令牌无效，请重新连接。';
    }
  }
  function clearFeedback() {
    notice = '';
    error = '';
  }

  async function login(credential: string) {
    if (!credential.trim()) return;
    working = true;
    clearFeedback();
    try {
      const clean = credential.trim();
      const [memoPage, notes] = await Promise.all([
        request<MemoPage>(clean, '/memos'),
        request<{ items: TreeNode[] }>(clean, '/notes/tree'),
      ]);
      token = clean;
      tokenInput = '';
      sessionStorage.setItem('chlovoid.token', clean);
      memos = memoPage.items;
      nextCursor = memoPage.next_cursor;
      tree = notes.items;
      initLocal();
      connected = true;
    } catch (reason) {
      failure(reason);
    } finally {
      working = false;
    }
  }
  function logout() {
    sessionStorage.removeItem('chlovoid.token');
    location.reload();
  }
  onMount(() => {
    const credential = sessionStorage.getItem('chlovoid.token');
    if (credential)
      void login(credential).finally(() => {
        starting = false;
      });
    else starting = false;
    function guard(event: BeforeUnloadEvent) {
      if (connected && (dirty || memoText.trim())) event.preventDefault();
    }
    window.addEventListener('beforeunload', guard);
    return () => window.removeEventListener('beforeunload', guard);
  });

  async function timeline(filter = tag, cursor = '') {
    const version = ++timelineVersion;
    const params = new URLSearchParams({ tag: filter, cursor });
    const page = await request<MemoPage>(token, '/memos?' + params);
    if (version !== timelineVersion) return;
    tag = filter;
    memos = cursor ? [...memos, ...page.items] : page.items;
    nextCursor = page.next_cursor;
  }
  async function showTimeline(filter = '') {
    view = 'memos';
    clearFeedback();
    try {
      await timeline(filter);
    } catch (reason) {
      failure(reason);
    }
  }
  async function showNotes() {
    view = 'notes';
    clearFeedback();
    try {
      await updateTree();
    } catch (reason) {
      failure(reason);
    }
  }
  async function updateTree() {
    tree = (await request<{ items: TreeNode[] }>(token, '/notes/tree')).items;
  }
  async function openComposer() {
    compose = true;
    await tick();
    memoInput?.focus();
  }
  async function publish() {
    if (working || !memoText.trim()) return;
    const draft = memoText;
    if (!pendingMemo || pendingMemo.body !== draft) pendingMemo = nowMemo(draft);
    storeLocal(prefix + 'pending', pendingMemo);
    working = true;
    clearFeedback();
    try {
      await request<Memo>(token, '/memos', { method: 'POST', body: JSON.stringify(pendingMemo) });
      pendingMemo = undefined;
      localStorage.removeItem(prefix + 'pending');
      if (memoText === draft) {
        memoText = '';
        compose = false;
      }
      view = 'memos';
      notice = '已记录。';
      await timeline('');
    } catch (reason) {
      failure(reason);
    } finally {
      working = false;
    }
  }

  function confirmNavigation() {
    return !dirty || window.confirm('当前笔记有未保存的修改。切换笔记？');
  }
  function loadNote(note: Note) {
    path = note.path;
    source = note.content;
    saved = note.content;
    base = note.sha256;
    conflict = '';
    currentServerNote = undefined;
    adding = false;
  }
  async function openNote(file: string) {
    if (working || !confirmNavigation()) return;
    clearFeedback();
    working = true;
    try {
      const note = await request<Note>(token, noteRoute(file));
      loadNote(note);
      const d = readLocal<{ source: string; base: string; saved: string } | null>(draftKey(file), null);
      if (d && d.source !== source && confirm('恢复本机未保存的草稿？')) {
        source = d.source;
        base = d.base;
        saved = d.saved;
      }
      view = 'notes';
    } catch (reason) {
      failure(reason);
    } finally {
      working = false;
    }
  }

  function createNote() {
    const candidate = newPath.trim();
    const file = candidate.endsWith('.md') ? candidate : candidate + '.md';
    if (!/^(projects|blog)\/(?:[^/]+\/)*[^/]+\.md$/.test(file) || /(^|\/)\./.test(file)) {
      error = '请输入 projects/ 或 blog/ 下的 Markdown 路径。';
      return;
    }
    if (!confirmNavigation()) return;
    if (paths(tree).includes(file) || localStorage.getItem(draftKey(file))) {
      error = '同名笔记或草稿已存在。请从文件树或草稿列表打开。';
      return;
    }
    clearFeedback();
    source = file.startsWith('blog/') ? newBlog(file.split('/').at(-1)!.slice(0, -3)) : '';
    saved = '';
    path = file;
    base = '';
    conflict = '';
    currentServerNote = undefined;
    adding = false;
    mode = 'source';
  }
  async function saveNote() {
    if (!canEdit) return;
    clearFeedback();
    working = true;
    try {
      const result = await request<NoteResult>(token, noteRoute(path), {
        method: 'PUT',
        body: JSON.stringify({ content: source, base_sha256: base }),
      });
      if (result.note) {
        forget(path);
        loadNote(result.note);
      }
      notice = '笔记已保存。';
      await updateTree();
    } catch (reason) {
      if (reason instanceof HttpError && reason.status === 409) {
        conflict = typeof reason.payload.conflict_path === 'string' ? reason.payload.conflict_path : '';
        currentServerNote = reason.payload.note as Note | undefined;
        notice = '检测到笔记版本冲突。';
        try {
          await updateTree();
        } catch (refreshError) {
          failure(refreshError);
        }
      } else failure(reason);
    } finally {
      working = false;
    }
  }
  async function removeNote() {
    if (!canEdit || !base || !window.confirm('删除这篇笔记？')) return;
    clearFeedback();
    working = true;
    try {
      await request<NoteResult>(token, noteRoute(path), {
        method: 'DELETE',
        body: JSON.stringify({ base_sha256: base }),
      });
      forget(path);
      path = source = saved = base = conflict = '';
      currentServerNote = undefined;
      await updateTree();
      notice = '笔记已删除。';
    } catch (reason) {
      if (reason instanceof HttpError && reason.status === 409) {
        currentServerNote = reason.payload.note as Note | undefined;
        error = '服务器上的笔记已有更新。请重新加载后再删除。';
      } else failure(reason);
    } finally {
      working = false;
    }
  }
  function changeField(key: string, value: string | boolean | string[]) {
    try {
      clearFeedback();
      source = setFrontmatter(source, key, value);
    } catch (reason) {
      failure(reason);
    }
  }

  async function attach(event: Event, target: 'memo' | 'note') {
    const input = event.currentTarget as HTMLInputElement;
    const file = input.files?.[0];
    input.value = '';
    if (file) await upload(file, target);
  }
  async function upload(file: File, target: 'memo' | 'note') {
    if (attachments) return;
    const focusPath = path;
    clearFeedback();
    attachments = true;
    const body = new FormData();
    try {
      body.append('file', await webp(file).catch(() => file));
      const result = await request<{ path: string }>(token, '/assets', { method: 'POST', body });
      const prefix = target === 'note' ? '../'.repeat(focusPath.split('/').length - 1) : '../';
      const destination = prefix + result.path.replace(/^\.\.\//, '');
      const label = file.name.replace(/[\[\]\\\r\n]/g, '');
      const link =
        (file.type.startsWith('image/') && !destination.endsWith('.bin') ? '!' : '') +
        '[' +
        label +
        '](' +
        destination +
        ')';
      if (target === 'memo') memoText += (memoText ? '\n\n' : '') + link;
      else if (path === focusPath) source += (source ? '\n\n' : '') + link;
    } catch (reason) {
      failure(reason);
    } finally {
      attachments = false;
    }
  }
  async function search() {
    if (!query.trim() || working) return;
    clearFeedback();
    working = true;
    try {
      const input = query.trim();
      hits = (await request<{ items: Hit[] }>(token, '/search?' + new URLSearchParams({ q: input }))).items;
      submittedQuery = input;
    } catch (reason) {
      failure(reason);
    } finally {
      working = false;
    }
  }
  function memoTags(body: string) {
    return [...new Set(Array.from(body.matchAll(/(?:^|[^\p{L}\p{N}_#/])#([\p{L}\p{N}_-]+)/gu), (m) => m[1]))];
  }
  function keyboard(event: KeyboardEvent) {
    if (!connected || dialog.open) return;
    if ((event.metaKey || event.ctrlKey) && event.key.toLowerCase() === 's' && view === 'notes' && path) {
      event.preventDefault();
      void saveNote();
    }
    if (event.key === 'Escape' && !dialog.open) focus = false;
    if (event.key === 'Escape' && compose) compose = false;
  }
  import Review from '../lib/Review.svelte';
  import Compare from '../lib/Compare.svelte';
  import { archive, paths, saveFile, webp } from '../lib/journal';
  import { marked } from 'marked';
  import DOMPurify from 'dompurify';

  interface Revision {
    id: string;
    path: string;
    time: string;
    deleted: boolean;
  }
  let dialog = $state<HTMLDialogElement>()!;
  let panel = $state(''),
    problem = $state(''),
    busy = $state(false);
  let history = $state<Revision[]>([]),
    collection = $state<Memo[]>([]);
  let selected = $state<Memo[]>([]),
    chosen = $state<Memo>();
  let compare = $state(''),
    merging = $state(false);
  let backlinks = $state<string[]>([]),
    focus = $state(false);
  let table = $state([
    ['列一', '列二'],
    ['', ''],
  ]);
  let task = $state('润色'),
    material = $state(''),
    answer = $state('');
  let pinned = $state<string[]>([]),
    starred = $state<string[]>([]);
  let templates = $state<Record<string, string>>({});
  let drafts = $state<string[]>([]);
  let pinnedMemos = $state<Memo[]>([]);
  $effect(() => {
    if (!connected) return;
    const ids = pinned.filter((id) => !id.endsWith('.md'));
    const loaded = memos;
    let disposed = false;
    if (ids.some((id) => !loaded.some((m) => m.id === id))) {
      archive(token)
        .then((items) => {
          if (!disposed) pinnedMemos = items.filter((m) => ids.includes(m.id));
        })
        .catch(failure);
    } else pinnedMemos = loaded.filter((m) => ids.includes(m.id));
    return () => {
      disposed = true;
    };
  });
  let noteSource = $state<HTMLTextAreaElement>();
  const prefix = 'chlovoid.v2.';
  const draftKey = (file: string) => prefix + 'draft.' + file;
  function storeLocal(key: string, value: unknown) {
    try {
      localStorage.setItem(key, JSON.stringify(value));
    } catch {
      error = '浏览器本地存储已满或不可用，请尽快保存。';
    }
  }
  function readLocal<T>(key: string, fallback: T): T {
    try {
      return JSON.parse(localStorage.getItem(key) ?? 'null') ?? fallback;
    } catch {
      return fallback;
    }
  }
  function scanDrafts() {
    drafts = Object.keys(localStorage)
      .filter((k) => k.startsWith(draftKey('')))
      .map((k) => k.slice(draftKey('').length));
  }
  let editing = '';
  function initLocal() {
    pinned = readLocal(prefix + 'pins', []);
    starred = readLocal(prefix + 'stars', []);
    templates = readLocal(prefix + 'templates', {});
    memoText = readLocal(prefix + 'memo', '');
    pendingMemo = readLocal<Memo | undefined>(prefix + 'pending', undefined);
    scanDrafts();
  }
  $effect(() => {
    if (!connected) return;
    storeLocal(prefix + 'memo', memoText);
    if (path && dirty) storeLocal(draftKey(path), { source, base, saved });
    if (path && !dirty && editing === path) forget(path);
    editing = dirty ? path : '';
  });
  function forget(file: string) {
    localStorage.removeItem(draftKey(file));
    scanDrafts();
  }
  function resume(file: string) {
    const d = readLocal<{ source: string; base: string; saved: string } | null>(draftKey(file), null);
    if (!d || !confirmNavigation()) return;
    path = file;
    source = d.source;
    base = d.base;
    saved = d.saved;
    conflict = '';
    currentServerNote = undefined;
    view = 'notes';
    mode = 'source';
    dialog.close();
  }
  function toggle(key: string, list: string[]) {
    return list.includes(key) ? list.filter((v) => v !== key) : [key, ...list];
  }
  function pin(key: string) {
    pinned = toggle(key, pinned);
    storeLocal(prefix + 'pins', pinned);
  }
  function star(key: string) {
    starred = toggle(key, starred);
    storeLocal(prefix + 'stars', starred);
  }
  function selectMemo(item: Memo) {
    selected = selected.some((m) => m.id === item.id)
      ? selected.filter((m) => m.id !== item.id)
      : [...selected, item];
  }
  function quote(item: Memo) {
    memoText += '\n> ' + item.body.replaceAll('\n', '\n> ') + '\n<!-- reply: ' + item.id + ' -->\n\n';
    dialog.close();
    void openComposer();
  }
  function convert(blog: boolean) {
    if (!selected.length) return;
    const title = prompt('标题', '树洞摘记 ' + new Date().toISOString().slice(0, 10))?.trim();
    if (!title || /[\\/]/.test(title) || !confirmNavigation()) return;
    const file = (blog ? 'blog/' : 'projects/') + title + '.md';
    if (paths(tree).includes(file) || localStorage.getItem(draftKey(file))) {
      error = '同名笔记或草稿已存在。';
      return;
    }
    path = file;
    view = 'notes';
    mode = 'source';
    base = saved = conflict = '';
    currentServerNote = undefined;
    source =
      (blog ? newBlog(title) : '# ' + title + '\n\n') +
      selected
        .map(
          (m) =>
            '## ' +
            formatDate(m.created_at) +
            ' ' +
            formatTime(m.created_at) +
            '\n\n' +
            m.body +
            '\n\n<!-- memo-ref: ' +
            m.id +
            ' -->',
        )
        .join('\n\n');
    selected = [];
    dialog.close();
  }
  function wiki(name: string) {
    const file = name.replace(/\.md$/, '') + '.md';
    const matches = paths(tree).filter((p) => p === file || p.endsWith('/' + file));
    if (matches.length === 1) {
      dialog.close();
      void openNote(matches[0]);
    } else {
      dialog.close();
      view = 'search';
      query = name;
      void search();
    }
  }
  async function run(fn: () => Promise<void>) {
    busy = true;
    problem = '';
    try {
      await fn();
    } catch (e) {
      problem = e instanceof Error ? e.message : '操作失败';
      if (!dialog.open) failure(e);
    } finally {
      busy = false;
    }
  }
  function tools(name: string) {
    panel = name;
    problem = '';
    answer = '';
    if (!dialog.open) dialog.showModal();
    if (name === '记录回顾')
      void run(async () => {
        collection = await archive(token);
      });
    if (name === '历史版本' || name === '回收站')
      void run(async () => {
        history = [];
        history = await request(
          token,
          '/history?' + new URLSearchParams(name === '回收站' ? { trash: '1' } : { path }),
        );
      });
    if (name === '写作工具')
      void run(async () => {
        backlinks = [];
        backlinks = await request(token, '/links?' + new URLSearchParams({ path }));
      });
    if (name === '草稿与收藏') scanDrafts();
    if (name === 'AI 助手') {
      material = view === 'notes' ? source : selected.map((m) => m.body).join('\n\n');
      task = view === 'search' ? '搜索' : view === 'notes' ? '润色' : '整理成文';
    }
  }
  function inspect(v: Revision) {
    void run(async () => {
      const result = await request<{ content: string }>(
        token,
        '/history?' + new URLSearchParams({ path: v.path, id: v.id, trash: v.deleted ? '1' : '0' }),
      );
      if (v.deleted) {
        if (!confirmNavigation() || !confirm('恢复 ' + v.path + '？同名文件将保留。')) return;
        const r = await request<NoteResult>(token, noteRoute(v.path), {
          method: 'PUT',
          body: JSON.stringify({ content: result.content, base_sha256: '' }),
        });
        if (r.note) loadNote(r.note);
        dialog.close();
        await updateTree();
      } else {
        compare = result.content;
        merging = false;
        tools('当前内容与旧版本');
      }
    });
  }
  function applyComparison(value: string) {
    if (merging && currentServerNote) {
      base = currentServerNote.sha256;
      saved = currentServerNote.content;
      currentServerNote = undefined;
      conflict = '';
    }
    source = value;
    mode = 'source';
    dialog.close();
  }
  async function manage(move: boolean) {
    const target = prompt(move ? '新的完整文件路径' : '新文件夹路径', move ? path : 'projects/');
    if (!target) return;
    try {
      if (move) {
        if (dirty) throw Error('请先保存当前笔记。');
        const note = await request<Note>(token, '/move', {
          method: 'POST',
          body: JSON.stringify({ from: path, to: target, base }),
        });
        if (pinned.includes(path)) {
          pin(path);
          pin(target);
        }
        if (starred.includes(path)) {
          star(path);
          star(target);
        }
        loadNote(note);
      } else await request(token, '/folders', { method: 'POST', body: JSON.stringify({ path: target }) });
      dialog.close();
      await updateTree();
    } catch (e) {
      if (dialog.open) problem = String(e);
      else failure(e);
    }
  }
  function insertTable() {
    const rows = table.map((r) => '| ' + r.map((v) => v.replaceAll('|', '\\|')).join(' | ') + ' |');
    rows.splice(1, 0, '| ' + '--- | '.repeat(table[0].length));
    source += '\n\n' + rows.join('\n') + '\n';
    dialog.close();
    mode = 'source';
  }
  async function pasteImage(e: ClipboardEvent, target: 'note' | 'memo') {
    const file = e.clipboardData?.files[0];
    if (!file?.type.startsWith('image/')) return;
    e.preventDefault();
    await upload(file, target);
  }
  async function exportNote(kind: string) {
    const name = path.split('/').at(-1)!;
    if (kind === 'md') saveFile(name, source);
    if (kind === 'html') {
      const html = DOMPurify.sanitize(marked.parse(source, { async: false }), {
        USE_PROFILES: { html: true },
      });
      saveFile(
        name.slice(0, -3) + '.html',
        '<!doctype html><meta charset="utf-8"><meta name="referrer" content="no-referrer"><article>' +
          html +
          '</article>',
        'text/html',
      );
    }
    if (kind === 'pdf') {
      dialog.close();
      mode = 'preview';
      await tick();
      window.print();
    }
  }
  function publishBlog() {
    if (!confirm('将已保存的文章写入配置的博客目录？如果管理员启用了 Git 推送，文章可能公开。')) return;
    void run(async () => {
      const res = await request<{ pushed: boolean }>(token, '/publish', {
        method: 'POST',
        body: JSON.stringify({ path, base }),
      });
      notice = res.pushed ? '已推送到博客仓库。' : '已写入博客目录。';
      dialog.close();
    });
  }
  function prepareAI() {
    void run(async () => {
      if (task === '搜索' || task === '相似笔记') {
        const candidates = paths(tree)
          .filter((p) => p !== path || task === '搜索')
          .slice(0, 40);
        const sections = [task === '搜索' ? query : source];
        for (const p of candidates) {
          const note = await request<Note>(token, noteRoute(p));
          sections.push(p + '\n' + note.content.slice(0, 500));
        }
        material = sections.join('\n\n');
      } else if (task === '周报' || task === '月报') {
        const since = Date.now() - (task === '周报' ? 7 : 30) * 86400000;
        material = (await archive(token))
          .filter((m) => Date.parse(m.created_at) >= since)
          .map((m) => m.created_at + '\n' + m.body)
          .join('\n\n');
      } else material = view === 'notes' ? source : selected.map((m) => m.body).join('\n\n');
    });
  }
  function askAI() {
    if (!confirm('将框内文字发送给服务器配置的模型？')) return;
    void run(async () => {
      answer = (
        await request<{ text: string }>(token, '/assist', {
          method: 'POST',
          body: JSON.stringify({ task, text: material }),
        })
      ).text;
    });
  }
</script>

<svelte:head>
  <title>ChloVoid</title>
  <meta name="description" content="个人本地优先 Markdown 笔记与树洞" />
</svelte:head>

<svelte:window onkeydown={keyboard} />

{#if starting}
  <main class="login-page"><p role="status">正在打开 ChloVoid…</p></main>
{:else if !connected}
  <main class="login-page">
    <form
      class="login-card"
      onsubmit={(event) => {
        event.preventDefault();
        void login(tokenInput);
      }}
    >
      <img class="brand-mark" src="/favicon.svg" alt="" />
      <h1>ChloVoid</h1>
      <label for="token">访问令牌</label>
      <input
        id="token"
        type="password"
        bind:value={tokenInput}
        autocomplete="current-password"
        placeholder="CHLOVOID_TOKEN"
        required
      />
      {#if error}<p class="error-text" role="alert">{error}</p>{/if}
      <button class="primary" disabled={working}
        >{working ? '连接中…' : '连接'} <ArrowRight size={16} /></button
      >
    </form>
  </main>
{:else}
  <div class="app">
    <aside class="rail">
      <div class="brand">
        <img class="brand-mark" src="/favicon.svg" alt="" />
        <span>ChloVoid</span>
      </div>
      <nav aria-label="工作区">
        <button
          class:active={view === 'memos'}
          aria-current={view === 'memos' ? 'page' : undefined}
          onclick={() => showTimeline()}
        >
          <MessageCircle size={19} /> <span>树洞</span>
        </button>
        <button
          class:active={view === 'notes'}
          aria-current={view === 'notes' ? 'page' : undefined}
          onclick={showNotes}
        >
          <BookOpen size={19} /> <span>笔记</span>
        </button>
        <button
          class:active={view === 'search'}
          aria-current={view === 'search' ? 'page' : undefined}
          onclick={() => {
            view = 'search';
            clearFeedback();
          }}
        >
          <Search size={19} /> <span>搜索</span>
        </button>
      </nav>
      <div class="rail-bottom">
        <span class="connection"><Cloud size={17} /> 已连接</span>
        <button
          type="button"
          class="icon-button logout"
          onclick={logout}
          aria-label="断开连接"
          title="断开连接"
        >
          <LogOut size={17} />
        </button>
      </div>
    </aside>

    <main class:notes-view={view === 'notes'}>
      {#if error || notice}
        <div class="feedback" class:failure={!!error} role={error ? 'alert' : 'status'}>
          {#if error}<CircleAlert size={17} />{/if}
          <span>{error || notice}</span>
          <button type="button" class="icon-button" aria-label="关闭提示" onclick={clearFeedback}
            ><X size={15} /></button
          >
        </div>
      {/if}

      {#if view === 'memos'}
        <section class="page timeline">
          <header class="page-heading">
            <h1>树洞</h1>
            <div class="tools">
              <button onclick={() => tools('记录回顾')}>回顾</button>
              <button
                onclick={() => {
                  tools('AI 助手');
                }}>AI</button
              >
            </div>
            <button
              class="icon-button"
              title="刷新时间线"
              aria-label="刷新时间线"
              onclick={() => showTimeline(tag)}><RefreshCw size={18} /></button
            >
          </header>
          {#if selected.length}
            <div class="tools selection">
              已选 {selected.length} 条
              <button onclick={() => convert(false)}>转笔记</button><button onclick={() => convert(true)}
                >转博客</button
              >
              <button onclick={() => (selected = [])}>清空</button>
            </div>
          {/if}
          {#each pinnedMemos as m}
            <button
              class="snippet"
              onclick={() => {
                chosen = m;
                tools('树洞详情');
                void run(async () => {
                  collection = await archive(token);
                });
              }}>置顶 · {m.body.slice(0, 64)}</button
            >
          {/each}
          {#if tag}
            <button class="tag active-tag" onclick={() => showTimeline()} aria-label={'清除标签 ' + tag}
              ><Hash size={13} />{tag}<X size={13} /></button
            >
          {/if}
          {#if memos.length === 0}
            <div class="empty">
              <span class="empty-icon"><MessageCircle size={25} /></span>
              <p>{tag ? '这个标签下还没有记录' : '还没有树洞记录'}</p>
              {#if !tag}<button class="secondary" onclick={openComposer}>记下第一条</button>{/if}
            </div>
          {/if}
          {#each groups as [day, items] (day)}
            <section class="day">
              <h2>{day}</h2>
              <div class="memo-list">
                {#each items as memo (memo.id)}
                  <article class="memo" id={'memo-' + memo.id}>
                    <time datetime={memo.created_at}>{formatTime(memo.created_at)}</time>
                    <MarkdownPreview source={memo.body} path="memos/timeline.md" {token} />
                    {#if memoTags(memo.body).length}
                      <div class="tags">
                        {#each memoTags(memo.body) as label}
                          <button class="tag" onclick={() => showTimeline(label)}
                            ><Hash size={12} />{label}</button
                          >
                        {/each}
                      </div>
                    {/if}
                    <div class="tools memo-tools">
                      <button onclick={() => star(memo.id)}
                        >{starred.includes(memo.id) ? '★ 已收藏' : '☆ 收藏'}</button
                      >
                      <button onclick={() => pin(memo.id)}
                        >{pinned.includes(memo.id) ? '取消置顶' : '置顶'}</button
                      >
                      <button onclick={() => quote(memo)}>引用</button>
                      <button onclick={() => selectMemo(memo)}
                        >{selected.some((m) => m.id === memo.id) ? '✓ 已选' : '选取'}</button
                      >
                      <button
                        onclick={() => {
                          chosen = memo;
                          tools('树洞详情');
                          void run(async () => {
                            collection = await archive(token);
                          });
                        }}>串联</button
                      >
                    </div>
                  </article>
                {/each}
              </div>
            </section>
          {/each}
          {#if nextCursor}
            <button class="secondary load-more" onclick={() => timeline(tag, nextCursor).catch(failure)}
              ><ArrowDown size={15} /> 加载更多</button
            >
          {/if}
        </section>
      {:else if view === 'notes'}
        <section class="page notes">
          <header class="page-heading">
            <h1>笔记</h1>
            <button
              class="secondary"
              onclick={() => {
                adding = !adding;
                newPath = 'projects/';
              }}><FilePlus2 size={16} /> 新建笔记</button
            >
          </header>
          {#if adding}
            <form
              class="new-note"
              onsubmit={(event) => {
                event.preventDefault();
                createNote();
              }}
            >
              <label for="note-path">文件路径</label>
              <input id="note-path" bind:value={newPath} placeholder="projects/项目/笔记.md" required />
              <button class="primary" type="submit">创建</button>
              <button
                type="button"
                class="icon-button"
                aria-label="取消创建"
                onclick={() => {
                  adding = false;
                }}><X size={17} /></button
              >
            </form>
          {/if}
          <div class="tools library">
            <button onclick={() => manage(false)}>新建文件夹</button><button
              onclick={() => tools('草稿与收藏')}>草稿与收藏</button
            >
            <button onclick={() => tools('回收站')}>回收站</button>
            {#each pinned.filter((p) => p.endsWith('.md')) as file}<button onclick={() => openNote(file)}
                >置顶 · {file}</button
              >{/each}
          </div>
          <div class="note-workspace" class:focus>
            <details class="file-panel" open>
              <summary>文件 <span>Markdown</span></summary>
              <FileTree items={tree} selected={path} open={openNote} />
            </details>
            <div class="editor">
              {#if path}
                <header class="editor-header">
                  <div class="document-name">
                    <span>{path.split('/').slice(0, -1).join(' / ')}</span>
                    <h2>{path.split('/').at(-1)?.replace(/\.md$/, '')}</h2>
                  </div>
                  <div class="editor-actions">
                    {#if dirty}<span class="unsaved">未保存</span>{/if}
                    <label class="icon-button upload" title="上传附件"
                      ><Paperclip size={17} />
                      <input
                        type="file"
                        aria-label="上传笔记附件"
                        disabled={!canEdit || attachments}
                        onchange={(event) => attach(event, 'note')}
                      />
                    </label>
                    {#if base}
                      <button
                        type="button"
                        class="icon-button delete"
                        aria-label="删除笔记"
                        title="删除笔记"
                        disabled={!canEdit}
                        onclick={removeNote}><Trash2 size={17} /></button
                      >
                    {/if}
                    <button
                      type="button"
                      class="primary"
                      disabled={!canEdit || attachments}
                      onclick={saveNote}>保存</button
                    >
                  </div>
                </header>
                {#if conflict || currentServerNote}
                  <div class="conflict">
                    {#if conflict}<p>冲突副本已保存为 <code>{conflict}</code>。</p>{/if}
                    <div class="conflict-actions">
                      {#if currentServerNote}
                        <button
                          class="secondary"
                          onclick={() => {
                            compare = currentServerNote!.content;
                            merging = true;
                            tools('服务器与本机');
                          }}>逐段合并</button
                        >
                        <button
                          class="secondary"
                          onclick={() => {
                            if (currentServerNote && confirmNavigation()) loadNote(currentServerNote);
                          }}>加载服务器版本</button
                        >
                      {/if}
                      {#if conflict}<button class="secondary" onclick={() => openNote(conflict)}
                          >查看副本 <ArrowUpRight size={14} /></button
                        >{/if}
                    </div>
                  </div>
                {/if}
                {#if path.startsWith('blog/')}
                  <div class="frontmatter">
                    <button
                      class="frontmatter-toggle"
                      onclick={() => {
                        frontmatterOpen = !frontmatterOpen;
                      }}
                      aria-expanded={frontmatterOpen}><Settings2 size={16} /> Frontmatter</button
                    >
                    {#if frontmatterOpen}
                      <div class="frontmatter-fields">
                        <label
                          >标题<input
                            value={textProperty('title')}
                            disabled={working}
                            onchange={(e) => changeField('title', e.currentTarget.value)}
                          /></label
                        >
                        <label
                          >日期<input
                            value={textProperty('date')}
                            placeholder="YYYY-MM-DD"
                            disabled={working}
                            onchange={(e) => changeField('date', e.currentTarget.value)}
                          /></label
                        >
                        <label
                          >标签<input
                            value={listTags()}
                            placeholder="逗号分隔"
                            disabled={working}
                            onchange={(e) =>
                              changeField(
                                'tags',
                                e.currentTarget.value
                                  .split(/[,，]/)
                                  .map((t) => t.trim())
                                  .filter(Boolean),
                              )}
                          /></label
                        >
                        <label class="checkbox"
                          ><input
                            type="checkbox"
                            checked={fields.document.get('draft') === true}
                            disabled={working}
                            onchange={(e) => changeField('draft', e.currentTarget.checked)}
                          /> 草稿</label
                        >
                      </div>
                    {/if}
                  </div>
                {/if}
                <div class="mode-switch" aria-label="编辑器显示模式">
                  <button onclick={() => tools('写作工具')}>工具</button>
                  {#if focus}<button onclick={() => (focus = false)}>退出专注</button>{/if}
                  <button
                    class:chosen={mode === 'source'}
                    aria-pressed={mode === 'source'}
                    onclick={() => {
                      mode = 'source';
                    }}><CodeXml size={15} /> 源码</button
                  >
                  <button
                    class:chosen={mode === 'preview'}
                    aria-pressed={mode === 'preview'}
                    onclick={() => {
                      mode = 'preview';
                    }}><Eye size={15} /> 预览</button
                  >
                  <button
                    class:chosen={mode === 'split'}
                    aria-pressed={mode === 'split'}
                    onclick={() => {
                      mode = 'split';
                    }}>双栏</button
                  >
                </div>
                <div class="editor-surfaces" class:split={mode === 'split'}>
                  {#if mode !== 'preview'}
                    <textarea
                      bind:this={noteSource}
                      onpaste={(e) => pasteImage(e, 'note')}
                      class="source"
                      bind:value={source}
                      spellcheck={false}
                      aria-label="Markdown 源码"
                      disabled={working}
                      placeholder="在这里写 Markdown…"
                    ></textarea>
                  {/if}
                  {#if mode !== 'source'}
                    <div class="note-preview">
                      <MarkdownPreview
                        source={path.startsWith('blog/') ? fields.body : source}
                        {path}
                        {token}
                        {wiki}
                      />
                    </div>
                  {/if}
                </div>
              {:else}
                <div class="empty">
                  <span class="empty-icon"><BookOpen size={24} /></span>
                  <p>选择一篇笔记开始阅读或编辑</p>
                </div>
              {/if}
            </div>
          </div>
        </section>
      {:else}
        <section class="page search">
          <header class="page-heading">
            <h1>搜索</h1>
            <button class="secondary" onclick={() => tools('AI 助手')}>AI 搜索</button>
          </header>
          <form
            class="search-form"
            onsubmit={(event) => {
              event.preventDefault();
              void search();
            }}
          >
            <Search size={19} />
            <input
              type="search"
              bind:value={query}
              aria-label="搜索词"
              placeholder="关键词或 #标签"
              required
            />
            <button class="primary" disabled={working}>搜索</button>
          </form>
          {#if submittedQuery && !hits.length}<p class="no-results">
              未找到与「{submittedQuery}」匹配的内容。
            </p>{/if}
          {#if hits.length}
            <ul class="search-results">
              {#each hits as hit (hit.kind + hit.key)}
                <li>
                  {#if hit.kind === 'note'}
                    <button onclick={() => openNote(hit.key)}
                      ><BookOpen size={16} /> {hit.key} <ArrowUpRight size={15} /></button
                    >
                  {:else}
                    <span class="hit-label"><MessageCircle size={16} /> 树洞</span>
                  {/if}
                  <p>{hit.snippet}</p>
                </li>
              {/each}
            </ul>
          {/if}
        </section>
      {/if}
    </main>
    <dialog
      bind:this={dialog}
      class="workbench"
      aria-label={panel}
      oncancel={(e) => {
        if (busy) e.preventDefault();
      }}
    >
      <header>
        <h2>{panel}</h2>
        <button class="icon-button" aria-label="关闭工具" disabled={busy} onclick={() => dialog.close()}
          ><X size={19} /></button
        >
      </header>
      {#if problem}<p role="alert" class="error-text">{problem}</p>{/if}
      {#if busy}<p>处理中…</p>{/if}
      <fieldset disabled={busy}>
        {#if panel === '记录回顾'}
          <Review
            items={collection}
            {starred}
            pick={(m) => {
              chosen = m;
              tools('树洞详情');
            }}
          />
        {:else if panel === '树洞详情' && chosen}
          {@const item = chosen}
          <MarkdownPreview source={item.body} path="memos/timeline.md" {token} />
          <div class="tools">
            <button onclick={() => quote(item)}>引用</button><button
              onclick={() => {
                selectMemo(item);
                dialog.close();
              }}>切换选中</button
            >
          </div>
          {#each collection.filter((m) => m.body.includes('reply: ' + item.id) || item.body.includes('reply: ' + m.id)) as related}
            <button class="snippet" onclick={() => (chosen = related)}>相关树洞 · {related.body}</button>
          {/each}
        {:else if panel === '历史版本' || panel === '回收站'}
          {#each history as v}
            <button class="snippet" onclick={() => inspect(v)}
              >{v.deleted ? '恢复' : '对比'}　{new Date(v.time).toLocaleString()}　{v.path}</button
            >
          {:else}<p>暂无记录</p>{/each}
        {:else if panel === '当前内容与旧版本' || panel === '服务器与本机'}
          <Compare
            original={merging ? compare : source}
            local={merging ? source : compare}
            apply={applyComparison}
          />
          {#if !merging}<button
              class="secondary"
              onclick={() => {
                applyComparison(compare);
                void saveNote();
              }}>回滚并保存</button
            >{/if}
        {:else if panel === '草稿与收藏'}
          <h3>浏览器本地草稿</h3>
          {#each drafts as file}<div class="tools">
              <button onclick={() => resume(file)}>{file}</button><button
                onclick={() => {
                  if (confirm('删除此本地草稿？')) forget(file);
                }}>移除</button
              >
            </div>{:else}<p>没有未保存的草稿。</p>{/each}
          <h3>收藏笔记</h3>
          {#each starred.filter((f) => f.endsWith('.md')) as file}<button
              class="snippet"
              onclick={() => {
                dialog.close();
                void openNote(file);
              }}>{file}</button
            >{/each}
        {:else if panel === '写作工具'}
          <p>{[...source].length} 字 · 约 {Math.ceil(source.length / 400)} 分钟阅读</p>
          <div class="tools">
            <button onclick={() => pin(path)}>{pinned.includes(path) ? '取消置顶' : '置顶'}</button>
            <button onclick={() => star(path)}>{starred.includes(path) ? '取消收藏' : '收藏'}</button>
            <button
              onclick={() => {
                focus = !focus;
                dialog.close();
              }}>{focus ? '退出专注' : '专注模式'}</button
            >
            <button disabled={!base || dirty} onclick={() => manage(true)}>移动或重命名</button>
            <button disabled={!base} onclick={() => tools('历史版本')}>历史版本</button>
            <button onclick={() => tools('插入表格')}>表格</button>
            <button onclick={() => tools('AI 助手')}>AI 助手</button>
            {#if path.startsWith('blog/')}
              <button
                onclick={() => {
                  const key = prompt('Frontmatter 字段名');
                  if (key) changeField(key, prompt('字段值') ?? '');
                }}>自定义字段</button
              >
              <button
                disabled={!base || dirty || fields.document.get('draft') !== false}
                onclick={publishBlog}>发布博客</button
              >
            {/if}
          </div>
          <h3>模板与导出</h3>
          <div class="tools">
            <button
              onclick={() => {
                const name = prompt('模板名称');
                if (name) {
                  templates = { ...templates, [name]: source };
                  storeLocal(prefix + 'templates', templates);
                }
              }}>存为模板</button
            >
            {#each Object.keys(templates) as name}<button
                onclick={() => {
                  if (confirm('用此模板替换编辑区？')) {
                    source = templates[name];
                    dialog.close();
                  }
                }}>{name}</button
              >{/each}
            {#each ['md', 'html', 'pdf'] as kind}<button onclick={() => exportNote(kind)}
                >{kind.toUpperCase()}</button
              >{/each}
          </div>
          <h3>目录</h3>
          {#each [...source.matchAll(/^(#{1,6})\s+(.+)$/gm)] as heading}
            <button
              class="snippet"
              style:padding-left={heading[1].length * 12 + 'px'}
              onclick={async () => {
                dialog.close();
                mode = 'source';
                await tick();
                noteSource?.focus();
                noteSource?.setSelectionRange(heading.index, heading.index + heading[0].length);
                if (noteSource)
                  noteSource.scrollTop = (noteSource.scrollHeight * heading.index) / source.length;
              }}>{heading[2]}</button
            >
          {/each}
          <h3>反向链接</h3>
          {#each backlinks as file}<button
              class="snippet"
              onclick={() => {
                dialog.close();
                void openNote(file);
              }}>{file}</button
            >{:else}<p>用 [[笔记名]] 或 [[完整路径]] 关联笔记。</p>{/each}
        {:else if panel === '插入表格'}
          {#each table as row, i}<div class="tools">
              {#each row as _, j}<input
                  aria-label={'第' + (i + 1) + '行第' + (j + 1) + '列'}
                  bind:value={table[i][j]}
                />{/each}
            </div>{/each}
          <div class="tools">
            <button onclick={() => table.push(table[0].map(() => ''))}>加行</button><button
              onclick={() => table.forEach((r) => r.push(''))}>加列</button
            ><button onclick={insertTable}>插入 Markdown</button>
          </div>
        {:else if panel === 'AI 助手'}
          <p>
            默认关闭。准备素材只从你的笔记服务器读取，确认发送后，模型才会收到框内的文字。搜索和推荐最多使用前
            40 篇笔记的开头。
          </p>
          <div class="tools">
            <select aria-label="任务" bind:value={task}
              >{#each ['润色', '标题与标签', '整理成文', '搜索', '相似笔记', '周报', '月报'] as action}<option
                  >{action}</option
                >{/each}</select
            >
            <button onclick={prepareAI}>准备素材</button>
          </div>
          <textarea aria-label="待发送内容" rows="8" bind:value={material}></textarea>
          <button class="primary" disabled={!material.trim()} onclick={askAI}>确认发送</button>
          {#if answer}<pre>{answer}</pre>
            <button class="secondary" onclick={() => saveFile(task + '.md', answer)}>下载结果</button>{/if}
        {/if}
      </fieldset>
    </dialog>
    {#if compose}
      <form
        class="composer"
        onsubmit={(event) => {
          event.preventDefault();
          void publish();
        }}
      >
        <div class="composer-heading">
          <h2>记一条</h2>
          <button
            type="button"
            class="icon-button"
            aria-label="收起快捷输入"
            onclick={() => {
              compose = false;
            }}><X size={19} /></button
          >
        </div>
        <textarea
          onpaste={(e) => pasteImage(e, 'memo')}
          bind:this={memoInput}
          bind:value={memoText}
          aria-label="树洞正文"
          placeholder="写下这一刻…"
          rows={5}
          onkeydown={(event) => {
            if ((event.metaKey || event.ctrlKey) && event.key === 'Enter') {
              event.preventDefault();
              void publish();
            }
          }}
        ></textarea>
        <div class="composer-actions">
          <label class="icon-button upload" title="添加附件"
            ><Paperclip size={19} />
            <input
              type="file"
              aria-label="上传树洞附件"
              disabled={working || attachments}
              onchange={(event) => attach(event, 'memo')}
            />
          </label>
          <div class="tools">
            {#each ['🙂', '🥰', '😐', '😢', '😠'] as mood}<button
                type="button"
                onclick={() => (memoText += ' #心情' + mood)}>{mood}</button
              >{/each}
          </div>
          <button class="primary" disabled={working || attachments || !memoText.trim()}
            ><Send size={16} /> 发布</button
          >
        </div>
      </form>
    {:else}
      <button class="capture" onclick={openComposer} aria-label="快捷记录"
        ><Plus size={23} /> <span>记一条</span></button
      >
    {/if}
  </div>
{/if}
