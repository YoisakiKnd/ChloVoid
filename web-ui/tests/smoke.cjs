const { chromium } = require('playwright');
const assert = require('node:assert/strict');
const { mkdtemp, rm } = require('node:fs/promises');
const { join } = require('node:path');
const { tmpdir } = require('node:os');
const { spawn } = require('node:child_process');
const { createServer } = require('node:net');

async function freePort() {
  const listener = createServer();
  await new Promise((resolve, reject) => listener.listen(0, '127.0.0.1', resolve).once('error', reject));
  const port = listener.address().port;
  await new Promise((resolve) => listener.close(resolve));
  return port;
}

(async () => {
  const dir = await mkdtemp(join(tmpdir(), 'chlovoid-web-test-'));
  const port = await freePort();
  const root = 'http://127.0.0.1:' + port;
  const server = spawn(
    join(__dirname, '../../bin/chlovoid-server'),
    ['-listen', '127.0.0.1:' + port, '-vault', dir + '/vault', '-state', dir + '/state'],
    {
      env: { ...process.env, CHLOVOID_TOKEN: 'browser-smoke' },
      stdio: ['ignore', 'ignore', 'inherit'],
    },
  );
  let browser;
  try {
    for (let i = 0; i < 50; i++) {
      if (
        await fetch(root)
          .then((r) => r.ok)
          .catch(() => false)
      )
        break;
      if (i === 49) throw Error('server did not start');
      await new Promise((r) => setTimeout(r, 50));
    }
    browser = await chromium.launch();
    const errors = [];
    async function open(viewport) {
      const page = await browser.newPage({ viewport });
      page.setDefaultTimeout(8000);
      page.on('pageerror', (e) => {
        console.error(e);
        errors.push(e.message);
      });
      page.on('console', (event) => {
        if (event.type() === 'error') console.error(event.text());
      });
      await page.goto(root);
      await page.getByLabel('访问令牌').fill('browser-smoke', { timeout: 10000 });
      await page.getByRole('button', { name: '连接', exact: true }).click();
      await page.getByRole('heading', { name: '树洞' }).waitFor();
      return page;
    }
    const desktop = await open({ width: 1440, height: 900 });
    await desktop.getByRole('button', { name: '快捷记录' }).click();
    await desktop.getByLabel('树洞正文').fill('网页测试 **successful** #工作');
    await desktop.getByLabel('上传树洞附件').setInputFiles({
      name: 'sample.png',
      mimeType: 'image/png',
      buffer: Buffer.from(
        'iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAYAAAAfFcSJAAAADUlEQVQIHWP4z8DwHwAFgAI/ScLbtAAAAABJRU5ErkJggg==',
        'base64',
      ),
    });
    await desktop.waitForFunction(() =>
      document.querySelector('[aria-label="树洞正文"]').value.includes('assets'),
    );
    await desktop.getByRole('button', { name: '发布', exact: true }).click();
    await desktop.getByText('successful', { exact: true }).waitFor();
    await desktop.waitForFunction(() => !!document.querySelector('.memo img[src^="blob:"]'));
    await desktop.getByRole('button', { name: '笔记', exact: true }).click();
    await desktop.getByRole('button', { name: '新建笔记' }).click();
    await desktop.getByLabel('文件路径').fill('blog/smoke.md');
    await desktop.getByRole('button', { name: '创建', exact: true }).click();
    await desktop.getByLabel('标题').fill('浏览器草稿');
    await desktop.getByLabel('标签', { exact: true }).fill('webtest');
    await desktop.getByLabel('标签', { exact: true }).press('Tab');
    const source = desktop.getByLabel('Markdown 源码');
    await source.fill((await source.inputValue()) + '# Browser smoke\n\n长文内容');
    await desktop.getByRole('button', { name: '保存', exact: true }).click();
    await desktop.getByText('笔记已保存。').waitFor();
    await desktop.getByRole('button', { name: '双栏' }).click();
    await desktop.getByRole('heading', { name: 'Browser smoke' }).waitFor();
    await desktop.getByRole('button', { name: '搜索', exact: true }).click();
    await desktop.getByRole('searchbox').fill('#webtest');
    await desktop.locator('.search-form button').click();
    await desktop.getByRole('button', { name: 'blog/smoke.md' }).waitFor();
    const mobile = await open({ width: 390, height: 844 });
    await mobile.getByText('successful', { exact: true }).waitFor();
    await mobile.getByRole('button', { name: '快捷记录' }).click();
    await mobile.getByLabel('树洞正文').fill('手机视口测试');
    await mobile.getByRole('button', { name: '发布', exact: true }).click();
    await mobile.getByText('手机视口测试', { exact: true }).waitFor();
    assert.equal(await mobile.evaluate(() => document.documentElement.scrollWidth <= innerWidth), true);
    const click = async (name) => desktop.getByRole('button', { name, exact: true }).click();
    await click('笔记');
    await source.fill(
      (await source.inputValue()) + '\n\n$x^2$ \n\n~~~mermaid\ngraph TD\nA-->B\n~~~\n\n[[smoke]]',
    );
    await desktop.locator('.katex').first().waitFor();
    await desktop.locator('.note-preview svg').first().waitFor();
    await desktop.locator('.wiki').first().waitFor();
    await click('保存');
    await desktop.getByText('笔记已保存。').waitFor();
    await click('工具');
    await click('历史版本');
    await desktop.locator('dialog .snippet').first().click();
    await desktop.locator('.compare').waitFor();
    await click('采用右侧');
    assert(!(await source.inputValue()).includes('x^2'));
    await click('保存');
    await desktop.getByText('笔记已保存。').waitFor();
    const api = root + '/api/notes/blog/smoke.md';
    const headers = { Authorization: 'Bearer browser-smoke', 'Content-Type': 'application/json' };
    const remote = await (await fetch(api, { headers })).json();
    const res = await fetch(api, {
      headers,
      method: 'PUT',
      body: JSON.stringify({ base_sha256: remote.sha256, content: remote.content + '\\nremote' }),
    });
    assert.equal(res.status, 200);
    await source.fill((await source.inputValue()) + '\\nlocal');
    await click('保存');
    await click('逐段合并');
    await click('采用右侧');
    await click('保存');
    await desktop.getByText('笔记已保存。').waitFor();
    assert((await (await fetch(api, { headers })).json()).content.includes('local'));
    await click('树洞');
    await click('回顾');
    await desktop.locator('.heat button').first().waitFor();
    await click('随机漫游');
    await desktop.locator('dialog .snippet').first().click();
    await click('切换选中');
    desktop.on('dialog', async (d) => {
      await d.accept(d.type() === 'prompt' ? '摘录' : undefined);
    });
    await click('转笔记');
    await desktop.waitForFunction(() => document.querySelector('.source')?.value.includes('memo-ref'));
    await click('保存');
    await desktop.getByText('笔记已保存。').waitFor();
    await click('删除笔记');
    await click('回收站');
    await desktop.locator('dialog .snippet').first().click();
    await desktop.locator('.source').waitFor();
    assert((await source.inputValue()).includes('memo-ref'));
    await source.fill('# 草稿恢复');
    await desktop.reload();
    await click('笔记');
    await click('草稿与收藏');
    await click('projects/摘录.md');
    assert.equal(await source.inputValue(), '# 草稿恢复');
    assert.deepEqual(errors, []);
    console.log('Pass: formula diagram wiki history review conversion trash drafts');
    console.log(
      'Pass: Chromium desktop and mobile, token sign-in, two-way timeline, image upload, blog frontmatter, split preview and tag search.',
    );
  } finally {
    await browser?.close();
    server.kill();
    await rm(dir, { force: true, recursive: true });
  }
})().catch((error) => {
  console.error(error);
  process.exitCode = 1;
});
