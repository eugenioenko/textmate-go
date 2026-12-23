package oniguruma

import (
	"slices"
	"strings"
	"testing"
)

func TestResolvableNamedSubroutineExpands(t *testing.T) {
	scanner := NewScanner([]string{`(?<name>[a-z]+):\g<name>`})
	if diagnostics := scanner.Diagnostics(); len(diagnostics) != 0 {
		t.Fatalf("unexpected diagnostics: %+v", diagnostics)
	}
	match := scanner.FindNextMatch(NewString("left:right"), 0, FindOptionNone)
	if match == nil || match.Captures[0] != (Capture{Start: 0, End: 10}) {
		t.Fatalf("match = %+v, want [0,10)", match)
	}
}

func TestRecursiveSubroutinePreservesCaptureNumbers(t *testing.T) {
	const thriftField = `(?x)
		(?<ft>
			map\s*<\s*\g<ft>\s*,\s*\g<ft>\s*> |
			set\s*<\s*\g<ft>\s*> |
			list\s*<\s*\g<ft>\s*>\s*(cpp_type(?!\S))? |
			[a-zA-Z_][\w.]*
		)[ \t]*
		(?:([a-zA-Z_][\w.]*)[ \t]*)?`

	scanner := NewScanner([]string{thriftField})
	if diagnostics := scanner.Diagnostics(); len(diagnostics) != 0 {
		t.Fatalf("unexpected diagnostics: %+v", diagnostics)
	}
	match := scanner.FindNextMatch(NewString("map<string,list<set<i32>>> message"), 0, FindOptionNone)
	if match == nil {
		t.Fatal("nested Thrift field type should match")
	}
	want := []Capture{
		{Start: 0, End: 34},
		{Start: 0, End: 26},
		{Start: -1, End: -1},
		{Start: 27, End: 34},
	}
	if !slices.Equal(match.Captures, want) {
		t.Fatalf("captures = %+v, want %+v", match.Captures, want)
	}
}

func TestRecursiveSubroutineExpandsToBoundedDepth(t *testing.T) {
	tests := []struct {
		name    string
		pattern string
	}{
		{name: "named", pattern: `\A(?<b>\[(?:[^\[\]]|\g<b>)*\])\z`},
		{name: "quoted name", pattern: `\A(?'b'\[(?:[^\[\]]|\g'b')*\])\z`},
		{name: "numbered", pattern: `\A(\[(?:[^\[\]]|\g<1>)*\])\z`},
		{name: "relative", pattern: `\A(\[(?:[^\[\]]|\g<-1>)*\])\z`},
		{name: "forward", pattern: `\A\g<+1>\z(\[(?:[^\[\]]|\g<1>)*\]){0}`},
		{name: "mutual", pattern: `\A(?<list>\[\g<item>*\])\z(?<item>[^\[\]]|\g<list>){0}`},
	}
	nested := func(depth int) string {
		return strings.Repeat("[a", depth) + strings.Repeat("b]", depth)
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			scanner := NewScanner([]string{test.pattern})
			if diagnostics := scanner.Diagnostics(); len(diagnostics) != 0 {
				t.Fatalf("unexpected diagnostics: %+v", diagnostics)
			}
			for depth := 1; depth <= maxSubroutineDepth; depth++ {
				input := nested(depth)
				match := scanner.FindNextMatch(NewString(input), 0, FindOptionNone)
				if match == nil || match.Captures[0] != (Capture{Start: 0, End: len(input)}) {
					t.Fatalf("depth %d: match = %+v, want all of %q", depth, match, input)
				}
			}
			input := nested(maxSubroutineDepth + 2)
			match := scanner.FindNextMatch(NewString(input), 0, FindOptionNone)
			if match != nil && match.Captures[0].Start == 0 {
				t.Fatalf("match = %+v, want nesting beyond the bound left unmatched", match)
			}
		})
	}
}

func TestSubroutineCopiesDoNotCapture(t *testing.T) {
	tests := []struct {
		name    string
		pattern string
		input   string
		want    []Capture
	}{
		{
			name:    "call",
			pattern: `(?<pair>(\w)=(\w)),\g<pair>(;)`,
			input:   "a=b,c=d;",
			want:    []Capture{{Start: 0, End: 8}, {Start: 0, End: 3}, {Start: 0, End: 1}, {Start: 2, End: 3}, {Start: 7, End: 8}},
		},
		{
			name:    "numbered call with quantifier",
			pattern: `u\{(?:(?:10)?([0-9a-f]){1,4}|0?\g<1>{1,5})\}(!)`,
			input:   `u{0fffff}!`,
			want:    []Capture{{Start: 0, End: 10}, {Start: -1, End: -1}, {Start: 9, End: 10}},
		},
		{
			name:    "zero-count definition",
			pattern: `(?<pair-def>(\w)=(\w)){0}(<)\g<pair-def>(>)`,
			input:   "<a=b>",
			want:    []Capture{{Start: 0, End: 5}, {Start: -1, End: -1}, {Start: -1, End: -1}, {Start: -1, End: -1}, {Start: 0, End: 1}, {Start: 4, End: 5}},
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			scanner := NewScanner([]string{test.pattern})
			if diagnostics := scanner.Diagnostics(); len(diagnostics) != 0 {
				t.Fatalf("unexpected diagnostics: %+v", diagnostics)
			}
			match := scanner.FindNextMatch(NewString(test.input), 0, FindOptionNone)
			if match == nil || !slices.Equal(match.Captures, test.want) {
				t.Fatalf("match = %+v, want captures %+v", match, test.want)
			}
		})
	}
}

func TestSubroutineCopyKeepsExtendedMode(t *testing.T) {
	scanner := NewScanner([]string{`(?x: (?<word> a b ) )-\g<word>`})
	if diagnostics := scanner.Diagnostics(); len(diagnostics) != 0 {
		t.Fatalf("unexpected diagnostics: %+v", diagnostics)
	}
	match := scanner.FindNextMatch(NewString("ab-ab"), 0, FindOptionNone)
	if match == nil || match.Captures[0] != (Capture{Start: 0, End: 5}) {
		t.Fatalf("match = %+v, want [0,5)", match)
	}
}

func TestRightRecursiveSubroutineWithAlternationIsNotLooped(t *testing.T) {
	scanner := NewScanner([]string{`\A(?<a>x|y\g<a>?)\z`})
	if diagnostics := scanner.Diagnostics(); len(diagnostics) != 0 {
		t.Fatalf("unexpected diagnostics: %+v", diagnostics)
	}
	if match := scanner.FindNextMatch(NewString("yyx"), 0, FindOptionNone); match == nil {
		t.Fatal(`"yyx" should match`)
	}
	if match := scanner.FindNextMatch(NewString("xx"), 0, FindOptionNone); match != nil {
		t.Fatalf(`"xx" matched: %+v`, match)
	}
}

func TestSubroutineExpansionShrinksDepthToFitBudget(t *testing.T) {
	pattern := `\A(?<t>` + strings.Repeat(`<\g<t>>|`, 12) + `x)\z`
	translated, err := translatePattern(pattern)
	if err != nil {
		t.Fatal(err)
	}
	if size := len([]rune(translated)); size > maxSubroutineExpansion {
		t.Fatalf("expansion has %d runes, want at most %d", size, maxSubroutineExpansion)
	}
	scanner := NewScanner([]string{pattern})
	if match := scanner.FindNextMatch(NewString("<<x>>"), 0, FindOptionNone); match == nil {
		t.Fatal("nesting within the reduced depth should match")
	}
	if match := scanner.FindNextMatch(NewString("<<<x>>>"), 0, FindOptionNone); match != nil {
		t.Fatalf("match = %+v, want the depth reduced below %d", match, maxSubroutineDepth)
	}
}

func TestUnsupportedSubroutineOnlyNeutralizesItsAlternative(t *testing.T) {
	tests := []struct {
		name    string
		pattern string
	}{
		{name: "undefined name", pattern: `a\g<missing>|(b)`},
		{name: "undefined number", pattern: `a\g<2>|(b)`},
		{name: "whole pattern", pattern: `a\g<0>|(b)`},
		{name: "backreference into the called group", pattern: `(?<q>(['"])a\2)\g<q>|(b)`},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			scanner := NewScanner([]string{test.pattern})
			diagnostics := scanner.Diagnostics()
			if len(diagnostics) != 1 || diagnostics[0].Kind != DiagnosticUnsupportedSyntax {
				t.Fatalf("diagnostics = %+v, want one unsupported-syntax diagnostic", diagnostics)
			}
			match := scanner.FindNextMatch(NewString(`'a''a'b`), 0, FindOptionNone)
			if match == nil || match.Captures[0] != (Capture{Start: 6, End: 7}) {
				t.Fatalf("match = %+v, want the other alternative at [6,7)", match)
			}
			if last := match.Captures[len(match.Captures)-1]; last != (Capture{Start: 6, End: 7}) {
				t.Fatalf("captures = %+v, want the last group at [6,7)", match.Captures)
			}
		})
	}
}

func TestSubroutineCopyKeepsOuterBackreference(t *testing.T) {
	scanner := NewScanner([]string{`(['"])(?<body>[a-z]|\(\g<body>*\)|(?!\1).)+\1`})
	if diagnostics := scanner.Diagnostics(); len(diagnostics) != 0 {
		t.Fatalf("unexpected diagnostics: %+v", diagnostics)
	}
	match := scanner.FindNextMatch(NewString(`'a(b(c))"' x`), 0, FindOptionNone)
	if match == nil || match.Captures[0] != (Capture{Start: 0, End: 10}) {
		t.Fatalf("match = %+v, want [0,10)", match)
	}
}

func TestSubroutineDetectionIsSyntaxAware(t *testing.T) {
	scanner := NewScanner([]string{"(?x)a # \\g<n> is only a comment\n b"})
	if diagnostics := scanner.Diagnostics(); len(diagnostics) != 0 {
		t.Fatalf("comment produced diagnostics: %+v", diagnostics)
	}
	match := scanner.FindNextMatch(NewString("ab"), 0, FindOptionNone)
	if match == nil || match.Captures[0] != (Capture{Start: 0, End: 2}) {
		t.Fatalf("match = %+v, want [0,2)", match)
	}
}
