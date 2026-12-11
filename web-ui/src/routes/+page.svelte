<script lang="ts">
  import { ArrowDown, ArrowUpRight, ArrowRight, BookOpen, CircleAlert, Cloud, CodeXml,
    Eye, FilePlus2, Hash, LogOut, MessageCircle, Paperclip, Plus, RefreshCw, Search, Send,
    Settings2, Trash2, X } from 'lucide-svelte';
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
    return new Intl.DateTimeFormat('zh-CN', { month: 'long', day: 'numeric', year: 'numeric' }).format(new Date(value));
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
        request<{ items: TreeNode[] }>(clean, '/notes/tree')
      ]);
      token = clean;
      tokenInput = '';
      sessionStorage.setItem('chlovoid.token', clean);
      memos = memoPage.items;
      nextCursor = memoPage.next_cursor;
      tree = notes.items;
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
    if (credential) void login(credential).finally(() => { starting = false; });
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
    try { await timeline(filter); } catch (reason) { failure(reason); }
  }
  async function showNotes() {
    view = 'notes';
    clearFeedback();
    try { await updateTree(); } catch (reason) { failure(reason); }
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
    working = true;
    clearFeedback();
    try {
      await request<Memo>(token, '/memos', { method: 'POST', body: JSON.stringify(pendingMemo) });
      pendingMemo = undefined;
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
        body: JSON.stringify({ content: source, base_sha256: base })
      });
      if (result.note) loadNote(result.note);
      notice = '笔记已保存。';
      await updateTree();
    } catch (reason) {
      if (reason instanceof HttpError && reason.status === 409) {
        conflict = typeof reason.payload.conflict_path === 'string' ? reason.payload.conflict_path : '';
        currentServerNote = reason.payload.note as Note | undefined;
        notice = '检测到笔记版本冲突。';
        try { await updateTree(); } catch (refreshError) { failure(refreshError); }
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
      await request<NoteResult>(token, noteRoute(path), { method: 'DELETE', body: JSON.stringify({ base_sha256: base }) });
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
    } catch (reason) { failure(reason); }
  }

  async function attach(event: Event, target: 'memo' | 'note') {
    const input = event.currentTarget as HTMLInputElement;
    const file = input.files?.[0];
    input.value = '';
    if (!file || attachments) return;
    const focusPath = path;
    clearFeedback();
    attachments = true;
    const body = new FormData();
    body.append('file', file);
    try {
      const result = await request<{ path: string }>(token, '/assets', { method: 'POST', body });
      const prefix = target === 'note' ? '../'.repeat(focusPath.split('/').length - 1) : '../';
      const destination = prefix + result.path.replace(/^\.\.\//, '');
      const label = file.name.replace(/[\[\]\\\r\n]/g, '');
      const link = (file.type.startsWith('image/') && !destination.endsWith('.bin') ? '!' : '') +
        '[' + label + '](' + destination + ')';
      if (target === 'memo') memoText += (memoText ? '\n\n' : '') + link;
      else if (path === focusPath) source += (source ? '\n\n' : '') + link;
    } catch (reason) {
      failure(reason);
    } finally { attachments = false; }
  }
  async function search() {
    if (!query.trim() || working) return;
    clearFeedback();
    working = true;
    try {
      const input = query.trim();
      hits = (await request<{ items: Hit[] }>(token, '/search?' + new URLSearchParams({ q: input }))).items;
      submittedQuery = input;
    } catch (reason) { failure(reason); }
    finally { working = false; }
  }
  function memoTags(body: string) {
    return [...new Set(Array.from(body.matchAll(/(?:^|[^\p{L}\p{N}_#/])#([\p{L}\p{N}_-]+)/gu), m => m[1]))];
  }
  function keyboard(event: KeyboardEvent) {
    if (!connected) return;
    if ((event.metaKey || event.ctrlKey) && event.key.toLowerCase() === 's' && view === 'notes' && path) {
      event.preventDefault();
      void saveNote();
    }
    if (event.key === 'Escape' && compose) compose = false;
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
    <form class="login-card" onsubmit={(event) => { event.preventDefault(); void login(tokenInput); }}>
      <img class="brand-mark" src="/favicon.svg" alt="" />
      <h1>ChloVoid</h1>
      <label for="token">访问令牌</label>
      <input id="token" type="password" bind:value={tokenInput} autocomplete="current-password"
        placeholder="CHLOVOID_TOKEN" required />
      {#if error}<p class="error-text" role="alert">{error}</p>{/if}
      <button class="primary" disabled={working}>{working ? '连接中…' : '连接'} <ArrowRight size={16} /></button>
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
        <button class:active={view === 'memos'} aria-current={view === 'memos' ? 'page' : undefined} onclick={() => showTimeline()}>
          <MessageCircle size={19} /> <span>树洞</span>
        </button>
        <button class:active={view === 'notes'} aria-current={view === 'notes' ? 'page' : undefined} onclick={showNotes}>
          <BookOpen size={19} /> <span>笔记</span>
        </button>
        <button class:active={view === 'search'} aria-current={view === 'search' ? 'page' : undefined}
          onclick={() => { view = 'search'; clearFeedback(); }}>
          <Search size={19} /> <span>搜索</span>
        </button>
      </nav>
      <div class="rail-bottom">
        <span class="connection"><Cloud size={17} /> 已连接</span>
        <button type="button" class="icon-button logout" onclick={logout} aria-label="断开连接" title="断开连接">
          <LogOut size={17} />
        </button>
      </div>
    </aside>

    <main class:notes-view={view === 'notes'}>
      {#if error || notice}
        <div class="feedback" class:failure={!!error} role={error ? 'alert' : 'status'}>
          {#if error}<CircleAlert size={17} />{/if}
          <span>{error || notice}</span>
          <button type="button" class="icon-button" aria-label="关闭提示" onclick={clearFeedback}><X size={15} /></button>
        </div>
      {/if}

      {#if view === 'memos'}
        <section class="page timeline">
          <header class="page-heading">
            <h1>树洞</h1>
            <button class="icon-button" title="刷新时间线" aria-label="刷新时间线" onclick={() => showTimeline(tag)}><RefreshCw size={18} /></button>
          </header>
          {#if tag}
            <button class="tag active-tag" onclick={() => showTimeline()} aria-label={'清除标签 ' + tag}><Hash size={13} />{tag}<X size={13} /></button>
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
                          <button class="tag" onclick={() => showTimeline(label)}><Hash size={12} />{label}</button>
                        {/each}
                      </div>
                    {/if}
                  </article>
                {/each}
              </div>
            </section>
          {/each}
          {#if nextCursor}
            <button class="secondary load-more" onclick={() => timeline(tag, nextCursor).catch(failure)}><ArrowDown size={15} /> 加载更多</button>
          {/if}
        </section>
      {:else if view === 'notes'}
        <section class="page notes">
          <header class="page-heading">
            <h1>笔记</h1>
            <button class="secondary" onclick={() => { adding = !adding; newPath = 'projects/'; }}><FilePlus2 size={16} /> 新建笔记</button>
          </header>
          {#if adding}
            <form class="new-note" onsubmit={(event) => { event.preventDefault(); createNote(); }}>
              <label for="note-path">文件路径</label>
              <input id="note-path" bind:value={newPath} placeholder="projects/项目/笔记.md" required />
              <button class="primary" type="submit">创建</button>
              <button type="button" class="icon-button" aria-label="取消创建" onclick={() => { adding = false; }}><X size={17} /></button>
            </form>
          {/if}
          <div class="note-workspace">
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
                    <label class="icon-button upload" title="上传附件"><Paperclip size={17} />
                      <input type="file" aria-label="上传笔记附件" disabled={!canEdit || attachments} onchange={(event) => attach(event, 'note')} />
                    </label>
                    {#if base}
                      <button type="button" class="icon-button delete" aria-label="删除笔记" title="删除笔记" disabled={!canEdit} onclick={removeNote}><Trash2 size={17} /></button>
                    {/if}
                    <button type="button" class="primary" disabled={!canEdit || attachments} onclick={saveNote}>保存</button>
                  </div>
                </header>
                {#if conflict || currentServerNote}
                  <div class="conflict">
                    {#if conflict}<p>冲突副本已保存为 <code>{conflict}</code>。</p>{/if}
                    <div class="conflict-actions">
                      {#if currentServerNote}
                        <button class="secondary" onclick={() => { if (currentServerNote && confirmNavigation()) loadNote(currentServerNote); }}>加载服务器版本</button>
                      {/if}
                      {#if conflict}<button class="secondary" onclick={() => openNote(conflict)}>查看副本 <ArrowUpRight size={14} /></button>{/if}
                    </div>
                  </div>
                {/if}
                {#if path.startsWith('blog/')}
                  <div class="frontmatter">
                    <button class="frontmatter-toggle" onclick={() => { frontmatterOpen = !frontmatterOpen; }}
                      aria-expanded={frontmatterOpen}><Settings2 size={16} /> Frontmatter</button>
                    {#if frontmatterOpen}
                      <div class="frontmatter-fields">
                        <label>标题<input value={textProperty('title')} disabled={working} onchange={(e) => changeField('title', e.currentTarget.value)} /></label>
                        <label>日期<input value={textProperty('date')} placeholder="YYYY-MM-DD" disabled={working}
                          onchange={(e) => changeField('date', e.currentTarget.value)} /></label>
                        <label>标签<input value={listTags()} placeholder="逗号分隔" disabled={working}
                          onchange={(e) => changeField('tags', e.currentTarget.value.split(/[,，]/).map((t) => t.trim()).filter(Boolean))} /></label>
                        <label class="checkbox"><input type="checkbox" checked={fields.document.get('draft') === true} disabled={working}
                          onchange={(e) => changeField('draft', e.currentTarget.checked)} /> 草稿</label>
                      </div>
                    {/if}
                  </div>
                {/if}
                <div class="mode-switch" aria-label="编辑器显示模式">
                  <button class:chosen={mode === 'source'} aria-pressed={mode === 'source'} onclick={() => { mode = 'source'; }}><CodeXml size={15} /> 源码</button>
                  <button class:chosen={mode === 'preview'} aria-pressed={mode === 'preview'} onclick={() => { mode = 'preview'; }}><Eye size={15} /> 预览</button>
                  <button class:chosen={mode === 'split'} aria-pressed={mode === 'split'} onclick={() => { mode = 'split'; }}>双栏</button>
                </div>
                <div class="editor-surfaces" class:split={mode === 'split'}>
                  {#if mode !== 'preview'}
                    <textarea class="source" bind:value={source} spellcheck={false} aria-label="Markdown 源码" disabled={working}
                      placeholder="在这里写 Markdown…"></textarea>
                  {/if}
                  {#if mode !== 'source'}
                    <div class="note-preview"><MarkdownPreview source={path.startsWith('blog/') ? fields.body : source} {path} {token} /></div>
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
          <header class="page-heading"><h1>搜索</h1></header>
          <form class="search-form" onsubmit={(event) => { event.preventDefault(); void search(); }}>
            <Search size={19} />
            <input type="search" bind:value={query} aria-label="搜索词" placeholder="关键词或 #标签" required />
            <button class="primary" disabled={working}>搜索</button>
          </form>
          {#if submittedQuery && !hits.length}<p class="no-results">未找到与「{submittedQuery}」匹配的内容。</p>{/if}
          {#if hits.length}
            <ul class="search-results">
              {#each hits as hit (hit.kind + hit.key)}
                <li>
                  {#if hit.kind === 'note'}
                    <button onclick={() => openNote(hit.key)}><BookOpen size={16} /> {hit.key} <ArrowUpRight size={15} /></button>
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
    {#if compose}
      <form class="composer" onsubmit={(event) => { event.preventDefault(); void publish(); }}>
        <div class="composer-heading">
          <h2>记一条</h2>
          <button type="button" class="icon-button" aria-label="收起快捷输入" onclick={() => { compose = false; }}><X size={19} /></button>
        </div>
        <textarea bind:this={memoInput} bind:value={memoText} aria-label="树洞正文" placeholder="写下这一刻…" rows={5}
          onkeydown={(event) => { if ((event.metaKey || event.ctrlKey) && event.key === 'Enter') { event.preventDefault(); void publish(); } }}></textarea>
        <div class="composer-actions">
          <label class="icon-button upload" title="添加附件"><Paperclip size={19} />
            <input type="file" aria-label="上传树洞附件" disabled={working || attachments} onchange={(event) => attach(event, 'memo')} />
          </label>
          <button class="primary" disabled={working || attachments || !memoText.trim()}><Send size={16} /> 发布</button>
        </div>
      </form>
    {:else}
      <button class="capture" onclick={openComposer} aria-label="快捷记录"><Plus size={23} /> <span>记一条</span></button>
    {/if}
  </div>
{/if}
