import assert from 'node:assert/strict';
import { mkdtemp, mkdir, readFile, rm, writeFile } from 'node:fs/promises';
import path from 'node:path';
import { spawnSync } from 'node:child_process';
import test from 'node:test';
import { fileURLToPath } from 'node:url';

const script = fileURLToPath(new URL('./release-discovery.mjs', import.meta.url));

test('discovery summarizes ten fresh inspections and changed pinned releases', async (t) => {
  const root = await mkdtemp(path.join(process.cwd(), '.test-tmp-release-discovery-'));
  t.after(() => rm(root, { recursive: true, force: true }));
  await mkdir(path.join(root, 'pkg/assets/testdata/compatibility'), { recursive: true });
  await mkdir(path.join(root, '.reliability-seen'), { recursive: true });
  await writeFile(path.join(root, 'pkg/assets/testdata/compatibility/manifest.json'), JSON.stringify({
    schema_version: 1,
    cases: [
      { repo: 'acme/changed', tag: 'v0' },
      { repo: 'acme/changed', tag: 'v1' },
      { repo: 'acme/steady', tag: 'v1' },
      { repo: 'acme/blocked', tag: 'v4' },
    ],
  }));
  const mockFetch = String.raw`
    import childProcess from 'node:child_process';
    import { appendFileSync } from 'node:fs';
    import { syncBuiltinESMExports } from 'node:module';
    const json = (body) => new Response(JSON.stringify(body), { status: 200 });
    globalThis.fetch = async (url) => {
      const pathname = new URL(url).pathname;
      if (pathname === '/search/repositories') {
        return json({ items: [
          ...Array.from({ length: 10 }, (_, i) => ({ full_name: 'acme/fresh-' + i })),
          { full_name: 'acme/changed' },
        ] });
      }
      const match = pathname.match(/^\/repos\/([^/]+\/[^/]+)\/releases\/latest$/);
      if (!match) return new Response('missing', { status: 404 });
      if (match[1] === 'acme/blocked') return new Response('temporary error', { status: 503 });
      return json({ tag_name: match[1] === 'acme/changed' ? 'v2' : 'v1', assets: [{ name: 'release.tar.gz' }] });
    };
    childProcess.spawnSync = (command, args) => {
      const source = args[2].replace('github.com/', '');
      const [repo, tag] = source.split('/releases/tag/');
      const version = decodeURIComponent(tag);
      appendFileSync(process.env.INSPECT_CALLS, repo + '@' + version + '\n');
      let report = { status: 'failed', source: { version }, error: 'provider unavailable' };
      if (repo === 'acme/fresh-0' || repo === 'acme/fresh-8' || repo === 'acme/changed') report = { status: 'resolved', source: { version }, artifact: { source_asset: 'release.tar.gz' } };
      if (repo === 'acme/fresh-1') report = { status: 'unresolved', source: { version }, reason: 'ambiguous release' };
      return { status: repo === 'acme/fresh-8' ? 7 : 0, stdout: JSON.stringify(report), stderr: '' };
    };
    syncBuiltinESMExports();
  `;
  const preloadPath = path.join(root, 'mock.mjs');
  await writeFile(preloadPath, mockFetch);
  const summaryPath = path.join(root, 'summary.md');
  const callsPath = path.join(root, 'calls.txt');
  const run = spawnSync(process.execPath, ['--import', preloadPath, script], {
    cwd: root,
    encoding: 'utf8',
    env: { ...process.env, GITHUB_TOKEN: 'fixture', GITHUB_STEP_SUMMARY: summaryPath, INSPECT_CALLS: callsPath },
  });
  assert.equal(run.status, 0, run.stderr);
  const summary = await readFile(summaryPath, 'utf8');
  const calls = (await readFile(callsPath, 'utf8')).trim().split('\n');
  assert.match(summary, /Fresh repositories with published release assets selected: \*\*10\/10\*\*/);
  assert.match(summary, /resolved 1, unresolved 1, provider\/infrastructure failures 8/);
  assert.match(summary, /failed \(exit 7; report resolved\)/);
  assert.match(summary, /\| `acme\/changed` \| `v0, v1` \| `v2` \| changed \|/);
  assert.match(summary, /\| `acme\/blocked` \| `v4` \| unavailable \| blocked: GitHub API 503/);
  assert.match(summary, /`acme\/changed`: \*\*resolved\*\*/);
  assert.doesNotMatch(summary, /`acme\/steady`: \*\*resolved\*\*/);
  assert.equal(calls.filter((call) => call.startsWith('acme/changed@')).length, 1);
  assert.ok(calls.includes('acme/changed@v2'));
  assert.ok(!calls.some((call) => call.startsWith('acme/steady@')));
});
