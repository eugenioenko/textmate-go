#!/usr/bin/env node
// Compares the current checkout with another textmate-go checkout using only
// the lightweight Go benchmark. Intended for stable, same-runner PR reporting.

import { execFileSync } from 'node:child_process';
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { formatReport } from './performance-report.mjs';

const root = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..');
const benchmarkDir = path.join(root, 'benchmarks/textmate');
const baseDir = path.resolve(process.env.BASE_DIR ?? '');
const count = Number(process.env.COUNT ?? 3);
const benchTime = process.env.BENCH_TIME ?? '500ms';

if (!process.env.BASE_DIR) throw new Error('BASE_DIR must name the base checkout');
if (!fs.existsSync(path.join(baseDir, 'go.mod'))) throw new Error(`${baseDir} is not a Go module`);
if (!Number.isInteger(count) || count < 1) throw new Error(`COUNT must be a positive integer, got ${count}`);

const manifest = JSON.parse(fs.readFileSync(path.join(root, 'benchmarks/corpus.json'), 'utf8'));
const cases = manifest.cases;
const names = cases.map((test) => test.name);
const escapedNames = names.map((name) => name.replace(/[.*+?^${}()|[\]\\]/g, '\\$&'));
const temporaryDir = fs.mkdtempSync(path.join(os.tmpdir(), 'textmate-go-pr-bench-'));
const headBinary = path.join(temporaryDir, 'head.test');
const baseBinary = path.join(temporaryDir, 'base.test');

function compile(binary, checkout) {
  const modfile = `${binary}.mod`;
  fs.writeFileSync(
    modfile,
    'module github.com/eugenioenko/textmate-go/benchmarks/textmate\n\ngo 1.25\n\n' +
      'require github.com/eugenioenko/textmate-go v0.0.0\n\n' +
      `replace github.com/eugenioenko/textmate-go => ${JSON.stringify(checkout)}\n`,
  );
  const options = {
    cwd: benchmarkDir,
    env: { ...process.env, CGO_ENABLED: '0', GOWORK: 'off' },
    stdio: ['ignore', 'inherit', 'inherit'],
  };
  // Let each checkout select its own dependencies: the head benchmark module's
  // indirect requirements would otherwise upgrade the base engine as well.
  execFileSync('go', ['mod', 'tidy', '-modfile', modfile], options);
  execFileSync('go', ['test', '-modfile', modfile, '-c', '-o', binary, '.'], options);
  return execFileSync(
    'go', ['list', '-modfile', modfile, '-m', '-f', '{{.Version}}', 'github.com/eugenioenko/regexp2/v2'],
    { ...options, encoding: 'utf8', stdio: ['ignore', 'pipe', 'inherit'] },
  ).trim();
}

function run(binary) {
  return execFileSync(
    binary,
    [
      '-test.run', '^$',
      '-test.bench', `^BenchmarkWarmLineByLine$/^(${escapedNames.join('|')})$`,
      '-test.benchmem',
      '-test.benchtime', benchTime,
      '-test.count', '1',
    ],
    { cwd: benchmarkDir, encoding: 'utf8', maxBuffer: 64 << 20 },
  );
}

function collect(output, results) {
  for (const line of output.split('\n')) {
    const name = names.find((candidate) => line.startsWith(`BenchmarkWarmLineByLine/${candidate}-`));
    if (!name) continue;
    const nsPerLine = Number(line.match(/([\d.]+) ns\/line/)?.[1]);
    const allocsPerOp = Number(line.match(/([\d.]+) allocs\/op/)?.[1]);
    if (!Number.isFinite(nsPerLine) || !Number.isFinite(allocsPerOp)) continue;
    if (!results[name] || nsPerLine < results[name].nsPerLine) {
      results[name] = { nsPerLine, allocsPerOp };
    }
  }
}

try {
  console.error('building PR and base benchmark binaries...');
  const headRegexpVersion = compile(headBinary, root);
  const baseRegexpVersion = compile(baseBinary, baseDir);

  const head = {};
  const base = {};
  for (let runIndex = 0; runIndex < count; runIndex++) {
    console.error(`benchmark pass ${runIndex + 1}/${count}...`);
    const order = runIndex % 2 === 0
      ? [[baseBinary, base], [headBinary, head]]
      : [[headBinary, head], [baseBinary, base]];
    for (const [binary, results] of order) collect(run(binary), results);
  }

  const results = {
    baseSHA: process.env.BASE_SHA,
    headSHA: process.env.HEAD_SHA,
    baseRegexpVersion, headRegexpVersion, count, benchTime,
    cases: cases.map(({ name, lines }) => ({ name, lines, before: base[name], after: head[name] })),
  };
  const report = formatReport(results);
  if (process.env.RESULTS_FILE) fs.writeFileSync(process.env.RESULTS_FILE, JSON.stringify(results));
  console.log(report);
  if (process.env.REPORT_FILE) fs.writeFileSync(process.env.REPORT_FILE, report);
  if (process.env.GITHUB_STEP_SUMMARY) fs.appendFileSync(process.env.GITHUB_STEP_SUMMARY, report);
} finally {
  fs.rmSync(temporaryDir, { recursive: true, force: true });
}
