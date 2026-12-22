package oniguruma

import "testing"

type spanTest struct {
	pattern, text string
	want          *Capture // nil: the pattern compiles and does not match
}

func span(start, end int) *Capture { return &Capture{Start: start, End: end} }

func runSpanTests(t *testing.T, tests []spanTest) {
	t.Helper()
	for _, test := range tests {
		scanner := NewScanner([]string{test.pattern})
		if diagnostics := scanner.Diagnostics(); len(diagnostics) != 0 {
			t.Errorf("%q: diagnostics = %+v", test.pattern, diagnostics)
			continue
		}
		match := scanner.FindNextMatch(NewString(test.text), 0, FindOptionNone)
		switch {
		case match == nil && test.want != nil:
			t.Errorf("%q on %q: no match, want %+v", test.pattern, test.text, *test.want)
		case match != nil && test.want == nil:
			t.Errorf("%q on %q = %+v, want no match", test.pattern, test.text, match.Captures[0])
		case match != nil && match.Captures[0] != *test.want:
			t.Errorf("%q on %q = %+v, want %+v", test.pattern, test.text, match.Captures[0], *test.want)
		}
	}
}

func TestCodePointList(t *testing.T) {
	runSpanTests(t, []spanTest{
		{`\x{85 2028 2029}`, "a\u0085\u2028\u2029b", span(1, 4)},
		{"\\x{61\n62  63 }", "xabc", span(1, 4)},
		{`\x{1F600 61}`, "x😀a", span(1, 3)},
		{`(?x) \x{61 62} c`, "abc", span(0, 3)},
		// A quantifier binds the last code point only.
		{`\x{61 62}+`, "abbba", span(0, 4)},
		{`\x{61 62}++b`, "abbb", nil},
		{`\x{61 62}{2}?c`, "ac", span(0, 2)},

		{`[\x{85 2028 2029}]+`, "a\u0085\u2028\u2029b", span(1, 4)},
		{`[^\x{85 2028 2029}]+`, "\u0085ab\u2028", span(1, 3)},
		{`[\x{61 63}-\x{65}]+`, "bacdef", span(1, 5)},
		{`[a-z&&[^\x{62 63}]]+`, "bcade", span(2, 5)},
		{`[^ \p{Cntrl}\p{Surrogate}\x{FEFF FFFE FFFF}]+`, "\ufeff ab\uffff", span(2, 4)},
	})
}

func TestIdentityEscapes(t *testing.T) {
	runSpanTests(t, []spanTest{
		{`\_`, "a_", span(1, 2)},
		{`(?<!\_)\_(?!\_)`, "__a_b", span(3, 4)},
		{`\\end\{\VerbatimOut\}`, `\end{VerbatimOut}`, span(0, 17)},
		{`\E\F\I\J\L\Q\T\U\V\i\j\l\m\q`, "EFIJLQTUVijlmq", span(0, 14)},
		{`\Q.\E`, "aQxE", span(1, 4)},
		{`\é+`, "aéé", span(1, 3)},
		{`\pL`, "a pL", span(2, 4)},
		{`\PL`, "a PL", span(2, 4)},
		{`(?<=^[\s\d\p]*)\bD\b`, "12 p D x", span(5, 6)},
		{`\O+`, "a\nb", span(0, 3)},
		{`a\Rb`, "a\r\nb", span(0, 4)},
		{`\R`, "a\u2028", span(1, 2)},

		// In a class these letters are members, \R included.
		{`[\s\R]+`, "aR \nb", span(1, 4)},
		{`[^\R]`, "Ra", span(1, 2)},
		{`[\R-T]+`, "QRSTU", span(1, 4)},
		{`[\_\V\é]+`, "a_Vé", span(1, 4)},
		{`[\B\E\K\N\O\Q\X\Y\g\k\y\8\9]+`, "aBEKNOQXYgky89\n", span(1, 14)},
		{`[\p\P]+`, "LpPa", span(1, 3)},
		{`[\pL]+`, "apLb", span(1, 3)},

		// Class escapes that keep their meaning.
		{`[\b]`, "b\b", span(1, 2)},
		{`[\w\d\s\h]+`, "- a1 f-", span(1, 6)},
	})
}

func TestExactIntervalQuestionMarkIsOptional(t *testing.T) {
	runSpanTests(t, []spanTest{
		{`a{2}?b`, "b", span(0, 1)},
		{`a{2}?b`, "aab", span(0, 3)},
		{`a{2}?b`, "ab", span(1, 2)},
		{`xa{2}?`, "xaaa", span(0, 3)},
		{`xa{2}??`, "xaaa", span(0, 1)},
		{`xa{2}?+a`, "xaaa", span(0, 4)},
		{`xa{2}?+a`, "xaa", nil},
		{`x[ab]{2}?c`, "xc", span(0, 2)},
		{`(?:\{[^}]*\}){2}?(\{)`, "{a}{", span(0, 1)},

		// A range stays lazy.
		{`xa{2,3}?`, "xaaaa", span(0, 3)},
		{`xa{2,}?`, "xaaaa", span(0, 3)},
		{`xa{,3}?`, "xaaaa", span(0, 1)},
		{`xa{2,2}?b`, "xb xaab", span(3, 7)},
	})
}

func TestMalformedEscapesStayDegraded(t *testing.T) {
	for _, pattern := range []string{
		`\x{61 62`,
		`\x{ 61 62}`,
		`\x{61,62}`,
		"\\x{61\t62}",
		`\x{61 g}`,
		`\x{61 110000}`,
		`[\x{61 62}`,
		`\p{L`,
		`\p{NoSuchProperty}`,
		`\K`,
		`\y`,
		`\o{141}`,
	} {
		scanner := NewScanner([]string{pattern, `a`})
		diagnostics := scanner.Diagnostics()
		if len(diagnostics) != 1 || diagnostics[0].PatternIndex != 0 {
			t.Errorf("%q: diagnostics = %+v, want one for pattern 0", pattern, diagnostics)
			continue
		}
		if match := scanner.FindNextMatch(NewString("a"), 0, FindOptionNone); match == nil || match.Index != 1 {
			t.Errorf("%q: match = %+v, want pattern 1", pattern, match)
		}
	}
}
