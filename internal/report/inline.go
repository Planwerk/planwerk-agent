package report

import (
	"fmt"
	"strings"

	"github.com/planwerk/planwerk-agent/internal/mdfence"
	"github.com/planwerk/planwerk-agent/internal/redact"
)

// FormatInlineComment formats a Finding as a GitHub inline review comment body.
// For auto-fix findings with a SuggestedFix, it includes a GitHub suggestion block,
// or a plain code block when a secret in the fix was redacted: GitHub commits a
// suggestion as it stands, marker included.
// The body ends with the hidden finding marker a re-review reads back with
// ParseFindingMarker to trace a resolved thread to its finding (decision 132).
func FormatInlineComment(f Finding) string {
	var sb strings.Builder

	// Header: ID, title, severity, fix class
	header := fmt.Sprintf("**%s: %s** | %s", f.ID, f.Title, f.Severity)
	if f.FixClass != "" {
		header += fmt.Sprintf(" | %s", f.FixClass)
	}
	sb.WriteString(header)
	sb.WriteString("\n\n")

	// Problem
	sb.WriteString(f.Problem)
	sb.WriteString("\n")

	// For auto-fix findings with a suggested fix, use GitHub's suggestion syntax
	if f.Actionability == ActionabilityAutoFix && f.SuggestedFix != "" {
		info := "suggestion"
		if redact.HasMarker(f.SuggestedFix) {
			info = ""
			sb.WriteString("\n**Suggested fix** (redacted, so not to be committed as it stands):\n")
		}
		sb.WriteString("\n" + mdfence.Wrap(f.SuggestedFix, info) + "\n")
	} else if f.Action != "" {
		sb.WriteString("\n**Action**: ")
		sb.WriteString(f.Action)
		sb.WriteString("\n")
	}

	// Surface the recommended option in the visible body and fold the full
	// option matrix into a <details> block so inline diff comments stay short.
	if len(f.FixOptions) > 0 {
		if f.RecommendedOption != "" {
			sb.WriteString("\n**Recommended fix**: ")
			sb.WriteString(f.RecommendedOption)
			if f.RecommendationReasoning != "" {
				sb.WriteString(" — ")
				sb.WriteString(f.RecommendationReasoning)
			}
			sb.WriteString("\n")
		}
		sb.WriteString("\n<details><summary>Fix options</summary>\n\n")
		sb.WriteString("| Option | Approach | Pros | Cons | Effort | Risk if skipped |\n")
		sb.WriteString("|--------|----------|------|------|--------|-----------------|\n")
		for _, opt := range f.FixOptions {
			fmt.Fprintf(&sb, "| %s | %s | %s | %s | %s | %s |\n",
				cellEscape(opt.ID),
				cellEscape(opt.Approach),
				cellEscape(opt.Pros),
				cellEscape(opt.Cons),
				cellEscape(opt.Effort),
				cellEscape(opt.RiskIfSkipped),
			)
		}
		sb.WriteString("\n</details>\n")
	}

	sb.WriteString("\n" + findingMarker(f) + "\n")
	return sb.String()
}
