// Package hygiene holds the finding-hygiene stage that both the review and
// implement commands run over a set of review findings before they are acted
// on. A review run reports its findings; an implement run edits the branch to
// resolve them. Both must first pass every finding through the same stages:
// the line anchor (each pass's findings placed on the code they quote, before
// the merge), the multi-pass merge (with its confidence boost and ConfirmedBy
// provenance), the file-less dedup fallback, the quote-or-demote snippet gate,
// and the claim-verification demotion. The review command also runs
// CheckFileLedger, a record of which changed files the review read rather than
// a gate, which implement does not run. The audit command runs the line
// anchor, the snippet gate (VerifySnippetsInCheckout, over the whole checkout)
// and claim verification on its findings too (decision 140). Review and audit
// end with RedactSecrets, which keeps a quoted secret out of the report and the
// cache; implement hands its findings to a session that edits the quoted code,
// and does not run it. Keeping these in one leaf package — importing only internal/report,
// internal/redact, and the standard library —
// lets both commands share one implementation instead of the reporting path
// owning gates the acting path cannot reach. The import direction claude ->
// implement means implement can import neither review nor claude, so the
// shared behavior must live here.
package hygiene

import (
	"strings"
	"unicode"

	"github.com/planwerk/planwerk-agent/internal/report"
)

// dedupLineTolerance is the ±line slack allowed when two findings are matched as
// the same issue: independently worded passes routinely land a line or two apart
// on the same defect. dedupTitleSimilarity is the minimum Jaccard token overlap
// (0-1) two titles must share to be treated as the same finding when their
// file+line already overlap. Both are heuristics locked by the merge tests and
// tuned via the eval harness.
const (
	dedupLineTolerance   = 3
	dedupTitleSimilarity = 0.5
)

// Pass labels recorded in Finding.ConfirmedBy so the merge can tell how many
// independent passes flagged the same issue.
const (
	PassReview      = "review"
	PassAdversarial = "adversarial"
	PassCompliance  = "compliance"
)

// SpecialistPass returns the provenance label a domain specialist's findings
// carry in Finding.ConfirmedBy, "specialist:<key>", which the eval's per-pass
// credit counts by. It is not the session label the run records the
// specialist's usage and pass status under, "specialist-<key>"
// (claude.Specialist.PassLabel, decision 135).
func SpecialistPass(key string) string { return "specialist:" + key }

// TagPass stamps every finding that has no provenance yet with the given pass
// label. It is idempotent: findings already carrying a label (because they
// originated in or were merged from another pass) are left untouched.
func TagPass(result *report.ReviewResult, pass string) {
	if result == nil {
		return
	}
	for i := range result.Findings {
		if len(result.Findings[i].ConfirmedBy) == 0 {
			result.Findings[i].ConfirmedBy = []string{pass}
		}
	}
}

var severityRank = map[report.Severity]int{
	report.SeverityBlocking: 0,
	report.SeverityCritical: 1,
	report.SeverityWarning:  2,
	report.SeverityInfo:     3,
}

// MergeResults combines findings from a primary review and a secondary pass
// (adversarial or compliance). It deduplicates fuzzily — same file, overlapping
// line range (±dedupLineTolerance), and similar titles — because two
// independently worded passes almost never produce byte-identical titles, so an
// exact-key match would ship the same defect twice and never fire the
// multi-pass-confirmation confidence boost. For a duplicate it keeps the
// higher-severity finding and unions their ConfirmedBy provenance, boosting
// confidence one step the first time the finding becomes multi-pass confirmed.
// Secondary-only findings (and every file-less finding, which the fuzzy matcher
// cannot anchor) are appended; file-less duplicates are reconciled separately by
// the structure-tier dedup fallback.
func MergeResults(primary, secondary *report.ReviewResult) *report.ReviewResult {
	if secondary == nil || len(secondary.Findings) == 0 {
		return primary
	}

	// Match only against the findings primary held on entry, so two secondary
	// findings never fold into each other mid-merge (that would depend on
	// iteration order).
	origLen := len(primary.Findings)
	for _, sf := range secondary.Findings {
		if idx := findMatchIndex(primary.Findings[:origLen], sf); idx >= 0 {
			primary.Findings[idx] = mergeFindingPair(primary.Findings[idx], sf)
			continue
		}
		primary.Findings = append(primary.Findings, sf)
	}

	return primary
}

// findMatchIndex returns the index in existing of the best fuzzy match for sf,
// or -1 when none qualifies. A candidate qualifies only when it shares sf's
// non-empty file, its line range overlaps within dedupLineTolerance, and its
// title token-similarity is at least dedupTitleSimilarity. Among qualifying
// candidates the highest title similarity wins, ties broken by the closest line.
// A finding with no file cannot be anchored, so it never matches.
func findMatchIndex(existing []report.Finding, sf report.Finding) int {
	if sf.File == "" {
		return -1
	}
	best := -1
	bestScore := -1.0
	bestLineDist := 0
	for i := range existing {
		cand := existing[i]
		if cand.File != sf.File || !linesOverlap(cand, sf, dedupLineTolerance) {
			continue
		}
		score := titleSimilarity(cand.Title, sf.Title)
		if score < dedupTitleSimilarity {
			continue
		}
		dist := lineDistance(cand, sf)
		if score > bestScore || (score == bestScore && dist < bestLineDist) {
			best, bestScore, bestLineDist = i, score, dist
		}
	}
	return best
}

// mergeFindingPair folds dup into kept: it unions their ConfirmedBy provenance
// and, the first time the finding crosses into multi-pass-confirmed (≥2 distinct
// passes), boosts confidence one step. When dup carries a higher severity it is
// adopted while preserving kept's ID and enrichment; otherwise kept is retained.
// Either way, when the line anchor left the retained finding unanchored but
// placed the other one, the other's lines win (see withPlace).
func mergeFindingPair(kept, dup report.Finding) report.Finding {
	merged := unionPasses(kept.ConfirmedBy, dup.ConfirmedBy)
	confidence := kept.Confidence
	if distinctCount(kept.ConfirmedBy) < 2 && distinctCount(merged) >= 2 {
		confidence = boostConfidence(kept.Confidence)
	}

	existingRank, ok1 := severityRank[kept.Severity]
	newRank, ok2 := severityRank[dup.Severity]
	if ok1 && ok2 && newRank < existingRank {
		// Duplicate is higher severity — adopt it, but preserve the kept
		// finding's ID, enrichment, and the merged provenance/confidence.
		dup.ID = kept.ID
		if dup.CodeSnippet == "" {
			dup.CodeSnippet = kept.CodeSnippet
		}
		if dup.SuggestedFix == "" {
			dup.SuggestedFix = kept.SuggestedFix
		}
		dup.RelatedTo = mergeRelated(dup.RelatedTo, kept.RelatedTo)
		dup.ConfirmedBy = merged
		dup.Confidence = confidence
		return withPlace(dup, kept)
	}
	kept.ConfirmedBy = merged
	kept.Confidence = confidence
	return withPlace(kept, dup)
}

// withPlace returns f with other's Line, LineEnd and LineCheck when the line
// anchor stamped f unanchored and placed other (anchored, reanchored or
// relocated). The two are one defect in one file, so the pass whose quote
// pinned it decides where it is posted, and --inline still comments on it
// (decision 139).
func withPlace(f, other report.Finding) report.Finding {
	if f.LineCheck != report.LineCheckUnanchored {
		return f
	}
	switch other.LineCheck {
	case report.LineCheckAnchored, report.LineCheckReanchored, report.LineCheckRelocated:
		f.Line, f.LineEnd, f.LineCheck = other.Line, other.LineEnd, other.LineCheck
	}
	return f
}

// linesOverlap reports whether a's and b's line ranges intersect once each is
// expanded by tolerance. When neither side carries a line the decision is left
// to title similarity (returns true); when exactly one side is located the two
// cannot be the same site (returns false).
func linesOverlap(a, b report.Finding, tolerance int) bool {
	aHas, bHas := a.Line > 0, b.Line > 0
	if !aHas && !bHas {
		return true // no line info on either side; let title similarity decide
	}
	if aHas != bHas {
		return false // one side located, the other not — cannot be the same site
	}
	aStart, aEnd := lineRange(a)
	bStart, bEnd := lineRange(b)
	return aStart-tolerance <= bEnd && bStart <= aEnd+tolerance
}

// lineRange returns the finding's [start, end] line span, clamping a missing or
// smaller LineEnd up to the start line.
func lineRange(f report.Finding) (int, int) {
	end := f.LineEnd
	if end < f.Line {
		end = f.Line
	}
	return f.Line, end
}

// lineDistance returns the absolute distance between the two findings' start
// lines, used only to break ties between equally similar candidates.
func lineDistance(a, b report.Finding) int {
	d := a.Line - b.Line
	if d < 0 {
		return -d
	}
	return d
}

// titleSimilarity returns the Jaccard overlap (0-1) of a's and b's lowercased
// alphanumeric token sets, with an exact-match fast path returning 1.0. It is
// the fuzzy-title signal that lets two reworded phrasings of the same defect
// merge.
func titleSimilarity(a, b string) float64 {
	if normalizeTitle(a) == normalizeTitle(b) {
		return 1.0
	}
	at, bt := titleTokens(a), titleTokens(b)
	if len(at) == 0 || len(bt) == 0 {
		return 0
	}
	inter := 0
	for t := range at {
		if bt[t] {
			inter++
		}
	}
	union := len(at) + len(bt) - inter
	if union == 0 {
		return 0
	}
	return float64(inter) / float64(union)
}

// titleTokens splits title into a set of lowercased alphanumeric tokens.
func titleTokens(title string) map[string]bool {
	fields := strings.FieldsFunc(strings.ToLower(title), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsNumber(r)
	})
	set := make(map[string]bool, len(fields))
	for _, f := range fields {
		set[f] = true
	}
	return set
}

// boostConfidence raises confidence one step (uncertain -> likely -> verified).
// verified and unset confidences are returned unchanged.
func boostConfidence(c report.Confidence) report.Confidence {
	switch c {
	case report.ConfidenceUncertain:
		return report.ConfidenceLikely
	case report.ConfidenceLikely:
		return report.ConfidenceVerified
	default:
		return c
	}
}

// unionPasses returns the union of two pass-label lists, preserving the order
// of a's entries followed by b's new entries.
func unionPasses(a, b []string) []string {
	seen := make(map[string]bool, len(a)+len(b))
	var out []string
	for _, s := range append(append([]string{}, a...), b...) {
		if s == "" || seen[s] {
			continue
		}
		seen[s] = true
		out = append(out, s)
	}
	return out
}

// distinctCount counts the distinct non-empty entries in passes.
func distinctCount(passes []string) int {
	seen := make(map[string]bool, len(passes))
	for _, s := range passes {
		if s != "" {
			seen[s] = true
		}
	}
	return len(seen)
}

// mergeRelated returns base with any entries from extra that are not already
// present appended.
func mergeRelated(base, extra []string) []string {
	if len(extra) == 0 {
		return base
	}
	seen := make(map[string]bool, len(base))
	for _, r := range base {
		seen[r] = true
	}
	for _, r := range extra {
		if !seen[r] {
			base = append(base, r)
			seen[r] = true
		}
	}
	return base
}

// normalizeTitle lowercases and trims a title for dedup comparison.
func normalizeTitle(title string) string {
	return strings.ToLower(strings.TrimSpace(title))
}
