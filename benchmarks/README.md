# Engine comparison benchmarks

`make bench-compare` measures textmate-go against Chroma and vscode-textmate
on the same corpus and prints one table:

```
| Case | textmate-go | allocs/line | vscode-textmate | chroma | vs JS | vs chroma |
| --- | ---: | ---: | ---: | ---: | ---: | ---: |
| Go_2000 | 9.0 | 31.3 | 13.4 | 19.9 | 0.67x | 0.45x |
```

Times are microseconds per line, the fastest of `COUNT` runs. Ratios are
textmate-go's time over the other engine's, so values below 1 mean
textmate-go is faster.

## Setup

- Go 1.25 and Node 20 or later.
- The tagged `github.com/eugenioenko/regexp2/v2` fork is downloaded normally
  by the Go toolchain; no sibling checkout or `replace` directive is needed.
- vscode-oniguruma, installed by the conformance harness:
  `cd conformance && pnpm install`.
- A compiled [vscode-textmate](https://github.com/microsoft/vscode-textmate)
  checkout next to this repository (the same one the conformance harness uses):

  ```sh
  git clone https://github.com/microsoft/vscode-textmate ../vscode-textmate
  (cd ../vscode-textmate && npm ci && npm run compile)
  ```

## Running

```sh
make bench-compare
make bench-compare-extended
```

The default command runs the 14-case `core` group. The extended command runs
the complete 24-case corpus: core plus C#, PHP, SQL, YAML, Haskell, Vue, and
four wide TypeScript declaration cases. One of them ends in a function-typed
field, which keeps '=' and '=>' on the line.

| Variable | Default | Meaning |
| --- | --- | --- |
| `COUNT` | `5` | Runs per engine and case; the fastest is reported. |
| `BENCH_TIME` | `1s` | Minimum duration of each run (`500ms`, `2s`, ...). |
| `FILTER` | all | Regular expression over case names, e.g. `FILTER='TSX\|CPP'`. |
| `GROUP` | `core` | `core`, `extended`, or `all`; the extended Make target sets `all`. |
| `SKIP_JS` | unset | `1` skips vscode-textmate when it is not set up. |
| `VSCODE_TEXTMATE_DIR` | `../vscode-textmate` | vscode-textmate checkout. |

```sh
FILTER='TSX|HTML' COUNT=3 make bench-compare
GROUP=extended make bench-compare
SKIP_JS=1 make bench-compare
```

## What is measured

All three engines tokenize each case line by line after five untimed warm-up
passes, loading the same embedded grammars from `grammars/data`.
textmate-go and vscode-textmate carry their rule stack between lines. Chroma
tokenizes each line plus a newline from its root state, which mirrors ttt's
lexical hot path but is not multiline-correct, so its column is a throughput
reference rather than an equivalent result.

vscode-textmate runs the same algorithm over Oniguruma compiled to
WebAssembly, so the `vs JS` column is the meaningful target for the port.

## Corpus

[`corpus.json`](corpus.json) lists every case: its group, fixture, the file name
used to select a Chroma lexer, the TextMate scope, and how many lines the fixture
is repeated to. The Go side and the JavaScript side both read it;
`TestCorpusManifest` in `chroma/` checks that each scope matches textmate-go's
filename table and that Chroma has a lexer for it.

TSX, HTML, Go, and Markdown reuse the conformance corpus so their numbers stay
comparable with [`docs/performance-baseline.md`](../docs/performance-baseline.md).
The other languages use the realistic fixtures in [`corpus/`](corpus/).

`TypeScriptWide_10Fields`, `TypeScriptWide_30Fields`, and
`TypeScriptWide_60Fields` each contain one complete declaration on a single
line, with nested fields modeled on issue #17. They expose the cost of
increasing line width without averaging it across thousands of short lines.

To add a language, drop a fixture in `corpus/`, add an entry to `corpus.json`,
and run `go test ./...` in `chroma/`.

## Pull-request comparison

On pull requests, CI checks out the exact base and head commits and benchmarks
all 24 cases with the lightweight harness in [`textmate/`](textmate/). It runs
only textmate-go, alternating base and head on the same runner; Chroma,
vscode-textmate, Node tokenization, and Oniguruma are not part of this job.
Both binaries use the same benchmark source and corpus, with dependencies
resolved separately from each checkout's `go.mod`.

The workflow writes the full table to the job summary and to one persistent PR
comment. Later pushes update that comment instead of adding another. Benchmark
or corpus errors fail the job, but timing changes are informational because
shared-runner timing is noisy. GitHub gives fork-originated PRs a read-only
token, so those runs keep the report in the job summary without attempting a
comment. To reproduce the comparison locally:

```sh
BASE_DIR=/path/to/base-checkout node benchmarks/compare-go-refs.mjs
```

## Noise

Laptops with boost clocks throttle after a compile, and the first cases in a
run can come out two to three times slower than steady state. The script builds
the Go benchmark binary before timing anything, and reports the fastest run,
but re-run a case with `FILTER` before trusting an outlier.

## Go-only benchmarks

The Go harness in [`chroma/`](chroma/) can also be run directly. It keeps
Chroma, pinned to ttt's v2.24.1, out of textmate-go's production dependency
graph and has two benchmarks:

- `BenchmarkWarmLineByLine`: the comparison above.
- `BenchmarkWarmWholeDocument`: each engine in its correctness-preserving
  mode. TextMate carries state between lines; Chroma lexes the whole document.

```sh
cd benchmarks/chroma
go test -run '^$' -bench '^BenchmarkWarm' -benchmem -count=5
```

## All-language highlight timings

Generate a Markdown table with three user-visible timings for every embedded
language (including support grammars):

```sh
TEXTMATE_TIMINGS_OUTPUT=/tmp/highlight-timings.md \
  go test ./grammars -run '^TestHighlightTimings$' -count=1 -timeout=30m -v
```

Run from the repository root. This requires the `tm-grammars` checkout pinned by
`grammars.SourceRevision`, at `../tm-grammars`, for upstream conformance fixtures.
Alternatively set `TM_GRAMMARS_DIR` to the **absolute** path of its
`packages/tm-grammars` directory. The generator verifies the checkout revision.
Run the test alone: it resets the package grammar cache between measurements.
Normal test runs skip it.

The columns are median milliseconds over five fresh runs:

- **Initial grammar load:** create a registry and load the root grammar with an
  empty embedded-grammar cache and lazy external includes enabled.
- **First highlight:** tokenize 1,000 lines, including any deferred grammar
  loading and regex compilation triggered by that text.
- **Repeat highlight:** immediately tokenize the same 1,000 lines again, with
  document state reset and grammar/regex caches retained.

Each document cycles the first available conformance fixture for its language,
then truncates to exactly 1,000 lines. HTML derivative uses the HTML fixture;
PHP source uses the upstream PHP sample with PHP boundary tags removed. State
is carried across every line, including repeated fixture boundaries. These are
synthetic inputs, not representative average files: repetition can affect
syntax state and cache reuse, and equal line counts do not imply equal byte
counts or complexity. The report includes fixture paths and expanded byte sizes
in a collapsed appendix. Source-file size principally affects highlighting;
syntax encountered also determines deferred setup costs.

Input preparation, file reads, explicit GC before each fresh run, and Go build
time are excluded. Rendering and incremental editing are not measured. Natural
GC during the timed work is included. Stopped tokenization, regex compilation
failures, matching errors, and timeouts fail the run; existing unsupported-regex
fallbacks are disclosed in the report. Use the same machine and fixtures when
comparing revisions, and avoid other CPU-intensive work during measurement.
