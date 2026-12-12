import DOMPurify from 'dompurify';

import 'highlight.js/styles/github.css';

let diagram = 0;
export async function enrich(host: HTMLElement, signal: AbortSignal, wiki?: (name: string) => void) {
  const walker = document.createTreeWalker(host, NodeFilter.SHOW_TEXT);
  const nodes: Text[] = [];
  while (walker.nextNode()) {
    const node = walker.currentNode as Text;
    if (!node.parentElement?.closest('pre,code,a,script,style') && /(\[\[|\$)/.test(node.data))
      nodes.push(node);
  }
  for (const node of nodes) {
    const parts = document.createDocumentFragment();
    let start = 0;
    for (const m of node.data.matchAll(/\[\[([^\]\n]+)\]\]|\$\$([\s\S]+?)\$\$|\$([^$\n]+?)\$/g)) {
      parts.append(node.data.slice(start, m.index));
      if (m[1] && wiki) {
        const b = document.createElement('button');
        b.textContent = m[1];
        b.className = 'wiki';
        b.onclick = () => wiki(m[1]);
        parts.append(b);
      } else if (!m[1]) {
        const [{ default: katex }] = await Promise.all([import('katex'), import('katex/dist/katex.min.css')]);
        if (signal.aborted) return;
        const math = document.createElement('span');
        katex.render(m[2] ?? m[3], math, {
          throwOnError: false,
          trust: false,
          displayMode: !!m[2],
          maxExpand: 500,
          maxSize: 50,
        });
        parts.append(math);
      } else parts.append(m[0]);
      start = m.index + m[0].length;
    }
    parts.append(node.data.slice(start));
    node.replaceWith(parts);
  }
  for (const code of host.querySelectorAll<HTMLElement>('pre > code')) {
    const raw = code.textContent ?? '';
    if (raw.length > 50000) continue;
    if (code.classList.contains('language-mermaid')) {
      // Do not allow embedded directives to change diagram security settings.
      if (/%%\{|^\s*---/.test(raw)) continue;
      const { default: mermaid } = await import('mermaid');
      if (signal.aborted) return;
      mermaid.initialize({
        startOnLoad: false,
        securityLevel: 'strict',
        flowchart: { htmlLabels: false },
        suppressErrorRendering: true,
      });
      try {
        const result = await mermaid.render('cvdiagram' + ++diagram, raw);
        if (signal.aborted) return;
        const svg = DOMPurify.sanitize(result.svg, {
          USE_PROFILES: { svg: true, svgFilters: true },
          FORBID_TAGS: ['foreignObject', 'a', 'image'],
          RETURN_DOM_FRAGMENT: true,
        });
        if (svg) code.parentElement?.replaceWith(svg);
      } catch {
        /* Keep editable source visible for incomplete diagrams. */
      }
    } else if (code.className.startsWith('language-')) {
      const { default: hljs } = await import('highlight.js/lib/common');
      if (signal.aborted) return;
      hljs.highlightElement(code);
    }
  }
}
