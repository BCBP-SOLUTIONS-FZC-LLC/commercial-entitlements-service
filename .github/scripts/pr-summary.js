// Posts or updates a single PR comment summarising CI job results.
// Invoked by ci.yml via actions/github-script script-path (keeps JS out of YAML).
const needs = JSON.parse(process.env.NEEDS_JSON || '{}');

function icon(r) {
  if (r === 'success') return '✅';
  if (r === 'skipped') return '⏭️';
  if (r === 'cancelled') return '🚫';
  return '❌';
}

const coveragePct = needs['validate-test']?.outputs?.pct;

const rows = [
  ['Tests & race detector', 'validate-test'],
  ['Image build + Dockerfile lint', 'build-image'],
  ['Coverage ≥ 95%',         'validate-test'],
  ['Trivy CVE scan',         'trivy'],
  ['Smoke tests',            'smoke'],
  ['Code quality',           'validate-quality'],
];

const table = rows
  .map(function (row) {
    const label = row[0];
    const key   = row[1];
    const r     = needs[key]?.result || 'skipped';
    const value = (label === 'Coverage ≥ 95%' && coveragePct)
      ? parseFloat(coveragePct).toFixed(1) + '%'
      : '`' + r + '`';
    return '| ' + icon(r) + ' | ' + label + ' | ' + value + ' |';
  })
  .join('\n');

const allPassed = rows.every(function (row) {
  return needs[row[1]]?.result === 'success';
});
const headline = allPassed
  ? '✅ All checks passed — ready to merge'
  : '❌ Some checks failed';

const marker = '<!-- ci-pr-summary -->';
const body = [
  marker,
  '## ' + headline,
  '',
  '| | Check | Result |',
  '|---|---|---|',
  table,
  '',
  '📦 Image cached for `linux/amd64` · merges to `main` are signed with Cosign',
  '🔍 [Security tab](https://github.com/' +
    context.repo.owner +
    '/' +
    context.repo.repo +
    '/security)',
].join('\n');

// On pull_request events context.issue.number is the PR number directly.
// On workflow_dispatch there is no issue context — look up the open PR for
// the current branch so the summary is posted even when CI is triggered manually.
let prNumber = context.issue.number;
if (!prNumber) {
  const { data: prs } = await github.rest.pulls.list({
    ...context.repo,
    state: 'open',
    head: context.repo.owner + ':' + context.ref.replace('refs/heads/', ''),
  });
  if (prs.length === 0) {
    core.info('No open PR found for branch ' + context.ref + ' — skipping summary comment');
    return;
  }
  prNumber = prs[0].number;
}

const { data: comments } = await github.rest.issues.listComments({
  ...context.repo,
  issue_number: prNumber,
});
const existing = comments.find(function (c) {
  return c.body?.startsWith(marker);
});

if (existing) {
  await github.rest.issues.updateComment({
    ...context.repo,
    comment_id: existing.id,
    body,
  });
} else {
  await github.rest.issues.createComment({
    ...context.repo,
    issue_number: prNumber,
    body,
  });
}
