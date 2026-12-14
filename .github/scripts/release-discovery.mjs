import { appendFile, mkdir, readFile, writeFile } from 'node:fs/promises';
import { spawnSync } from 'node:child_process';

const api = 'https://api.github.com';
const token = process.env.GITHUB_TOKEN;
const seenPath = '.reliability-seen/repos.json';
const manifestPath = 'pkg/assets/testdata/compatibility/manifest.json';
const headers = {
  Accept: 'application/vnd.github+json',
  'X-GitHub-Api-Version': '2022-11-28',
  ...(token ? { Authorization: `Bearer ${token}` } : {}),
};

async function github(path) {
  const response = await fetch(`${api}${path}`, { headers });
  if (!response.ok) throw new Error(`GitHub API ${response.status} for ${path}`);
  return response.json();
}

async function readJSON(path, fallback) {
  try {
    return JSON.parse(await readFile(path, 'utf8'));
  } catch (error) {
    if (error.code === 'ENOENT') return fallback;
    throw error;
  }
}

const seen = new Set(await readJSON(seenPath, []));
const pinned = await readJSON(manifestPath, null);
if (!pinned || pinned.schema_version == null || !Array.isArray(pinned.cases)) {
  throw new Error(`missing or invalid pinned corpus manifest: ${manifestPath}`);
}
const pinnedByRepo = new Map();
for (const item of pinned.cases) {
  const repo = item.repo.toLowerCase();
  if (!pinnedByRepo.has(repo)) pinnedByRepo.set(repo, { repo: item.repo, tags: new Set() });
  pinnedByRepo.get(repo).tags.add(item.tag);
}
const pinnedRepos = new Set(pinnedByRepo.keys());
const candidates = [];
const discoveryFailures = [];
for (let page = 1; page <= 5 && candidates.length < 10; page += 1) {
  const results = await github(
    `/search/repositories?q=stars%3A%3E500+topic%3Acommand-line&sort=updated&order=desc&per_page=100&page=${page}`,
  );
  for (const repo of results.items) {
    const fullName = repo.full_name.toLowerCase();
    if (repo.archived || repo.disabled || seen.has(fullName) || pinnedRepos.has(fullName)) continue;
    if (!/^[a-z0-9_.-]+\/[a-z0-9_.-]+$/i.test(repo.full_name)) continue;
    try {
      const release = await github(`/repos/${repo.full_name}/releases/latest`);
      if (!Array.isArray(release.assets) || release.assets.length === 0) continue;
      candidates.push({ repo: repo.full_name, release });
      seen.add(fullName);
    } catch (error) {
      discoveryFailures.push({ repo: repo.full_name, error: error.message });
      continue;
    }
    if (candidates.length === 10) break;
  }
  if (results.items.length < 100) break;
}

const summary = [];
summary.push('# Weekly release discovery');
summary.push('');
summary.push(`Fresh repositories with published release assets selected: **${candidates.length}/10**. Discovery uses public GitHub repository metadata; it does not check out or run project code.`);
summary.push('');
summary.push('| Repository | Current release tag | Inspect outcome | Details |');
summary.push('| --- | --- | --- | --- |');

let providerFailures = 0;
let unresolved = 0;
let resolved = 0;
const pinnedInspectResults = [];
for (const candidate of candidates) {
  const repo = candidate.repo;
  const currentTag = candidate.release.tag_name;
  const inspected = await inspect(repo, currentTag);
  if (inspected.category === 'resolved') resolved += 1;
  else if (inspected.category === 'unresolved') unresolved += 1;
  else providerFailures += 1;
  summary.push(`| \`${repo}\` | \`${currentTag}\` | ${inspected.outcome} | ${String(inspected.detail).replaceAll('|', '\\|').replaceAll('\n', ' ').slice(0, 240)} |`);
}

summary.push('');
summary.push(`Outcome counts (denominator ${candidates.length}): resolved ${resolved}, unresolved ${unresolved}, provider/infrastructure failures ${providerFailures}.`);
for (const failure of discoveryFailures) {
  summary.push(`- Discovery API failure for \`${failure.repo}\`: ${failure.error}`);
}
summary.push('');
summary.push('## Pinned corpus release changes');
summary.push('');
summary.push('| Repository | Pinned tag | Current latest tag | Status |');
summary.push('| --- | --- | --- | --- |');
for (const item of pinnedByRepo.values()) {
  try {
    const release = await github(`/repos/${item.repo}/releases/latest`);
    const tags = [...item.tags].sort();
    const status = item.tags.has(release.tag_name) ? 'unchanged' : 'changed';
    summary.push(`| \`${item.repo}\` | \`${tags.join(', ')}\` | \`${release.tag_name}\` | ${status} |`);
    if (status === 'changed' && Array.isArray(release.assets) && release.assets.length > 0) {
      const inspected = await inspect(item.repo, release.tag_name);
      pinnedInspectResults.push({ repo: item.repo, outcome: inspected.outcome, detail: inspected.detail });
    } else if (status === 'changed') {
      pinnedInspectResults.push({ repo: item.repo, outcome: 'skipped', detail: 'current release has no downloadable assets' });
    }
  } catch (error) {
    summary.push(`| \`${item.repo}\` | \`${[...item.tags].sort().join(', ')}\` | unavailable | blocked: ${error.message.replaceAll('|', '\\|')} |`);
  }
}
if (pinnedInspectResults.length > 0) {
  summary.push('');
  summary.push('Changed pinned release inspection outcomes:');
  for (const result of pinnedInspectResults) {
    summary.push(`- \`${result.repo}\`: **${result.outcome}**${result.detail ? ` — ${String(result.detail).replaceAll('\n', ' ')}` : ''}`);
  }
}
if (candidates.length < 10) {
  summary.push('');
  summary.push('**Incomplete discovery:** fewer than ten unseen repositories were available in the search results.');
}
await mkdir('.reliability-seen', { recursive: true });
await writeFile(seenPath, `${JSON.stringify([...seen].sort(), null, 2)}\n`);
if (process.env.GITHUB_STEP_SUMMARY) {
  await appendFile(process.env.GITHUB_STEP_SUMMARY, `${summary.join('\n')}\n`);
}
if (candidates.length !== 10) process.exitCode = 1;

async function inspect(repo, tag) {
  const result = spawnSync('./bin-test', ['inspect', '--json', `github.com/${repo}/releases/tag/${encodeURIComponent(tag)}`], {
    encoding: 'utf8',
    timeout: 120_000,
    maxBuffer: 8 * 1024 * 1024,
  });
  let report;
  try {
    report = JSON.parse(result.stdout);
  } catch {
    return {
      category: 'failed',
      outcome: result.error?.code === 'ETIMEDOUT' ? 'timeout' : 'invalid report',
      detail: result.stderr.trim() || result.error?.message || `inspect exited ${result.status}`,
    };
  }
  if (result.status !== 0) {
    return {
      category: 'failed',
      outcome: `failed (exit ${result.status}; report ${report.status ?? 'missing status'})`,
      detail: report.error || report.reason || result.stderr.trim() || 'inspect command failed',
    };
  }
  if (!['resolved', 'unresolved', 'failed'].includes(report.status)) {
    return { category: 'failed', outcome: 'invalid report', detail: `unexpected inspect status ${report.status ?? 'missing'}` };
  }
  if (report.status === 'resolved' && !sameTag(report.source?.version, tag)) {
    return {
      category: 'failed',
      outcome: 'metadata mismatch',
      detail: `inspect version ${report.source?.version ?? 'missing'} does not match release ${tag}`,
    };
  }
  return {
    category: report.status === 'failed' ? 'failed' : report.status,
    outcome: report.status,
    detail: report.error || report.reason || report.artifact?.source_asset || 'no diagnostic',
  };
}

function sameTag(version, tag) {
  return typeof version === 'string' && (version === tag || version.replace(/^v/, '') === tag.replace(/^v/, ''));
}
