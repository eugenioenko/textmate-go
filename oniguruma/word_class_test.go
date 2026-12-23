package oniguruma

import (
	"strings"
	"testing"
	"unicode"
)

func TestWordClassMatchesOniguruma(t *testing.T) {
	none := Capture{Start: -1, End: -1}
	tests := []struct {
		pattern, text string
		want          Capture
	}{
		// Mc and Me marks, Nl, Other_Alphabetic symbols and the Latin-1
		// superscripts and fractions are word characters; join controls are not.
		{`\w+`, "x² ½", Capture{Start: 0, End: 2}},
		{`\w+`, "की(x)", Capture{Start: 0, End: 2}},
		{`\w+`, "-a⃝Ⅳ-", Capture{Start: 1, End: 4}},
		{`\w+`, " Ⓐⓩ ", Capture{Start: 1, End: 3}},
		{`\w+`, "a\u200cb", Capture{Start: 0, End: 1}},
		{`\w+`, "a\u200db", Capture{Start: 0, End: 1}},
		{`\w+`, "x₁ = 1", Capture{Start: 0, End: 1}},
		{`\W+`, "aः½Ⅳ⃝ \u200c-b", Capture{Start: 5, End: 8}},
		{`(?<!\w)x`, "ःx x", Capture{Start: 3, End: 4}},

		{`\bकी\b`, "(की)", Capture{Start: 1, End: 3}},
		{`\b\w+\b`, "- काम की-", Capture{Start: 2, End: 5}},
		{`\b`, "½", Capture{Start: 0, End: 0}},
		{`a\b`, "aः", none},
		{`a\B`, "aः", Capture{Start: 0, End: 1}},
		{`a\b`, "a\u200d", Capture{Start: 0, End: 1}},
		{`a\B.`, "a\u200d", none},
		{`\B½`, "a½", Capture{Start: 1, End: 2}},
		{`(?<=\b)ः`, "aः", none},
		{`(?i)\bÉ\w*`, "-éः", Capture{Start: 1, End: 3}},

		// In a class, and as [[:word:]] or \p{Word}, the Latin-1 six are out.
		{`[\w]+`, "² aःb", Capture{Start: 2, End: 5}},
		{`[\w-]+`, "²aः-Ⅳ½", Capture{Start: 1, End: 5}},
		{`[^\w]+`, "aः½Ⅳ b", Capture{Start: 2, End: 3}},
		{`[\W]+`, "aः½Ⅳ b", Capture{Start: 2, End: 3}},
		{`[^\W]+`, "½aःⅣ b", Capture{Start: 1, End: 4}},
		{`[a\W]+`, "ःba½ b", Capture{Start: 2, End: 5}},
		{`[[:word:]]+`, "½²aःⅣ b", Capture{Start: 2, End: 5}},
		{`[[:^word:]]+`, "aः½² b", Capture{Start: 2, End: 5}},
		{`\p{Word}+`, "½aःⅣⒶ b", Capture{Start: 1, End: 5}},
		{`\P{Word}+`, "aⒶ½² b", Capture{Start: 2, End: 5}},
		{`[\p{Word}]+`, "½aःⅣⒶ b", Capture{Start: 1, End: 5}},
		{`[[:word:]]+`, "a\u200c b", Capture{Start: 0, End: 1}},

		// Not word escapes.
		{`[\b]`, "b\bः", Capture{Start: 1, End: 2}},
		{`\\w`, `aः\w`, Capture{Start: 2, End: 4}},
		{"(?x) \\w+ # \\b [ comment\n \\b", "aः b", Capture{Start: 0, End: 2}},
		{`(?#\b)\w+`, "aः b", Capture{Start: 0, End: 2}},

		{`\w+`, "abc_1 d", Capture{Start: 0, End: 5}},
		{`\bfoo\b`, "a foo.", Capture{Start: 2, End: 5}},
		{`\Bo\B`, "foo", Capture{Start: 1, End: 2}},
	}
	for _, test := range tests {
		scanner := NewScanner([]string{test.pattern})
		if diagnostics := scanner.Diagnostics(); len(diagnostics) != 0 {
			t.Errorf("%q: diagnostics = %+v", test.pattern, diagnostics)
			continue
		}
		got := none
		if match := scanner.FindNextMatch(NewString(test.text), 0, FindOptionNone); match != nil {
			got = match.Captures[0]
		}
		if diagnostics := scanner.Diagnostics(); len(diagnostics) != 0 {
			t.Errorf("%q on %q: diagnostics = %+v", test.pattern, test.text, diagnostics)
		}
		if got != test.want {
			t.Errorf("%q on %q = %+v, want %+v", test.pattern, test.text, got, test.want)
		}
	}
}

// Planes 0 to 3 and the tag and variation selector block hold every assigned
// rune of the categories involved.
func TestWordClassOfEveryAssignedRune(t *testing.T) {
	inClass := func(r rune) bool {
		return unicode.In(r, unicode.L, unicode.M, unicode.Nd, unicode.Nl, unicode.Pc, unicode.Other_Alphabetic)
	}
	bare := func(r rune) bool {
		return inClass(r) || strings.ContainsRune("²³¹¼½¾", r)
	}
	for _, test := range []struct {
		pattern string
		want    func(rune) bool
	}{
		{`\w`, bare},
		{`\b`, bare},
		{`[\w]`, inClass},
		{`[[:word:]]`, inClass},
	} {
		scanner := NewScanner([]string{test.pattern})
		failures := 0
		for _, block := range [][2]rune{{0, 0xD7FF}, {0xE000, 0x3FFFF}, {0xE0000, 0xE0FFF}} {
			for r := block[0]; r <= block[1] && failures < 10; r++ {
				if got := scanner.FindNextMatch(NewString(string(r)), 0, FindOptionNone) != nil; got != test.want(r) {
					t.Errorf("%s on %U = %v, want %v", test.pattern, r, got, test.want(r))
					failures++
				}
			}
		}
	}
}

func TestOnigWordVariantsAreBuiltOnDemand(t *testing.T) {
	scanner := NewScanner([]string{`\bx\b`, `[a-z]+\d`})
	word, plain := scanner.patterns[0], scanner.patterns[1]

	// Text on which both word classes agree, non-ASCII included.
	scanner.FindNextMatch(NewString("é x 日本語 — x"), 0, FindOptionNone)
	if word.onigWord != nil || plain.onigWord != nil {
		t.Fatal("onigWord variants were built for text that does not need them")
	}

	scanner.FindNextMatch(NewString("ः x"), 0, FindOptionNone)
	if word.onigWord == nil || word.onigWord == &word.variants {
		t.Fatal("pattern with a word escape did not get its own onigWord variants")
	}
	if plain.onigWord != &plain.variants {
		t.Fatal("pattern without a word escape does not reuse its variants")
	}
}

func TestOnigWordCompileFailureIsReported(t *testing.T) {
	previousHook := compileHook
	compileHook = func(source string) {
		if strings.Contains(source, `(?<=[\p{L}`) {
			panic("compile boom")
		}
	}
	t.Cleanup(func() { compileHook = previousHook })

	scanner := NewScanner([]string{`a\b`, `b`})
	if diagnostics := scanner.Diagnostics(); len(diagnostics) != 0 {
		t.Fatalf("diagnostics = %+v", diagnostics)
	}
	assertMatch(t, scanner.FindNextMatch(NewString("a b"), 0, FindOptionNone),
		&Match{Index: 0, Captures: []Capture{{Start: 0, End: 1}}})

	input := NewString("a ः b")
	for range 2 {
		assertMatch(t, scanner.FindNextMatch(input, 0, FindOptionNone),
			&Match{Index: 1, Captures: []Capture{{Start: 4, End: 5}}})
	}
	diagnostics := scanner.Diagnostics()
	if len(diagnostics) != 1 || diagnostics[0].Kind != DiagnosticCompileError || diagnostics[0].PatternIndex != 0 {
		t.Fatalf("diagnostics = %+v", diagnostics)
	}
}
