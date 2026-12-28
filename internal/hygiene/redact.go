package hygiene

import (
	"github.com/planwerk/planwerk-agent/internal/redact"
	"github.com/planwerk/planwerk-agent/internal/report"
)

// RedactSecrets replaces every secret internal/redact recognizes in the free
// text of result with that package's marker, and returns how many it replaced.
// A finder has to quote the line it reports word for word, so a finding about
// a committed secret holds the secret, and the report prints it, --post-review
// posts it, and the cache keeps it.
//
// The caller runs it after VerifySnippets and VerifyClaims, which compare the
// quote with the checkout, and before it caches or renders the result. A second
// run changes nothing: no pattern matches the marker. It knows only the
// patterns internal/redact lists, so an unusual secret still gets through.
func RedactSecrets(result *report.ReviewResult) int {
	if result == nil {
		return 0
	}
	fields := []*string{&result.Summary, &result.Recommendation}
	for i := range result.Findings {
		f := &result.Findings[i]
		fields = append(fields, &f.Title, &f.Problem, &f.Action, &f.CodeSnippet, &f.SuggestedFix,
			&f.RecommendationReasoning, &f.VerificationNote)
		for j := range f.FixOptions {
			o := &f.FixOptions[j]
			fields = append(fields, &o.Approach, &o.Pros, &o.Cons, &o.RiskIfSkipped)
		}
	}
	replaced := 0
	for _, field := range fields {
		r := redact.Redact(*field)
		*field = r.Text
		replaced += r.Total()
	}
	return replaced
}
