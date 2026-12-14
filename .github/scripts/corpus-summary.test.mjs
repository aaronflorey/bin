import assert from 'node:assert/strict';
import { mkdtemp, mkdir, rm, writeFile } from 'node:fs/promises';
import path from 'node:path';
import { spawnSync } from 'node:child_process';
import test from 'node:test';
import { fileURLToPath } from 'node:url';

const script = fileURLToPath(new URL('./corpus-summary.mjs', import.meta.url));

test('corpus summary reports failures and keeps skipped, blocked, and missing cases unverified', async (t) => {
  const root = await mkdtemp(path.join(process.cwd(), '.test-tmp-corpus-summary-'));
  t.after(() => rm(root, { recursive: true, force: true }));
  const dataDir = path.join(root, 'pkg/assets/testdata/compatibility');
  await mkdir(dataDir, { recursive: true });
  const cases = [
    corpusCase('acme/default', 'darwin/arm64', 'tar_gzip', 'supported', 'selected'),
    {
      ...corpusCase('acme/assisted', 'darwin/arm64', 'app_archive', 'supported', 'ambiguous'),
      explicit_selections: [{ asset: 'first.dmg', package_type: 'dmg' }],
    },
    corpusCase('acme/refused', 'linux/amd64/glibc', 'no_payload', 'unsupported', 'refused'),
    corpusCase('acme/skipped', 'windows/amd64', 'zip', 'supported', 'selected'),
    { ...corpusCase('acme/blocked', 'darwin/arm64', 'tar_xz', 'supported', 'selected'), explicit_selections: [{ asset: 'second.dmg', package_type: 'dmg' }] },
    corpusCase('acme/missing', 'linux/amd64/musl', 'raw_executable', 'supported', 'selected'),
  ];
  await writeFile(path.join(dataDir, 'manifest.json'), JSON.stringify({ schema_version: 1, cases }));
  const events = [
    { Action: 'run', Test: 'TestCompatibilityCorpus' },
    { Action: 'run', Test: 'TestCompatibilityCorpus/acme/default/darwin/arm64' },
    { Action: 'pass', Test: 'TestCompatibilityCorpus/acme/default/darwin/arm64' },
    { Action: 'run', Test: 'TestCompatibilityCorpus/acme/assisted/darwin/arm64' },
    { Action: 'pass', Test: 'TestCompatibilityCorpus/acme/assisted/darwin/arm64' },
    { Action: 'run', Test: 'TestCompatibilityCorpus/acme/refused/linux/amd64/glibc' },
    { Action: 'output', Test: 'TestCompatibilityCorpus/acme/refused/linux/amd64/glibc', Output: '    compat_test.go:12: refusal changed\n' },
    { Action: 'fail', Test: 'TestCompatibilityCorpus/acme/refused/linux/amd64/glibc' },
    { Action: 'run', Test: 'TestCompatibilityCorpus/acme/skipped/windows/amd64' },
    { Action: 'skip', Test: 'TestCompatibilityCorpus/acme/skipped/windows/amd64' },
    { Action: 'run', Test: 'TestCompatibilityCorpus/acme/blocked/darwin/arm64' },
  ];
  const resultsPath = path.join(root, 'go-test.json');
  await writeFile(resultsPath, `${events.map((event) => JSON.stringify(event)).join('\n')}\n`);
  const run = spawnSync(process.execPath, [script, '--test-json', resultsPath], {
    cwd: root,
    encoding: 'utf8',
    env: { ...process.env, GITHUB_STEP_SUMMARY: '' },
  });
  assert.equal(run.status, 1, 'failed, skipped, blocked, and missing corpus cases must fail the report command');
  assert.equal(run.stderr, '', run.stderr);
  assert.notEqual(run.stdout, '', JSON.stringify({ error: run.error, signal: run.signal, stderr: run.stderr }));
  const output = run.stdout;
  assert.match(output, /\| default resolution \| 1\/3 \| 0 \| 1 \| 1 \| 1 \|/);
  assert.match(output, /\| assisted with --select \| 1\/1 \| 0 \| 0 \| 0 \| 0 \|/);
  assert.match(output, /\| expected refusal \| 0\/1 \| 1 \| 0 \| 0 \| 0 \|/);
  assert.match(output, /Failing cases:/);
  assert.match(output, /acme\/refused.*refusal changed/);
  assert.match(output, /acme\/skipped.*skip/);
  assert.match(output, /acme\/blocked.*blocked/);
  assert.match(output, /acme\/missing.*missing/);
  assert.match(output, /Explicit DMG selections: \*\*1\/2 verified\*\*; 1 unverified/);
  assert.match(output, /these results measure selection and payload resolution only/i);
});

function corpusCase(repo, target, pattern, outcome, defaultOutcome) {
  return {
    repo,
    tag: 'v1',
    batch: 'known',
    target,
    pattern,
    expectation: {
      outcome,
      asset: outcome === 'supported' ? 'fixture.tar.gz' : '',
      default_outcome: defaultOutcome,
      default_asset: defaultOutcome === 'selected' ? 'fixture.tar.gz' : '',
    },
  };
}
