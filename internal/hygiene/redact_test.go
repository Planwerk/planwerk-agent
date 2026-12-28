package hygiene

import (
	"reflect"
	"strings"
	"testing"

	"github.com/planwerk/planwerk-agent/internal/report"
)

// testToken has the form of a GitHub token and is none.
var testToken = "ghp_" + strings.Repeat("aB3dE", 8)

// TestRedactSecrets: every free-text field of a finding, its fix options
// included, and the run's summary lose the secret; the fields a later step
// reads by value stay as they are; and a second run changes nothing.
func TestRedactSecrets(t *testing.T) {
	with := func(s string) string { return s + " " + testToken }
	result := &report.ReviewResult{
		Summary:        with("summary"),
		Recommendation: with("recommendation"),
		Findings: []report.Finding{{
			ID: "B-001", Severity: report.SeverityBlocking, File: "config.go", Line: 3,
			Title: with("title"), Problem: with("problem"), Action: with("action"),
			CodeSnippet: with("snippet"), SuggestedFix: with("fix"),
			RecommendedOption: "A", RecommendationReasoning: with("reasoning"), VerificationNote: with("note"),
			SnippetCheck: report.SnippetCheckPassed,
			FixOptions: []report.FixOption{{
				ID: "A", Approach: with("approach"), Pros: with("pros"), Cons: with("cons"), Effort: "LOW", RiskIfSkipped: with("risk"),
			}},
		}},
	}

	if n := RedactSecrets(result); n != 13 {
		t.Errorf("replaced %d secrets, want 13", n)
	}
	red := func(s string) string { return s + " [REDACTED:github-token]" }
	want := &report.ReviewResult{
		Summary:        red("summary"),
		Recommendation: red("recommendation"),
		Findings: []report.Finding{{
			ID: "B-001", Severity: report.SeverityBlocking, File: "config.go", Line: 3,
			Title: red("title"), Problem: red("problem"), Action: red("action"),
			CodeSnippet: red("snippet"), SuggestedFix: red("fix"),
			RecommendedOption: "A", RecommendationReasoning: red("reasoning"), VerificationNote: red("note"),
			SnippetCheck: report.SnippetCheckPassed,
			FixOptions: []report.FixOption{{
				ID: "A", Approach: red("approach"), Pros: red("pros"), Cons: red("cons"), Effort: "LOW", RiskIfSkipped: red("risk"),
			}},
		}},
	}
	if !reflect.DeepEqual(result, want) {
		t.Errorf("redacted result = %+v, want %+v", result, want)
	}
	if n := RedactSecrets(result); n != 0 || !reflect.DeepEqual(result, want) {
		t.Errorf("a second run replaced %d and left %+v, want no change", n, result)
	}
	if n := RedactSecrets(nil); n != 0 {
		t.Errorf("RedactSecrets(nil) = %d, want 0", n)
	}
}

// TestSnippetInFile_RedactedQuoteIsNeverFound: the marker does not say whether
// the file still holds the secret a human dismissed, so a resolved thread must
// not hide the finding.
func TestSnippetInFile_RedactedQuoteIsNeverFound(t *testing.T) {
	dir := t.TempDir()
	line := `const token = "` + testToken + `"`
	writeChangedFile(t, dir, "config.go", line+"\n")
	if !SnippetInFile(dir, "config.go", line) {
		t.Fatal("the original quote should be found")
	}
	result := &report.ReviewResult{Findings: []report.Finding{{File: "config.go", CodeSnippet: line}}}
	RedactSecrets(result)
	if SnippetInFile(dir, "config.go", result.Findings[0].CodeSnippet) {
		t.Error("a redacted quote must not count as still in the file")
	}
}
