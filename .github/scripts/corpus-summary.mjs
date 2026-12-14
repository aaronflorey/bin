import { readFile } from 'node:fs/promises';

const manifest = JSON.parse(await readFile('pkg/assets/testdata/compatibility/manifest.json', 'utf8'));
if (!Array.isArray(manifest.cases)) throw new Error('compatibility manifest has no cases array');
const args = process.argv.slice(2);
let testJSONPath;
if (args.length > 0) {
  if (args.length !== 2 || args[0] !== '--test-json') throw new Error('usage: node corpus-summary.mjs [--test-json <go-test-json-file>]');
  testJSONPath = args[1];
}

const targets = new Map();
const patterns = new Map();
const batches = new Map();
const paths = new Map();
let captureError = '';
let testEvents = new Map();
if (testJSONPath) {
  try {
    testEvents = parseGoTestJSON(await readFile(testJSONPath, 'utf8'));
  } catch (error) {
    captureError = `Could not read Go test JSON (${error.message}); all corpus cases are blocked and unverified.`;
  }
}

const results = manifest.cases.map((item) => {
  const path = resolutionPath(item);
  const name = `TestCompatibilityCorpus/${item.repo}/${item.target}`;
  const events = testEvents.get(name);
  const result = captureError ? 'blocked' : !testJSONPath ? 'not-run' : caseResult(events, testEvents.packageBlocked);
  const record = { item, path, name, events, result };
  increment(targets, item.target || 'unspecified', record);
  increment(patterns, item.pattern, record);
  increment(batches, item.batch || 'unspecified', record);
  increment(paths, path, record);
  return record;
});

let defaultSelected = 0;
let assisted = 0;
let expectedRefusals = 0;
for (const item of manifest.cases) {
  if (typeof item.pattern !== 'string' || item.pattern === '') throw new Error(`missing recorded packaging pattern for ${item.repo}`);
  if (item.expectation?.outcome === 'supported' && item.expectation.default_outcome === 'selected') defaultSelected += 1;
  else if (item.expectation?.outcome === 'supported' && item.expectation.default_outcome === 'ambiguous') assisted += 1;
  else if (item.expectation?.outcome === 'unsupported' && item.expectation.default_outcome === 'refused') expectedRefusals += 1;
}
const unclassified = manifest.cases.length - defaultSelected - assisted - expectedRefusals;

const output = [
  '## Pinned compatibility corpus',
  '',
  `Reviewed pinned cases: **${manifest.cases.length}**. See [the manifest](pkg/assets/testdata/compatibility/manifest.json) for release provenance and expected outcomes.`,
  '',
  '| Expected default outcome | Cases |',
  '| --- | ---: |',
  `| Expected default resolutions | ${defaultSelected} |`,
  `| Expected ambiguities resolved with --select | ${assisted} |`,
  `| Expected refusals | ${expectedRefusals} |`,
  `| Unclassified manifest cases | ${unclassified} |`,
  '',
];
if (testJSONPath) {
  output.push('', '### Go compatibility resolution test results', '',
    'These results measure selection and payload resolution only; they do not establish installation or lifecycle success.',
    '',
    '| Resolution path | Passes / attempted | Failed | Skipped | Blocked | Missing |',
    '| --- | ---: | ---: | ---: | ---: | ---: |',
    ...renderTable(paths),
  );
  for (const [title, grouped] of [
    ['Target', targets],
    ['Packaging pattern', patterns],
    ['Batch', batches],
  ]) {
    output.push('', `#### By ${title.toLowerCase()}`, '',
      `| ${title} | Passes / attempted | Failed | Skipped | Blocked | Missing |`,
      '| --- | ---: | ---: | ---: | ---: | ---: |',
      ...renderTable(grouped),
    );
  }
  const failed = results.filter(({ result }) => result === 'fail');
  const unverified = results.filter(({ result }) => ['skip', 'blocked', 'missing'].includes(result));
  const dmgs = results.flatMap(({ item, result }) => (item.explicit_selections || [])
    .filter(({ package_type }) => package_type === 'dmg')
    .map(({ asset }) => ({ repo: item.repo, asset, result })));
  output.push('', `Explicit DMG selections: **${dmgs.filter(({ result }) => result === 'pass').length}/${dmgs.length} verified**; ${dmgs.filter(({ result }) => result !== 'pass').length} unverified.`, '');
  if (captureError) output.push(`**Unverified:** ${captureError}`, '');
  if (failed.length > 0) {
    output.push('Failing cases:');
    for (const record of failed) output.push(`- \`${record.item.repo}\` (${record.item.target}): ${failureDetail(record)}`);
    output.push('');
  }
  if (unverified.length > 0) {
    output.push('Unverified cases (skipped, blocked, or missing test events):');
    for (const record of unverified) output.push(`- \`${record.item.repo}\` (${record.item.target}): ${record.result}`);
    output.push('');
  }
}
process.stdout.write(`${output.join('\n')}\n`);
if (testJSONPath && (unclassified > 0 || results.some(({ result }) => ['fail', 'skip', 'blocked', 'missing'].includes(result)))) {
  process.exitCode = 1;
}

function increment(counts, key, record) {
  if (!counts.has(key)) counts.set(key, []);
  counts.get(key).push(record);
}

function resolutionPath(item) {
  if (item.expectation?.outcome === 'unsupported' && item.expectation.default_outcome === 'refused') return 'expected refusal';
  if (item.expectation?.outcome === 'supported' && item.expectation.default_outcome === 'ambiguous') return 'assisted with --select';
  if (item.expectation?.outcome === 'supported' && item.expectation.default_outcome === 'selected' && item.expectation.asset === item.expectation.default_asset) return 'default resolution';
  return 'unclassified';
}

function caseResult(events, packageBlocked) {
  if (!events) return packageBlocked ? 'blocked' : 'missing';
  if (events.terminal) return events.terminal;
  return events.started ? 'blocked' : 'missing';
}

function parseGoTestJSON(text) {
  const tests = new Map();
  let packageBlocked = false;
  for (const [index, line] of text.split(/\r?\n/).entries()) {
    if (!line.trim()) continue;
    let event;
    try {
      event = JSON.parse(line);
    } catch (error) {
      throw new Error(`invalid go test JSON line ${index + 1}: ${error.message}`);
    }
    if (!event.Test && event.Action === 'build-fail') packageBlocked = true;
    if (typeof event.Test !== 'string' || !event.Test.startsWith('TestCompatibilityCorpus/')) continue;
    if (!tests.has(event.Test)) tests.set(event.Test, { started: false, terminal: '', output: [] });
    const record = tests.get(event.Test);
    if (event.Action === 'run') record.started = true;
    else if (['pass', 'fail', 'skip'].includes(event.Action)) record.terminal = event.Action;
    else if (event.Action === 'output' && typeof event.Output === 'string') record.output.push(event.Output.trim());
  }
  tests.packageBlocked = packageBlocked;
  return tests;
}

function renderTable(grouped) {
  return [...grouped].sort(([a], [b]) => a.localeCompare(b)).map(([key, records]) => {
    const counts = { pass: 0, fail: 0, skip: 0, blocked: 0, missing: 0 };
    for (const record of records) counts[record.result] += 1;
    const attempted = counts.pass + counts.fail + counts.skip + records.filter(({ events }) => events?.started && !events.terminal).length;
    return `| ${key} | ${counts.pass}/${attempted} | ${counts.fail} | ${counts.skip} | ${counts.blocked} | ${counts.missing} |`;
  });
}

function failureDetail(record) {
  const detail = record.events?.output.filter(Boolean).slice(-3).join(' ').replaceAll('|', '\\|');
  return detail || `test ${record.name} failed`;
}
