import assert from 'node:assert/strict';
import { execFileSync } from 'node:child_process';
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import test from 'node:test';
import { marker } from './performance-report.mjs';
import { publish } from './upsert-performance-comment.mjs';

function zip(results, filename = 'performance.json') {
  const cwd = fs.mkdtempSync(path.join(os.tmpdir(), 'test-results-'));
  try {
    fs.writeFileSync(path.join(cwd, filename), JSON.stringify(results));
    return execFileSync('zip', ['-q', '-', filename], { cwd });
  } finally {
    fs.rmSync(cwd, { recursive: true, force: true });
  }
}

function fixture(owner = 'contributor') {
  const repository = 'maintainer/textmate-go';
  const headRepo = { full_name: `${owner}/textmate-go`, owner: { login: owner } };
  const head = { sha: 'a'.repeat(40), ref: 'fix/feature', repo: headRepo };
  const pr = { number: 7, state: 'open', base: { ref: 'main' }, head };
  const run = {
    id: 42, run_attempt: 2, event: 'pull_request', conclusion: 'failure',
    head_repository: headRepo, head_branch: head.ref, head_sha: head.sha, pull_requests: [],
  };
  const results = {
    headSHA: head.sha, baseSHA: 'b'.repeat(40), count: 3, benchTime: '500ms',
    baseRegexpVersion: 'v2.8.4', headRegexpVersion: 'v2.8.4',
    cases: [{
      name: 'Go_2000', lines: 2000,
      before: { nsPerLine: 1000, allocsPerOp: 2000 }, after: { nsPerLine: 900, allocsPerOp: 2000 },
    }],
  };
  const state = {
    pr, run, results, prs: [pr], latest: pr, attempt: 2, writes: [],
    artifacts: [{ id: 8, name: 'performance-2', size_in_bytes: 500, expired: false }],
    comments: [{ id: 1, user: { login: 'contributor' }, body: marker }],
    prepare: () => publish(repository, { action: 'requested', workflow_run: { ...run, head_sha: pr.head.sha, conclusion: null } }, api),
    finish: () => publish(repository, { action: 'completed', workflow_run: run }, api),
  };

  function api(route, { method, body } = {}) {
    const prefix = `repos/${repository}/`;
    assert.ok(route.startsWith(prefix));
    const endpoint = route.slice(prefix.length);
    if (method) {
      state.writes.push({ method, endpoint, body });
      if (method === 'POST') state.comments.push({ id: 9, user: { login: 'github-actions[bot]' }, body });
      else state.comments.find((item) => endpoint === `issues/comments/${item.id}`).body = body;
      return;
    }
    switch (endpoint) {
      case `pulls?state=open&head=${owner}%3Afix%2Ffeature&per_page=100`: return [state.prs];
      case 'pulls/7': return state.latest;
      case 'issues/7/comments?per_page=100': return [[], state.comments];
      case 'actions/runs/42': return { run_attempt: state.attempt };
      case 'actions/runs/42/artifacts?per_page=100': return [{ artifacts: state.artifacts }];
      case 'actions/artifacts/8/zip': return state.archive ?? zip(results);
      default: assert.fail(endpoint);
    }
  }
  return state;
}

test('a fork PR reserves one bot comment, updates it even if another job fails, and resets on push', () => {
  const f = fixture();
  f.prepare();
  f.finish();
  f.prepare();
  assert.equal(f.writes.length, 2, 'a late placeholder must not overwrite results');
  const [pending, report] = f.writes;
  assert.equal(pending.method, 'POST');
  assert.equal(pending.endpoint, 'issues/7/comments');
  assert.match(pending.body, /Waiting for benchmark results/);
  assert.equal(report.method, 'PATCH');
  assert.equal(report.endpoint, 'issues/comments/9');
  assert.match(report.body, /Go_2000 \| 1.0 \| 0.9 \| -10.0%/);
  assert.match(report.body, /actions\/runs\/42/);
  f.pr.head.sha = 'c'.repeat(40);
  f.prepare();
  assert.equal(f.writes[2].endpoint, 'issues/comments/9');
  assert.match(f.writes[2].body, /Waiting .*cccccccccccc/);
  f.finish();
  assert.equal(f.writes.length, 3, 'stale run after a push');
});

test('a run awaiting approval reserves the comment until the approved attempt completes', () => {
  const f = fixture();
  f.run.conclusion = 'action_required';
  f.finish();
  assert.match(f.writes[0].body, /Waiting for benchmark results/);
  f.run.conclusion = 'success';
  f.run.run_attempt = ++f.attempt;
  f.artifacts[0].name = 'performance-3';
  f.finish();
  assert.equal(f.writes[1].endpoint, 'issues/comments/9');
  assert.match(f.writes[1].body, /Geometric-mean time change/);
});

test('same-repository runs can post results before the placeholder', () => {
  const f = fixture('maintainer');
  f.run.pull_requests = [{ number: 7 }];
  f.run.conclusion = 'success';
  f.finish();
  assert.equal(f.writes[0].method, 'POST');
  assert.match(f.writes[0].body, /Geometric-mean time change/);
  f.artifacts = [];
  f.finish();
  assert.equal(f.writes.length, 1, 'a partial rerun must leave the previous report intact');
});

test('skip stale, ambiguous, and unrelated runs', () => {
  for (const change of [
    (f) => { f.prs.push({ ...f.pr, number: 8 }); },
    (f) => { f.run.head_repository = { ...f.run.head_repository, full_name: 'other/repo' }; },
    (f) => { f.run.pull_requests = [{ number: 8 }]; },
    (f) => { f.run.event = 'push'; },
    (f) => { f.attempt++; },
    (f) => { f.latest = { ...f.pr, state: 'closed' }; },
    (f) => { f.latest = { ...f.pr, head: { ...f.pr.head, sha: 'c'.repeat(40) } }; },
  ]) {
    const f = fixture();
    change(f);
    f.finish();
    assert.deepEqual(f.writes, [], String(change));
  }
});

test('missing or untrusted results replace the pending message with a CI link', () => {
  for (const change of [
    (f) => { f.artifacts[0].expired = true; },
    (f) => { f.artifacts[0].name = 'performance-1'; },
    (f) => { f.artifacts[0].size_in_bytes = 100000; },
    (f) => { f.archive = Buffer.from('invalid archive'); },
    (f) => { f.archive = zip(f.results, 'wrong.json'); },
    (f) => { f.results.extra = 'x'.repeat(100000); },
    (f) => { f.results.cases[0].name = '[link](https://example.org)'; },
    (f) => { f.results.headSHA = 'd'.repeat(40); },
  ]) {
    const f = fixture();
    f.prepare();
    change(f);
    f.finish();
    assert.equal(f.writes[1].method, 'PATCH');
    assert.match(f.writes[1].body, /without a usable benchmark report.*actions\/runs\/42/);
    assert.doesNotMatch(f.writes[1].body, /example.org/);
  }
});
