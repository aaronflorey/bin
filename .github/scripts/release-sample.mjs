// Writes the latest release of a fresh set of GitHub repositories, with its
// asset names, as the input for TestSelectionEval.
import { readFile, writeFile } from 'node:fs/promises';
import { setTimeout as sleep } from 'node:timers/promises';

const api = 'https://api.github.com';
const token = process.env.GITHUB_TOKEN;
const manifestPath = 'pkg/assets/testdata/compatibility/manifest.json';
const headers = {
  Accept: 'application/vnd.github+json',
  'User-Agent': 'release-sample',
  'X-GitHub-Api-Version': '2022-11-28',
  ...(token ? { Authorization: `Bearer ${token}` } : {}),
};
const searchPauseMs = 2500;
const rateLimitRetries = 3;
const lookupConcurrency = 5;
const pageSize = 100;
const maxPages = 10; // The search API serves at most 1000 results.

const [out, countArgument = '150'] = process.argv.slice(2);
const count = Number(countArgument);
if (!out || !Number.isInteger(count) || count < 1) {
  throw new Error('usage: node .github/scripts/release-sample.mjs <out.json> [count]');
}

function daysAgo(days) {
  return new Date(Date.now() - days * 86_400_000).toISOString().slice(0, 10);
}

function monthsAgo(months) {
  const date = new Date();
  date.setUTCMonth(date.getUTCMonth() - months);
  return date.toISOString().slice(0, 10);
}

const queries = [
  { label: 'popular-cli', q: 'topic:cli stars:>3000', sort: 'stars' },
  { label: 'new-cli', q: `topic:cli stars:>150 created:>${monthsAgo(12)}`, sort: 'stars' },
  { label: 'new-tui', q: `topic:tui stars:>150 created:>${monthsAgo(15)}`, sort: 'stars' },
  { label: 'recent-go', q: `language:Go topic:cli stars:200..3000 pushed:>${daysAgo(6 * 7)}`, sort: 'updated' },
  { label: 'recent-rust', q: `language:Rust topic:command-line-tool stars:200..3000 pushed:>${daysAgo(12 * 7)}`, sort: 'updated' },
];

function rateLimitWaitMs(response) {
  const retryAfter = Number(response.headers.get('retry-after'));
  if (retryAfter > 0) return retryAfter * 1000;
  if (response.headers.get('x-ratelimit-remaining') === '0') {
    return Math.max(Number(response.headers.get('x-ratelimit-reset')) * 1000 - Date.now(), 0) + 1000;
  }
  return 60_000;
}

// Returns null for a 404.
async function github(path) {
  for (let attempt = 0; ; attempt += 1) {
    const response = await fetch(`${api}${path}`, { headers });
    if (response.ok) return response.json();
    if (response.status === 404) return null;
    if (![403, 429].includes(response.status) || attempt === rateLimitRetries) {
      throw new Error(`GitHub API ${response.status} for ${path}`);
    }
    const wait = rateLimitWaitMs(response);
    console.error(`GitHub API ${response.status} for ${path}; retrying in ${Math.ceil(wait / 1000)}s`);
    await sleep(wait);
  }
}

async function* searchRepositories({ q, sort }) {
  for (let page = 1; page <= maxPages; page += 1) {
    await sleep(searchPauseMs);
    const path = `/search/repositories?q=${encodeURIComponent(q)}&sort=${sort}&order=desc&per_page=${pageSize}&page=${page}`;
    const results = await github(path);
    if (!results) throw new Error(`GitHub API 404 for ${path}`);
    yield results.items;
    if (results.items.length < pageSize) return;
  }
}

async function latestRelease(repo) {
  try {
    return await github(`/repos/${repo}/releases/latest`);
  } catch (error) {
    console.error(`skipping ${repo}: ${error.message}`);
    return null;
  }
}

async function sampleQuery(query, share, seen) {
  const sampled = [];
  if (share === 0) return sampled;
  for await (const items of searchRepositories(query)) {
    const repos = [];
    for (const item of items) {
      const key = item.full_name.toLowerCase();
      if (item.archived || item.disabled || seen.has(key)) continue;
      seen.add(key);
      repos.push(item.full_name);
    }
    while (repos.length > 0) {
      // Never look up more than the share still needs.
      const batch = repos.splice(0, Math.min(lookupConcurrency, share - sampled.length));
      const releases = await Promise.all(batch.map(latestRelease));
      for (const [index, release] of releases.entries()) {
        if (!release?.assets?.length) continue;
        sampled.push({
          repo: batch[index],
          tag: release.tag_name,
          group: query.label,
          assets: release.assets.map((asset) => asset.name),
        });
      }
      if (sampled.length === share) return sampled;
    }
  }
  return sampled;
}

const manifest = JSON.parse(await readFile(manifestPath, 'utf8'));
const seen = new Set(manifest.cases.map((item) => item.repo.toLowerCase()));
const sample = [];
for (const [index, query] of queries.entries()) {
  const share = Math.floor(count / queries.length) + (index < count % queries.length ? 1 : 0);
  const sampled = await sampleQuery(query, share, seen);
  console.error(`${query.label}: ${sampled.length}/${share} releases`);
  sample.push(...sampled);
}
if (sample.length === 0) throw new Error('no releases with assets found');
await writeFile(out, `${JSON.stringify(sample, null, 2)}\n`);
