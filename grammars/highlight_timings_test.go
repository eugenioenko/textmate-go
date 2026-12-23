package grammars

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	textmate "github.com/eugenioenko/textmate-go"
	"github.com/eugenioenko/textmate-go/oniguruma"
)

// TestHighlightTimings is an opt-in report generator, not a performance assertion.
// Run alone: resetting the package cache requires exclusive access.
func TestHighlightTimings(t *testing.T) {
	output := os.Getenv("TEXTMATE_TIMINGS_OUTPUT")
	if output == "" {
		t.Skip("set TEXTMATE_TIMINGS_OUTPUT to generate the timing table")
	}
	upstream := os.Getenv("TM_GRAMMARS_DIR")
	if upstream == "" {
		upstream = "../../tm-grammars/packages/tm-grammars"
	}
	upstream, err := filepath.Abs(upstream)
	if err != nil {
		t.Fatal(err)
	}
	revision, err := exec.Command("git", "-C", upstream, "rev-parse", "HEAD").Output()
	if err != nil || strings.TrimSpace(string(revision)) != SourceRevision {
		t.Fatalf("TM_GRAMMARS_DIR must point to tm-grammars at %s: %v", SourceRevision, err)
	}
	data, err := os.ReadFile("../conformance/corpus/manifest.json")
	if err != nil {
		t.Fatal(err)
	}
	var manifest corpusManifest
	if err := json.Unmarshal(data, &manifest); err != nil {
		t.Fatal(err)
	}
	fixtures := map[string]string{}
	for _, f := range manifest.Files {
		if fixtures[f.Grammar] != "" {
			continue
		}
		path := filepath.Join("../conformance/corpus", f.File)
		if f.Source == "tm-grammars" {
			path = filepath.Join(upstream, "../..", f.File)
		}
		fixtures[f.Grammar] = path
	}
	// Support grammars share the corresponding language fixture.
	fixtures["html-derivative"] = fixtures["html"]
	fixtures["php-source"] = filepath.Join(upstream, "../../samples/php.sample")
	const linesCount, runs = 1000, 5
	var table, sources strings.Builder
	fmt.Fprintln(&table, "| Language | Initial grammar load (ms) | First highlight (ms) | Repeat highlight (ms) |")
	fmt.Fprintln(&table, "|---|---:|---:|---:|")
	fmt.Fprintln(&sources, "<details><summary>Input fixtures and sizes</summary>\n\n| Language | Fixture | Bytes |\n|---|---|---:|")
	var notes []string
	for _, info := range Infos() {
		path := fixtures[info.ID]
		if path == "" {
			t.Fatalf("no fixture for %s", info.ID)
		}
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		source := strings.ReplaceAll(string(data), "\r\n", "\n")
		if info.ID == "php-source" {
			source = strings.ReplaceAll(strings.ReplaceAll(source, "<?php", ""), "?>", "")
		}
		seed := strings.Split(strings.TrimSuffix(source, "\n"), "\n")
		lines := make([]string, linesCount)
		bytes := 0
		for i := range lines {
			lines[i] = seed[i%len(seed)]
			bytes += len(lines[i]) + 1
		}
		var loads, firsts, repeats []time.Duration
		unsupported := false
		for range runs {
			grammarCache = sync.Map{}
			runtime.GC()
			start := time.Now()
			registry := textmate.NewRegistry(textmate.RegistryOptions{LoadGrammar: Load, HasGrammar: Has})
			grammar, err := registry.LoadGrammar(info.ScopeName)
			loads = append(loads, time.Since(start))
			if err != nil {
				t.Fatal(err)
			}
			consume := func() time.Duration {
				start := time.Now()
				var state *textmate.StateStack
				for _, line := range lines {
					result := grammar.TokenizeLine(line, state)
					if result.Stopped {
						t.Fatalf("%s: tokenization stopped", info.ID)
					}
					state = result.RuleStack
				}
				elapsed := time.Since(start)
				runtime.KeepAlive(state)
				return elapsed
			}
			firsts = append(firsts, consume())
			repeats = append(repeats, consume())
			for _, diagnostic := range grammar.Diagnostics() {
				if diagnostic.Kind == oniguruma.DiagnosticUnsupportedSyntax {
					unsupported = true
					continue
				}
				t.Fatalf("%s: %s: %s", info.ID, diagnostic.Kind, diagnostic.Message)
			}
			registry.Dispose()
		}
		median := func(values []time.Duration) float64 {
			slices.Sort(values)
			return float64(values[len(values)/2]) / float64(time.Millisecond)
		}
		fmt.Fprintf(&table, "| %s | %.3f | %.3f | %.3f |\n", info.ID, median(loads), median(firsts), median(repeats))
		fmt.Fprintf(&sources, "| %s | `%s` | %d |\n", info.ID, path, bytes)
		if unsupported {
			notes = append(notes, info.ID)
		}
		t.Logf("measured %s", info.ID)
	}
	fmt.Fprintln(&sources, "\n</details>")
	var report strings.Builder
	fmt.Fprint(&report, "Measures the user-visible cost of highlighting all embedded grammars: initial loading, first highlighting, and highlighting the same text again. Adds an opt-in, reproducible report generator; production code is unchanged.\n\n")
	fmt.Fprintf(&report, "Each value is the median of %d runs, in milliseconds. Every input has exactly %d lines, made by cycling a language-specific conformance fixture and truncating at the line limit. This is a synthetic comparison, not an average real-world file or a ranking of language implementations. Line lengths and syntax complexity differ.\n\n", runs, linesCount)
	fmt.Fprint(&report, "Initial load uses a fresh registry and empty embedded-grammar cache, with lazy includes enabled. First highlight includes deferred grammar loading and regex compilation. Repeat highlight immediately retokenizes the whole document with the same grammar, resetting document state but retaining grammar/regex caches. Each pass carries state between lines. Initial load plus first highlight approximates the initial wait; medians are calculated separately. File reading, input preparation, explicit GC between runs, and Go compilation are outside the timers. Rendering and incremental edits are not measured.\n\n")
	cpu, _ := os.ReadFile("/proc/cpuinfo")
	model := "unknown CPU"
	for _, line := range strings.Split(string(cpu), "\n") {
		if strings.HasPrefix(line, "model name") {
			_, model, _ = strings.Cut(line, ": ")
			break
		}
	}
	fmt.Fprintf(&report, "Environment: %s; %s/%s; %s; GOMAXPROCS=%d. Date: %s.\n\n", runtime.Version(), runtime.GOOS, runtime.GOARCH, model, runtime.GOMAXPROCS(0), time.Now().UTC().Format("2006-01-02"))
	report.WriteString(table.String())
	if len(notes) > 0 {
		fmt.Fprintf(&report, "\nExisting unsupported-regex diagnostics were observed for: %s. These use the engine's fallback behavior; timings are not a correctness certification. Compilation failures, match errors, timeouts, and stopped passes fail the run.\n", strings.Join(notes, ", "))
	}
	report.WriteString("\n" + sources.String())
	fmt.Fprintln(&report, "\nValidation/reproduction (from repository root, with the pinned sibling tm-grammars checkout):\n\n```sh\nTEXTMATE_TIMINGS_OUTPUT=/tmp/highlight-timings.md go test ./grammars -run '^TestHighlightTimings$' -count=1 -timeout=30m -v\n```\n\nSee benchmarks/README.md for fixture requirements and interpretation.")
	if err := os.WriteFile(output, []byte(report.String()), 0644); err != nil {
		t.Fatal(err)
	}
}
