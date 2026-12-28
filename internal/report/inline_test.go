package report

import (
	"strings"
	"testing"
)

func TestFormatInlineComment_Normal(t *testing.T) {
	f := Finding{
		ID:       "W-001",
		Severity: SeverityWarning,
		Title:    "Missing error check",
		FixClass: FixClassAsk,
		Problem:  "The returned error from db.Close() is discarded.",
		Action:   "Wrap the error and return it.",
	}

	got := FormatInlineComment(f)

	if !strings.Contains(got, "**W-001: Missing error check**") {
		t.Error("should contain ID and title")
	}
	if !strings.Contains(got, "WARNING") {
		t.Error("should contain severity")
	}
	if !strings.Contains(got, "ASK") {
		t.Error("should contain fix class")
	}
	if !strings.Contains(got, "db.Close()") {
		t.Error("should contain problem text")
	}
	if !strings.Contains(got, "**Action**:") {
		t.Error("should contain action for non-autofix findings")
	}
	if strings.Contains(got, "```suggestion") {
		t.Error("should NOT contain suggestion block for non-autofix findings")
	}
}

func TestFormatInlineComment_AutoFix(t *testing.T) {
	f := Finding{
		ID:            "C-001",
		Severity:      SeverityCritical,
		Title:         "SQL injection",
		Actionability: ActionabilityAutoFix,
		FixClass:      FixClassAutoFix,
		Problem:       "User input interpolated into SQL query.",
		Action:        "Use parameterized query.",
		SuggestedFix:  `rows, err := db.Query("SELECT * FROM users WHERE id = ?", userID)`,
	}

	got := FormatInlineComment(f)

	if !strings.Contains(got, "```suggestion") {
		t.Error("should contain suggestion block for autofix findings")
	}
	if !strings.Contains(got, "db.Query") {
		t.Error("should contain the suggested fix code")
	}
	if strings.Contains(got, "**Action**:") {
		t.Error("should NOT contain action text when suggestion is present")
	}
}

// TestFormatInlineComment_SuggestedFixWithBackticks verifies a suggested fix
// containing a ``` line stays whole inside its suggestion block, so "Commit
// suggestion" cannot apply a truncated change.
func TestFormatInlineComment_SuggestedFixWithBackticks(t *testing.T) {
	f := Finding{
		ID:            "C-002",
		Severity:      SeverityCritical,
		Title:         "Fence in fix",
		Actionability: ActionabilityAutoFix,
		FixClass:      FixClassAutoFix,
		Problem:       "The fix quotes a code fence.",
		SuggestedFix:  "a\n```\nb",
	}

	got := FormatInlineComment(f)

	if !strings.Contains(got, "\n````suggestion\na\n```\nb\n````\n") {
		t.Errorf("suggestion block must be fenced one tick longer than the fix's longest run, got:\n%s", got)
	}
}

func TestFormatInlineComment_FixOptions(t *testing.T) {
	f := Finding{
		ID:            "W-003",
		Severity:      SeverityWarning,
		Title:         "Broad catch swallows specific failures",
		Actionability: ActionabilityNeedsDiscussion,
		FixClass:      FixClassAsk,
		Problem:       "catch-all hides distinct error classes",
		Action:        "narrow or re-raise",
		FixOptions: []FixOption{
			{ID: "A", Approach: "Catch specific types", Pros: "precise", Cons: "more code", Effort: "MED", RiskIfSkipped: "real bugs hidden"},
			{ID: "B", Approach: "Re-raise after logging", Pros: "loud", Cons: "caller handles", Effort: "LOW", RiskIfSkipped: "silent corruption"},
		},
		RecommendedOption:       "A",
		RecommendationReasoning: "matches existing handlers",
	}

	got := FormatInlineComment(f)

	if !strings.Contains(got, "**Recommended fix**: A") {
		t.Error("should surface recommended option in body")
	}
	if !strings.Contains(got, "matches existing handlers") {
		t.Error("should include recommendation reasoning")
	}
	if !strings.Contains(got, "<details><summary>Fix options</summary>") {
		t.Error("should fold full option matrix into a <details> block")
	}
	if !strings.Contains(got, "| A | Catch specific types") {
		t.Error("should render option A row")
	}
	if !strings.Contains(got, "| B | Re-raise after logging") {
		t.Error("should render option B row")
	}
}

// TestFormatInlineComment_RedactedFixIsNoSuggestion: GitHub commits a suggestion
// block as it stands, so a fix with a redaction marker in it is shown as plain
// code.
func TestFormatInlineComment_RedactedFixIsNoSuggestion(t *testing.T) {
	got := FormatInlineComment(Finding{
		ID:            "B-001",
		Severity:      SeverityBlocking,
		Title:         "Hardcoded token",
		Actionability: ActionabilityAutoFix,
		FixClass:      FixClassAutoFix,
		Problem:       "The token is committed.",
		SuggestedFix:  `token := os.Getenv("TOKEN") // was [REDACTED:github-token]`,
	})
	if strings.Contains(got, "```suggestion") {
		t.Errorf("a redacted fix must not be a suggestion block:\n%s", got)
	}
	if want := "```\n" + `token := os.Getenv("TOKEN") // was [REDACTED:github-token]` + "\n```"; !strings.Contains(got, want) {
		t.Errorf("the comment lacks the fix as plain code:\n%s", got)
	}
}

func TestFormatInlineComment_AutoFixNoSuggestedFix(t *testing.T) {
	f := Finding{
		ID:            "W-002",
		Severity:      SeverityWarning,
		Title:         "Dead code",
		Actionability: ActionabilityAutoFix,
		FixClass:      FixClassAutoFix,
		Problem:       "Function is never called.",
		Action:        "Remove the function.",
	}

	got := FormatInlineComment(f)

	// Without a suggested fix, should fall back to action text
	if strings.Contains(got, "```suggestion") {
		t.Error("should NOT contain suggestion block when SuggestedFix is empty")
	}
	if !strings.Contains(got, "**Action**:") {
		t.Error("should contain action text as fallback")
	}
}

// TestFormatInlineComment_CarriesFindingMarker: the body ends with the hidden
// marker a re-review reads back to trace a resolved thread to its finding.
func TestFormatInlineComment_CarriesFindingMarker(t *testing.T) {
	f := Finding{
		ID:          "W-001",
		Severity:    SeverityWarning,
		Title:       "Missing error check",
		File:        "db.go",
		CodeSnippet: "db.Close()",
		Problem:     "The returned error from db.Close() is discarded.",
		Action:      "Wrap the error and return it.",
	}

	got := FormatInlineComment(f)

	want := "<!-- planwerk-agent-finding:" + FindingFingerprint(f) + " -->"
	if !strings.HasSuffix(got, want+"\n") {
		t.Errorf("body should end with %q, got:\n%s", want, got)
	}
}
