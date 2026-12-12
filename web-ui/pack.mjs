// Keep the dev/adapter output usable on its own. Only the embedded copy is packed.
import { mkdir, mkdtemp, readdir, readFile, rm, writeFile } from 'node:fs/promises';
import { join, dirname } from 'node:path';
import { tmpdir } from 'node:os';
import { gzipSync } from 'node:zlib';
import { execFileSync } from 'node:child_process';
const staging = await mkdtemp(join(tmpdir(), 'chlovoid-static-'));
async function visit(relative = '') {
  for (const entry of await readdir(join('build', relative), { withFileTypes: true })) {
    const path = join(relative, entry.name);
    if (entry.isDirectory()) {
      await visit(path);
      continue;
    }
    if (!entry.isFile()) throw Error('Unexpected non-file in build');
    const data = await readFile(join('build', path));
    const compress = /\.(js|css)$/.test(path) && data.length > 512;
    const file = join(staging, path + (compress ? '.gz' : ''));
    await mkdir(dirname(file), { recursive: true });
    await writeFile(file, compress ? gzipSync(data, {level: 9}) : data);
  }
}
try {
  await visit('');
  await readFile(join(staging, 'index.html'));
  execFileSync('rsync', ['-a', '--delete', staging + '/', '../server-go/webdist/']);
} finally {
  await rm(staging, {recursive:true,force:true});
}
