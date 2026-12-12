<script lang="ts">
  import DOMPurify from 'dompurify';
  import { marked } from 'marked';

  import { enrich } from './render';
  let {
    source,
    path,
    token,
    wiki,
  }: { wiki?: (file: string) => void; source: string; path: string; token: string } = $props();
  let preview = $state<HTMLDivElement>();

  $effect(() => {
    const host = preview;
    if (!host) return;
    const sourcePath = path;
    const authorization = token;
    const html = marked.parse(source, { async: false });
    const sanitized = DOMPurify.sanitize(html, { USE_PROFILES: { html: true }, RETURN_DOM_FRAGMENT: true });
    if (!sanitized) {
      host.replaceChildren();
      return;
    }
    const controller = new AbortController();
    const objectURLs: string[] = [];

    for (const image of sanitized.querySelectorAll('img')) {
      const url = image.getAttribute('src');
      if (!url || url.startsWith('data:')) continue;
      image.removeAttribute('src');
      try {
        const base = new URL('/' + sourcePath.split('/').map(encodeURIComponent).join('/'), location.origin);
        const asset = new URL(url, base);
        if (asset.origin !== location.origin || !asset.pathname.startsWith('/assets/')) continue;
        fetch('/api' + asset.pathname, {
          headers: { Authorization: 'Bearer ' + authorization },
          signal: controller.signal,
        })
          .then(async (response) => {
            if (!response.ok) return;
            const data = await response.blob();
            if (controller.signal.aborted || !data.type.startsWith('image/')) return;
            const blobURL = URL.createObjectURL(data);
            objectURLs.push(blobURL);
            image.src = blobURL;
          })
          .catch(() => {});
      } catch {
        // A malformed image URL leaves its alternative text visible.
      }
    }
    for (const link of sanitized.querySelectorAll('a')) {
      link.target = '_blank';
      link.rel = 'noopener noreferrer';
    }
    host.replaceChildren(sanitized);
    void enrich(host, controller.signal, wiki).catch(() => {});
    return () => {
      controller.abort();
      for (const url of objectURLs) URL.revokeObjectURL(url);
    };
  });
</script>

<div class="markdown" bind:this={preview}></div>
