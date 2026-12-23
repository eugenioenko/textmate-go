#!/usr/bin/env node

import { execFileSync } from 'node:child_process';
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { formatReport, marker } from './performance-report.mjs';

const maxBytes = 64 * 1024;

function github(route, options = {}) {
  const args = ['api', route];
  if (options.paginate) args.push('--paginate', '--slurp');
  if (options.method) args.push('--method', options.method, '--input', '-');
  const data = execFileSync('gh', args, {
    input: options.body && JSON.stringify({ body: options.body }),
    maxBuffer: options.archive ? maxBytes : 16 << 20,
  });
  return options.archive ? data : JSON.parse(data);
}

function validMeasurement(value) {
  return Number.isFinite(value?.nsPerLine) && value.nsPerLine > 0 &&
    Number.isFinite(value.allocsPerOp) && value.allocsPerOp >= 0;
}

function readResults(archive) {
  // Stream only the expected file to stdout. Never extract PR files into the trusted workspace.
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), 'performance-'));
  try {
    const file = path.join(dir, 'results.zip');
    fs.writeFileSync(file, archive);
    return JSON.parse(execFileSync('unzip', ['-p', file, 'performance.json'], {
      maxBuffer: maxBytes, stdio: ['ignore', 'pipe', 'ignore'],
    }));
  } finally {
    fs.rmSync(dir, { recursive: true, force: true });
  }
}

function validCase(test) {
  return typeof test?.name === 'string' && /^[A-Za-z0-9_-]{1,100}$/.test(test.name) &&
    Number.isSafeInteger(test.lines) && test.lines > 0 && validMeasurement(test.after) &&
    (test.before === undefined || validMeasurement(test.before));
}

function renderResults(data, sha) {
  const version = (v) => typeof v === 'string' && /^v[0-9A-Za-z.+-]{1,100}$/.test(v);
  if (data.headSHA !== sha || typeof data.baseSHA !== 'string' || !/^[0-9a-f]{40}$/.test(data.baseSHA) ||
      !version(data.baseRegexpVersion) || !version(data.headRegexpVersion) ||
      !Number.isSafeInteger(data.count) || data.count < 1 ||
      typeof data.benchTime !== 'string' || !/^\d+(?:ms|s|x)$/.test(data.benchTime) ||
      !Array.isArray(data.cases) || !data.cases.every(validCase)) {
    throw new Error('Invalid performance results');
  }
  const report = formatReport(data);
  if (report.length > 60000) throw new Error('Performance report too long');
  return report;
}

function readReport(api, repo, run) {
  const pages = api(`${repo}/actions/runs/${run.id}/artifacts?per_page=100`, { paginate: true });
  const matches = pages.flatMap((page) => page.artifacts)
    .filter((item) => item.name === `performance-${run.run_attempt}` && !item.expired);
  if (matches.length !== 1 || matches[0].size_in_bytes > maxBytes) return null;
  const archive = api(`${repo}/actions/artifacts/${matches[0].id}/zip`, { archive: true });
  try {
    return renderResults(readResults(archive), run.head_sha);
  } catch {
    console.warn('Ignoring invalid performance artifact.');
    return null;
  }
}

function matchingPR(api, repo, run) {
  const owner = run.head_repository?.owner?.login;
  if (!owner || run.event !== 'pull_request' || run.conclusion === 'action_required') return;

  // Fork runs can have an empty pull_requests array. Resolve the destination solely from GitHub.
  const query = new URLSearchParams({ state: 'open', head: `${owner}:${run.head_branch}`, per_page: 100 });
  const prs = api(`${repo}/pulls?${query}`, { paginate: true }).flat().filter((pr) =>
    pr.state === 'open' && pr.head.sha === run.head_sha && pr.head.ref === run.head_branch &&
    pr.head.repo?.full_name === run.head_repository.full_name &&
    (!run.pull_requests?.length || run.pull_requests.some((item) => item.number === pr.number)));
  if (prs.length === 1) return prs[0];
}

export function publish(repository, event, api = github) {
  const repo = `repos/${repository}`;
  const run = event.workflow_run;
  const pr = run ? matchingPR(api, repo, run) : event.pull_request;
  if (!pr) return;

  const { number, head } = pr;
  const endpoint = `${repo}/issues/${number}/comments`;
  const existing = api(`${endpoint}?per_page=100`, { paginate: true }).flat().find((comment) =>
    comment.user?.login === 'github-actions[bot]' && comment.body?.startsWith(marker));

  const sha = head.sha.slice(0, 12);
  const pending = `<!-- pending:${head.sha} -->`;
  const complete = `<!-- complete:${head.sha} -->`;
  const title = `${marker}\n## TextMate Go performance\n\n`;
  let body;
  if (!run) {
    if (existing?.body.includes(complete)) return;
    const checks = `https://github.com/${repository}/pull/${number}/checks`;
    body = title + `Waiting for benchmark results for \`${sha}\`. [View CI checks](${checks})\n${pending}`;
  } else {
    const report = readReport(api, repo, run);
    // Re-running only failed jobs may leave a successful earlier benchmark untouched.
    if (!report && !existing?.body.includes(pending)) return;
    const link = `[CI run](https://github.com/${repository}/actions/runs/${run.id})`;
    body = report
      ? `${report}\n_Results generated by PR code at \`${sha}\`. ${link}._`
      : title + `CI finished without a usable benchmark report for \`${sha}\`. ${link}`;
    body += `\n${complete}`;
    if (api(`${repo}/actions/runs/${run.id}`).run_attempt !== run.run_attempt) return;
  }

  const latest = api(`${repo}/pulls/${number}`);
  if (latest.state !== 'open' || latest.head.sha !== head.sha || latest.head.ref !== head.ref ||
      latest.head.repo?.full_name !== head.repo?.full_name || latest.base.ref !== pr.base.ref) return;
  if (existing) api(`${repo}/issues/comments/${existing.id}`, { method: 'PATCH', body });
  else api(endpoint, { method: 'POST', body });
}

if (process.argv[1] === fileURLToPath(import.meta.url)) {
  publish(process.env.GITHUB_REPOSITORY, JSON.parse(fs.readFileSync(process.env.GITHUB_EVENT_PATH, 'utf8')));
}
