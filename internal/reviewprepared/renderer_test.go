package reviewprepared

import (
	"bytes"
	"strings"
	"testing"

	"github.com/planwerk/planwerk-agent/internal/report"
)

func TestRenderMarkdown_NoFindings(t *testing.T) {
	var buf bytes.Buffer
	RenderMarkdown(&buf, &Result{Features: []FeatureReview{{FeatureID: "PX-0001", Title: "Good"}}}, "")
	if out := buf.String(); !strings.Contains(out, "All prepared features look good. No findings to report.") {
		t.Errorf("a clean review must say so, got:\n%s", out)
	}
}

// A feature the review returned no section for must not read as a good spec,
// neither in the closing line of a report without findings nor by its absence
// from one with findings.
func TestRenderMarkdown_NotReviewedFeature(t *testing.T) {
	unreviewed := FeatureReview{FeatureID: "PX-0007", Title: "Skipped", Summary: "it was not reviewed", NotReviewed: true}
	found := FeatureReview{FeatureID: "PX-0002", Title: "Thin", Findings: []Finding{{
		ID: "W-001", FeatureID: "PX-0002", Severity: report.SeverityWarning, Title: "Vague criterion",
	}}}
	tests := []struct {
		name     string
		features []FeatureReview
		want     string
		wantRow  bool
	}{
		{"no findings", []FeatureReview{{FeatureID: "PX-0001", Title: "Good"}, unreviewed}, "Reviewed **1** prepared feature(s) — found **0** finding(s).", false},
		{"with findings", []FeatureReview{found, unreviewed}, "Reviewed **1** prepared feature(s) — found **1** finding(s).", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var buf bytes.Buffer
			RenderMarkdown(&buf, &Result{RepoFullName: "acme/widgets", Features: tt.features}, "")
			out := buf.String()
			for _, w := range []string{tt.want, "## PX-0007 — Skipped\n\nit was not reviewed\n"} {
				if !strings.Contains(out, w) {
					t.Errorf("output missing %q\n----\n%s", w, out)
				}
			}
			for _, bad := range []string{"look good", "PX-0001"} {
				if strings.Contains(out, bad) {
					t.Errorf("output must not carry %q\n----\n%s", bad, out)
				}
			}
			if got := strings.Contains(out, "Findings Overview"); got != tt.wantRow {
				t.Errorf("finding table present = %v, want %v", got, tt.wantRow)
			}
		})
	}
}
