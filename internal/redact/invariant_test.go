package redact

import (
	"regexp/syntax"
	"strings"
	"testing"
)

// Rules every redact rule must keep. Search previews mask only a window of
// lines around a hit (search.Preview), so a rule must not match across a
// line break, except PEM keys, which previews mask whole. And the literal
// prefilter must hold: a rule whose lits are absent is skipped, so each lit
// set must be present in every match.

// TestRulesStayWithinALine checks that the value a rule masks (its group, or
// the whole match for group 0) can't hold a line break. The whitespace
// between a key and its value may; previews keep windowLines of margin for
// that. (?s) . and classes like [^x] that include '\n' are what would let a
// value cross lines.
func TestRulesStayWithinALine(t *testing.T) {
	for _, r := range rules {
		if strings.Contains(r.re.String(), "PRIVATE KEY") {
			continue // PEM bodies span lines; previews mask such bodies whole.
		}
		re, err := syntax.Parse(r.re.String(), syntax.Perl)
		if err != nil {
			t.Fatal(err)
		}
		if r.group > 0 {
			if re = capture(re, r.group); re == nil {
				t.Fatalf("rule %s has no group %d", r.re, r.group)
			}
		}
		if matchesNewline(re) {
			t.Errorf("rule %s: the value it masks can span a line break; exclude \\n from it, since previews mask a window of lines", r.re)
		}
	}
}

func capture(re *syntax.Regexp, n int) *syntax.Regexp {
	if re.Op == syntax.OpCapture && re.Cap == n {
		return re
	}
	for _, s := range re.Sub {
		if c := capture(s, n); c != nil {
			return c
		}
	}
	return nil
}

func matchesNewline(re *syntax.Regexp) bool {
	switch re.Op {
	case syntax.OpAnyChar:
		return true
	case syntax.OpLiteral:
		for _, c := range re.Rune {
			if c == '\n' {
				return true
			}
		}
	case syntax.OpCharClass:
		for i := 0; i+1 < len(re.Rune); i += 2 {
			if re.Rune[i] <= '\n' && '\n' <= re.Rune[i+1] {
				return true
			}
		}
	}
	for _, s := range re.Sub {
		if matchesNewline(s) {
			return true
		}
	}
	return false
}

// TestRulesAgreeWithoutPrefilter runs every rule with and without its
// literal prefilter over each rule's own matches, upper- and lower-cased,
// which finds lits a match can lack (a rule missing from the prefilter, or a
// case-sensitive lit on a (?i) rule).
func TestRulesAgreeWithoutPrefilter(t *testing.T) {
	samples := append([]string{}, sampleSecrets...)
	for _, s := range sampleSecrets {
		samples = append(samples, strings.ToUpper(s), strings.ToLower(s))
	}
	for _, s := range samples {
		got, gotOK := Text(s)
		want, wantOK := TextAll(s)
		if got != want || gotOK != wantOK {
			t.Errorf("Text(%q) = %q, %v; without the prefilter %q, %v: a rule's lits miss some of its matches", s, got, gotOK, want, wantOK)
		}
	}
	for _, r := range rules {
		hit := false
		for _, s := range sampleSecrets {
			if r.re.MatchString(s) {
				hit = true
				break
			}
		}
		if !hit {
			t.Errorf("no sample in sampleSecrets matches rule %s: add one", r.re)
		}
	}
}

// sampleSecrets has at least one match for every rule; add one with each new rule.
var sampleSecrets = []string{
	"-----BEGIN EC PRIVATE KEY-----\nabc\n-----END EC PRIVATE KEY-----",
	"Authorization: Bearer abcdef0123456789",
	"curl -H 'bearer abcdefgh12345678'",
	`{"client_secret": "abcd1234"}`,
	"x sk-ant-api03-abcdefghijklmnopqrst y",
	"OPENAI_API_KEY=sk-proj-abcdefghijklmnop1234",
	"ghp_abcdefghijklmnopqrstuvwxyz0123",
	"github_pat_" + strings.Repeat("a", 30),
	"xoxb-1234567890-abc",
	"AKIAABCDEFGHIJKLMNOP",
	"AIza" + strings.Repeat("b", 35),
	"jwt eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiIxMjM0NTY3ODkwIn0.dozjgNryP4J3jVmNHl0w5N",
	"x Postgres://admin:hunter2pass@db.internal:5432/app y",
}
