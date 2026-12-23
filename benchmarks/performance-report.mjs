export const marker = '<!-- textmate-go-performance -->';

const short = (value, fallback) => value ? value.slice(0, 12) : fallback;
const percent = (next, previous) => {
  if (!Number.isFinite(next) || !Number.isFinite(previous) || previous === 0) return 'n/a';
  const change = ((next / previous) - 1) * 100;
  if (Math.abs(change) < 0.05) return '0.0%';
  return `${change >= 0 ? '+' : ''}${change.toFixed(1)}%`;
};

export function formatReport({ baseSHA, headSHA, baseRegexpVersion, headRegexpVersion, count, benchTime, cases }) {
  for (const test of cases) {
    if (!test.after) throw new Error(`missing benchmark result for ${test.name}`);
  }
  // The base skips a case whose grammar it does not embed yet.
  const compared = cases.filter((test) => test.before);
  const added = cases.filter((test) => !test.before);
  if (compared.length === 0) throw new Error('the base produced no benchmark results');

  const baseLabel = short(baseSHA, 'base');
  const headLabel = short(headSHA, 'PR');
  const ratios = compared.map((test) => test.after.nsPerLine / test.before.nsPerLine);
  const geometricChange = (Math.exp(ratios.reduce((sum, ratio) => sum + Math.log(ratio), 0) / ratios.length) - 1) * 100;
  const scope = added.length === 0
    ? `All ${cases.length} core + extended cases`
    : `${compared.length} of ${cases.length} core + extended cases (${added.map((test) => test.name).join(', ')}: no grammar in the base)`;
  const lines = [
    marker,
    '## TextMate Go performance',
    '',
    `${scope}, comparing \`${baseLabel}\` with \`${headLabel}\` on the same runner. ` +
      `Values are the fastest of ${count} alternating passes at ${benchTime} per case.`,
    '',
    `Geometric-mean time change: **${geometricChange >= 0 ? '+' : ''}${geometricChange.toFixed(1)}%**.`,
    '',
    `regexp2 dependency: base \`${baseRegexpVersion}\`; PR \`${headRegexpVersion}\`.`,
    '',
    '| Case | Base us/line | PR us/line | Time change | Base allocs/line | PR allocs/line | Allocation change |',
    '| --- | ---: | ---: | ---: | ---: | ---: | ---: |',
  ];
  for (const { name, lines: lineCount, before, after } of cases) {
    const headAllocs = after.allocsPerOp / lineCount;
    if (!before) {
      lines.push(
        `| ${name} | — | ${(after.nsPerLine / 1000).toFixed(1)} | new | — | ${headAllocs.toFixed(1)} | new |`,
      );
      continue;
    }
    const baseAllocs = before.allocsPerOp / lineCount;
    lines.push(
      `| ${name} | ${(before.nsPerLine / 1000).toFixed(1)} | ${(after.nsPerLine / 1000).toFixed(1)} | ` +
      `${percent(after.nsPerLine, before.nsPerLine)} | ${baseAllocs.toFixed(1)} | ${headAllocs.toFixed(1)} | ` +
      `${percent(headAllocs, baseAllocs)} |`,
    );
  }
  lines.push('', '_Timing changes are informational because shared CI runners are noisy; a benchmark error still fails the job._', '');
  return lines.join('\n');
}
