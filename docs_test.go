package flashalpha_test

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// emDash is U+2014, built from its code point so that this file does not contain it.
var emDash = string(rune(0x2014))

// bannedPhrases are matched case-insensitively, as whole words, and across line
// breaks and Go comment markers, so a phrase wrapped onto the next line is caught.
var bannedPhrases = []string{"institutional-grade", "should you", "should i"}

// publishedDocs are the prose files shown on GitHub and read by AI assistants.
var publishedDocs = []string{"README.md", "llms.txt", filepath.Join("docs", "sell-window.md")}

// agentDocs are checked for em dashes and "institutional-grade" only: AGENTS.md quotes
// the users' own questions ("should I sell options today?") to route them.
var agentDocs = []string{"AGENTS.md"}

// phrasePattern matches phrase case-insensitively as whole words, allowing any run
// of whitespace and "//" comment markers between its words.
func phrasePattern(phrase string) *regexp.Regexp {
	words := strings.Fields(phrase)
	for i, w := range words {
		words[i] = regexp.QuoteMeta(w)
	}
	return regexp.MustCompile(`(?i)\b` + strings.Join(words, `(?:\s|//)+`) + `\b`)
}

var bannedPatterns = func() map[string]*regexp.Regexp {
	m := map[string]*regexp.Regexp{}
	for _, phrase := range bannedPhrases {
		m[phrase] = phrasePattern(phrase)
	}
	return m
}()

// goSourceFiles lists every non-test .go file of the module. Their comments are the
// godoc shown on pkg.go.dev. Folders the go tool ignores are skipped.
func goSourceFiles(t *testing.T) []string {
	t.Helper()
	var files []string
	err := filepath.WalkDir(".", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			name := d.Name()
			if path != "." && (name == "testdata" || name == "node_modules" ||
				strings.HasPrefix(name, ".") || strings.HasPrefix(name, "_")) {
				return filepath.SkipDir
			}
			return nil
		}
		if strings.HasSuffix(path, ".go") && !strings.HasSuffix(path, "_test.go") {
			files = append(files, path)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walk module: %v", err)
	}
	return files
}

func readText(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	return string(b)
}

// violations returns one message per line of text that has an em dash, and one per
// occurrence of a banned phrase, reported at the line where the phrase starts.
func violations(path, text string) []string {
	return violationsOf(path, text, bannedPhrases)
}

func violationsOf(path, text string, phrases []string) []string {
	var out []string
	for i, line := range strings.Split(text, "\n") {
		if strings.Contains(line, emDash) {
			out = append(out, fmt.Sprintf("%s:%d: em dash (U+2014); use ' - ' or a full stop", path, i+1))
		}
	}
	for _, phrase := range phrases {
		for _, loc := range bannedPatterns[phrase].FindAllStringIndex(text, -1) {
			line := strings.Count(text[:loc[0]], "\n") + 1
			out = append(out, fmt.Sprintf("%s:%d: banned phrase %q", path, line, phrase))
		}
	}
	return out
}

// checkText reports every line of text that has an em dash or a banned phrase.
func checkText(t *testing.T, path, text string) {
	t.Helper()
	for _, msg := range violations(path, text) {
		t.Error(msg)
	}
}

func TestDocsHaveNoEmDashOrBannedPhrase(t *testing.T) {
	for _, path := range publishedDocs {
		checkText(t, path, readText(t, path))
	}
	for _, path := range agentDocs {
		for _, msg := range violationsOf(path, readText(t, path), []string{"institutional-grade"}) {
			t.Error(msg)
		}
	}
}

func TestGodocHasNoEmDashOrBannedPhrase(t *testing.T) {
	files := goSourceFiles(t)
	seen := map[string]bool{}
	for _, path := range files {
		seen[filepath.ToSlash(path)] = true
		checkText(t, path, readText(t, path))
	}
	// Guard against a walk that silently finds nothing.
	for _, want := range []string{"flashalpha.go", "sell_window.go", "cmd/flashalpha/cli.go", "examples/sell_window/main.go"} {
		if !seen[want] {
			t.Errorf("%s was not checked; files found: %d", want, len(files))
		}
	}
}

func TestCheckTextCatchesEachRule(t *testing.T) {
	// Exercise the same matcher that checkText uses.
	samples := map[string]int{
		"gamma exposure " + emDash + " by strike":     1,
		"Institutional-Grade analytics":               1,
		"Should you sell today?":                      1,
		"gamma exposure - by strike":                  0,
		"ok\r\nline two " + emDash + "\r\nshould YOU": 2,
		"which expiry should\nyou pick":               1,
		"// which expiry should\n// you pick":         1,
		"Should I sell today?":                        1,
		"it should include the chain":                 0,
	}
	for text, want := range samples {
		if got := violations("sample", text); len(got) != want {
			t.Errorf("violations(%q) = %q, want %d", text, got, want)
		}
	}
	if got := violations("f.md", "a\nb "+emDash); len(got) != 1 || !strings.HasPrefix(got[0], "f.md:2:") {
		t.Errorf("violations line number = %q, want one message at f.md:2", got)
	}
	if got := violations("f.md", "a\nshould\nyou"); len(got) != 1 || !strings.HasPrefix(got[0], "f.md:2:") {
		t.Errorf("wrapped phrase line number = %q, want one message at f.md:2", got)
	}
}

func TestSellWindowDocsAreRuleSafe(t *testing.T) {
	doc := readText(t, filepath.Join("docs", "sell-window.md"))
	first := strings.TrimRight(strings.SplitN(doc, "\n", 2)[0], "\r")
	if want := "# sell-window: sell or skip per expiry (SPY, QQQ, IWM)"; first != want {
		t.Errorf("docs/sell-window.md title = %q, want %q", first, want)
	}
	if !strings.Contains(doc, "https://flashalpha.com/articles/sell-window-backtest-every-trade-2018-2026") {
		t.Error("docs/sell-window.md lost the backtest article link")
	}

	// No backtest figure table or sizing text in the published docs.
	for _, path := range publishedDocs {
		text := strings.ToLower(readText(t, path))
		for _, phrase := range []string{"sharpe ratio", "hands you the trades", "size up", "3.8 times", "max drawdown $"} {
			if strings.Contains(text, phrase) {
				t.Errorf("%s still has %q", path, phrase)
			}
		}
	}

	readme := readText(t, "README.md")
	found := false
	for _, line := range strings.Split(readme, "\n") {
		line = strings.TrimRight(line, "\r")
		if strings.HasPrefix(line, "| `SellWindow(ctx, symbol)` |") {
			found = true
			if !strings.HasSuffix(line, "| Growth+ |") {
				t.Errorf("README SellWindow row plan is not Growth+: %q", line)
			}
		}
	}
	if !found {
		t.Error("README has no SellWindow row in the method table")
	}
}
