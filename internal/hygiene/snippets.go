package hygiene

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/planwerk/planwerk-agent/internal/report"
)

// VerifySnippets enforces the quote-or-demote gate (#23): a finding whose
// code_snippet cannot be located in the changed files is downgraded to
// "uncertain" confidence — never dropped — so the renderer routes it to the
// Unverified section. This targets the largest false-positive class in LLM
// review (a hallucinated "this symbol does not exist" finding quotes code that
// is not actually there) while preserving a legitimate finding that merely
// quoted an imprecise snippet.
//
// The changed files are the primary ground truth, but a finding may legitimately
// quote code in a file the change references without modifying — a cross-file
// regression such as a new caller that makes an existing routine quadratic. So a
// snippet absent from the changed files is checked once more against the whole
// checkout (loaded lazily, at most once per run): found there it is verified —
// real code, not a hallucination — rather than demoted, and stamped
// snippetPassedOutsideDiff so the outside-diff provenance stays visible. Only a
// snippet found nowhere in the checkout is demoted.
//
// Matching is whitespace-, diff-marker-, and line-comment-marker-insensitive so
// indentation, a leading +/- carried over from git diff output, or the interior
// // markers a multi-line comment carries at each line break never cause a false
// demotion. And it matches line by line, not only as one contiguous block: a
// snippet whose real code survives on even a single distinctive line passes,
// because the gate's job is to catch a *fabricated* snippet (code nowhere in the
// checkout), not to punish an imprecise one that elided a line with `...`,
// quoted non-adjacent lines together, or reconstructed one line slightly wrong
// (#77). Whether such a finding's conclusion nonetheless holds is the claim
// gate's job (#55), which runs after this one. It returns the number of findings
// demoted.
//
// The gate records what it did on the result: every examined finding is stamped
// with its SnippetCheck outcome (SnippetCheckPassed on a match, one of the
// snippetReason* strings on a demotion), and the run-level counts land in
// result.Gates.Snippet so a run where everything passed is distinguishable from
// one where the gate never ran. When no changed-file content can be loaded
// (empty diff, unreadable checkout) the gate is skipped and records nothing.
func VerifySnippets(result *report.ReviewResult, dir string, changedFiles []string) int {
	if result == nil {
		return 0
	}
	// The whole-checkout fallback is built lazily, the first time a snippet
	// misses the changed files, so the common path (every snippet quoted from
	// the diff) never pays to walk the tree.
	return verifySnippetsIn(result, matchable(loadChangedContent(dir, changedFiles)),
		func() string { return matchable(loadCheckoutContent(dir)) }, nil)
}

// VerifySnippetsInCheckout runs the quote-or-demote gate on findings that come
// from no diff, the audit's: VerifySnippets skips without changed files, so its
// ground truth here is the whole checkout. The files the findings cite are
// loaded first and then the rest of the checkout, because loadCheckoutContent
// stops at maxCheckoutHaystackBytes in lexical walk order and skips vendor/ and
// node_modules/: a cited file past the budget, or in a skipped tree, must still
// be searched. A quote found nowhere in it is demoted, and RecoveredOutsideDiff
// is never set. A checkout with no readable text skips the gate and records
// nothing. Both loads read only regular files of at most maxHaystackFileBytes
// (loadCitedContent, loadCheckoutContent): the checkout is untrusted and the
// haystack is built on every audit, so a committed symlink to /dev/zero, to a
// pipe, or to a file outside the checkout must neither stall the gate nor
// verify a quote.
//
// A finding that quotes nothing, cites no line, and names a path the checkout
// lacks is the missing-file finding the audit prompt allows (no CHANGELOG.md,
// say). The missing path is its evidence, so it is stamped
// snippetVerifiedMissingFile, counts as examined, and keeps its confidence. A
// path that would leave the checkout is not evidence; that finding is demoted
// like any other that quotes nothing. It returns the number of findings
// demoted, and does nothing for a nil result (decision 140).
func VerifySnippetsInCheckout(result *report.ReviewResult, dir string) int {
	if result == nil {
		return 0
	}
	haystack := matchable(loadCitedContent(dir, citedFiles(result.Findings)) + loadCheckoutContent(dir))
	return verifySnippetsIn(result, haystack, nil, func(f report.Finding) bool { return citesMissingPath(dir, f) })
}

// verifySnippetsIn is the gate's loop over result's findings, shared by
// VerifySnippets and VerifySnippetsInCheckout. haystack is the primary ground
// truth, already in matchable form. When it is empty the gate is skipped
// entirely and nothing is demoted or recorded: without ground truth a "not
// found" result is meaningless and would spuriously bury every finding, and a
// nil Gates.Snippet keeps that skip visible.
//
// fallback, when non-nil, returns a second haystack in matchable form. It is
// called at most once, the first time a snippet misses haystack, and a snippet
// it holds is stamped snippetPassedOutsideDiff and counted as
// RecoveredOutsideDiff. A nil fallback demotes a miss straight away.
// missingFile, when non-nil, reports whether a finding that quotes nothing
// names a path the checkout lacks; such a finding is stamped
// snippetVerifiedMissingFile rather than demoted. It writes result.Gates.Snippet
// and returns the number of findings demoted.
func verifySnippetsIn(result *report.ReviewResult, haystack string, fallback func() string, missingFile func(report.Finding) bool) int {
	if haystack == "" {
		return 0 // no ground truth — do not demote blindly; record nothing
	}
	var fallbackHaystack string
	var fallbackTried bool
	examined, demoted, recovered := 0, 0, 0
	for i := range result.Findings {
		f := &result.Findings[i]
		if f.Confidence == report.ConfidenceUncertain {
			continue // already lowest confidence; not examined, not stamped
		}
		examined++
		// matchableSnippet strips the snippet's leading +/- diff markers and its
		// line-comment markers before whitespace normalization, so a snippet quoted
		// verbatim from `git diff` output — or a multi-line // comment quoted as
		// prose — still matches the on-disk source.
		needle := matchableSnippet(f.CodeSnippet)
		if needle == "" {
			if missingFile != nil && missingFile(*f) {
				// The absent path is the finding's evidence; there is no code
				// to quote.
				f.SnippetCheck = snippetVerifiedMissingFile
				continue
			}
			// A finding with no quoted evidence cannot be confirmed.
			f.Confidence = report.ConfidenceUncertain
			f.SnippetCheck = snippetReasonNoQuote
			demoted++
			continue
		}
		// distinctiveSnippetLines lets a snippet that is not present as one
		// contiguous block still verify line by line — the model elided a line,
		// reconstructed one, or quoted non-adjacent lines together — as long as one
		// real distinctive line survives. See located().
		lines := distinctiveSnippetLines(f.CodeSnippet)
		if located(haystack, needle, lines) {
			f.SnippetCheck = report.SnippetCheckPassed
			continue
		}
		// Absent from the primary ground truth: for a review, fall back to the
		// whole checkout so a real cross-file finding (its evidence in a file the
		// change references but did not modify) is verified rather than demoted
		// as hallucinated.
		if fallback != nil && !fallbackTried {
			fallbackHaystack = fallback()
			fallbackTried = true
		}
		if fallbackHaystack != "" && located(fallbackHaystack, needle, lines) {
			f.SnippetCheck = snippetPassedOutsideDiff
			recovered++
			continue
		}
		f.Confidence = report.ConfidenceUncertain
		f.SnippetCheck = snippetReasonNotFound
		demoted++
	}
	ensureGates(result).Snippet = &report.SnippetGateStats{Examined: examined, Demoted: demoted, RecoveredOutsideDiff: recovered}
	return demoted
}

// SnippetInFile reports whether the whole of snippet is still in the current
// content of file under dir, compared in the gate's matchable form: whitespace
// and // line-comment markers are ignored, and the snippet matches with or
// without the leading +/- diff markers matchableSnippet strips, since a line of
// the file can begin with one itself, as a YAML or Markdown list item does.
// Unlike VerifySnippets it needs the snippet as one contiguous block; one
// surviving distinctive line is not enough, because the question is whether
// the quoted code is unchanged, not whether it is real. It finds the block
// anywhere in the file, not only where the finding pointed. An empty dir or
// snippet, a file path that leaves dir, and an unreadable file all return
// false, and so does a snippet RedactSecrets changed: its marker does not say
// whether the file still holds the same secret. A re-review asks it before a
// resolved thread may dismiss a finding (decision 132).
func SnippetInFile(dir, file, snippet string) bool {
	if dir == "" {
		return false
	}
	needle := matchableSnippet(snippet)
	if needle == "" {
		return false
	}
	haystack := matchable(loadChangedContent(dir, []string{file}))
	return haystack != "" && (strings.Contains(haystack, needle) || strings.Contains(haystack, matchable(snippet)))
}

// citedFiles returns the distinct non-empty File of findings, in order of
// first appearance. The paths are the model's: loadCitedContent rejects one
// that would leave the checkout and skips one it may not read.
func citedFiles(findings []report.Finding) []string {
	var files []string
	seen := make(map[string]bool)
	for _, f := range findings {
		if f.File == "" || seen[f.File] {
			continue
		}
		seen[f.File] = true
		files = append(files, f.File)
	}
	return files
}

// citesMissingPath reports whether f is the audit's missing-file finding: it
// cites no line and names a path, inside the checkout under dir, that does not
// exist there. A path repoPath rejects is not evidence of anything, and any
// other Lstat error leaves the path's absence unproven, so both report false.
func citesMissingPath(dir string, f report.Finding) bool {
	if f.Line != 0 || f.File == "" {
		return false
	}
	path, ok := repoPath(dir, f.File)
	if !ok {
		return false
	}
	_, err := os.Lstat(path)
	return errors.Is(err, fs.ErrNotExist)
}

// snippetReason* are the SnippetCheck strings the gate stamps on a demoted
// finding, kept as constants so the writer, the renderer, and the tests share
// one spelling. snippetReasonNoQuote covers a finding whose quoted evidence is
// empty or whitespace-only; snippetReasonNotFound covers a snippet found neither
// in the changed files nor anywhere else in the checkout.
const (
	snippetReasonNoQuote  = "demoted: the finding quotes no code to verify"
	snippetReasonNotFound = "demoted: quoted code not found in the checkout"
)

// snippetPassedOutsideDiff is stamped on a finding whose quoted code was not in
// the changed files but WAS found elsewhere in the checkout — the cross-file
// case where the change makes existing, unmodified code matter (e.g. a new
// caller that turns an existing loop quadratic). The finding is verified, not
// demoted; the distinct wording (vs report.SnippetCheckPassed) keeps it visible
// that the evidence sits outside the diff.
const snippetPassedOutsideDiff = "verified: quoted code found outside the changed files"

// snippetVerifiedMissingFile is stamped on an audit finding that quotes no
// code, cites no line, and names a path the checkout lacks: the absence is the
// finding, so it is verified, not demoted (VerifySnippetsInCheckout).
const snippetVerifiedMissingFile = "verified: the cited path does not exist in the checkout"

// ensureGates returns result.Gates, allocating it on first use so each gate can
// record into a shared object without the caller pre-initializing it.
func ensureGates(result *report.ReviewResult) *report.GateStats {
	if result.Gates == nil {
		result.Gates = &report.GateStats{}
	}
	return result.Gates
}

// loadChangedContent reads and concatenates the current (HEAD) content of every
// changed file. Unreadable files are skipped. Files are joined with newlines so
// a snippet cannot accidentally match across a file boundary after whitespace
// normalization.
func loadChangedContent(dir string, changedFiles []string) string {
	var sb strings.Builder
	for _, rel := range changedFiles {
		// Defend against path escapes from an untrusted changed-file list.
		path, ok := repoPath(dir, rel)
		if !ok {
			continue
		}
		data, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		sb.Write(data)
		sb.WriteByte('\n')
	}
	return sb.String()
}

// loadCitedContent reads and concatenates the files the findings cite, joined
// like loadChangedContent's, but under the guard the anchor reads with
// (anchorer.load), because the paths are the model's and the checkout is
// unreviewed: only a regular file inside the checkout is read. A path repoPath
// rejects, a symlink (which could lead out of the checkout, or to a device or
// pipe whose read never ends), any other non-regular file, a file over
// maxHaystackFileBytes, and binary data are all skipped.
func loadCitedContent(dir string, cited []string) string {
	var sb strings.Builder
	for _, rel := range cited {
		path, ok := repoPath(dir, rel)
		if !ok {
			continue
		}
		info, err := os.Lstat(path)
		if err != nil || !info.Mode().IsRegular() || info.Size() > maxHaystackFileBytes {
			continue
		}
		data, err := os.ReadFile(path)
		if err != nil || looksBinary(data) {
			continue
		}
		sb.Write(data)
		sb.WriteByte('\n')
	}
	return sb.String()
}

// repoPath joins the repository-relative path rel onto dir, and reports false
// for a path that would leave dir: "..", a "../" prefix, or an absolute path.
// rel is untrusted, from the model or the changed-file list, so every read of a
// file a finding or the change names goes through it.
func repoPath(dir, rel string) (string, bool) {
	clean := filepath.Clean(rel)
	if clean == ".." || strings.HasPrefix(clean, ".."+string(filepath.Separator)) || filepath.IsAbs(clean) {
		return "", false
	}
	return filepath.Join(dir, clean), true
}

const (
	// maxCheckoutHaystackBytes bounds the total fallback haystack so a large
	// repository cannot make the gate read an unbounded amount into memory. The
	// fallback is built lazily (only when a snippet misses the changed files) and
	// at most once per run, so this is a backstop the common path never nears.
	maxCheckoutHaystackBytes = 32 << 20 // 32 MiB
	// maxHaystackFileBytes skips any single outsized file (a generated blob, a
	// checked-in fixture) rather than read it whole into memory; reviewed source
	// snippets never live in a file this large.
	maxHaystackFileBytes = 4 << 20 // 4 MiB
)

// loadCheckoutContent reads and concatenates the current content of the readable
// source files under dir, so a finding whose quoted code lives in a file the
// change did not modify can still be verified as real rather than demoted as
// hallucinated — the cross-file class the changed-files haystack cannot see. It
// walks the checkout once, skipping the version-control and dependency trees
// that never hold reviewed source and any file that looks binary or is outsized,
// and stops once maxCheckoutHaystackBytes is reached. It reads regular files
// only: a symlink is never followed, so the walk stays inside the checkout and
// a committed link to a device or pipe cannot stall it. Unreadable entries are
// skipped; the walk never aborts on an I/O error.
func loadCheckoutContent(dir string) string {
	var sb strings.Builder
	_ = filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil // unreadable entry — skip it, never abort the whole walk
		}
		if d.IsDir() {
			if skipHaystackDir(d.Name()) {
				return filepath.SkipDir
			}
			return nil
		}
		if !d.Type().IsRegular() {
			// A symlink, pipe, socket or device: d.Info() would report the link
			// itself, and os.ReadFile would follow it out of the checkout or
			// block on a read that never ends.
			return nil
		}
		if sb.Len() >= maxCheckoutHaystackBytes {
			return filepath.SkipAll // budget reached — stop the walk, best-effort
		}
		if info, err := d.Info(); err == nil && info.Size() > maxHaystackFileBytes {
			return nil // skip an outsized file rather than read it whole into memory
		}
		data, readErr := os.ReadFile(path)
		if readErr != nil || looksBinary(data) {
			return nil
		}
		sb.Write(data)
		sb.WriteByte('\n')
		return nil
	})
	return sb.String()
}

// skipHaystackDir reports whether a directory never holds reviewed source and so
// is skipped whole when building the checkout-wide fallback haystack: the git
// metadata and the vendored dependency trees. Skipping them keeps the fallback
// bounded and stops a snippet from matching vendored third-party code.
func skipHaystackDir(name string) bool {
	switch name {
	case ".git", "vendor", "node_modules":
		return true
	}
	return false
}

// looksBinary reports whether data appears to be a binary file — a NUL byte in
// the first few KiB — so the fallback haystack stays text and never pulls a
// compiled artifact or image into the match.
func looksBinary(data []byte) bool {
	const sniff = 8192
	if len(data) > sniff {
		data = data[:sniff]
	}
	return bytes.IndexByte(data, 0) >= 0
}

// stripDiffMarkers removes the single leading diff column ('+' or '-') each line
// may carry when a snippet is quoted verbatim from `git diff` output. Only the
// needle (the diff-derived snippet) passes through it — never the haystack:
// on-disk source carries no diff prefixes, so stripping a marker there would
// corrupt a line whose own content legitimately begins with '+'/'-' (e.g. a YAML
// or Markdown list item '- foo'), leaving 'foo' in the haystack while a
// double-marked snippet ('+- foo', an added line quoted from the diff) keeps its
// genuine '-foo' — a mismatch that falsely demotes the finding. Exactly one
// marker is stripped, so that added '- foo' line quoted as '+- foo' still yields
// '- foo'.
func stripDiffMarkers(s string) string {
	lines := strings.Split(s, "\n")
	for i, line := range lines {
		if len(line) > 0 && (line[0] == '+' || line[0] == '-') {
			lines[i] = line[1:]
		}
	}
	return strings.Join(lines, "\n")
}

// stripLineComments removes a leading // line-comment marker (after any
// indentation) from each line, so a multi-line // comment collapses to its prose
// and a finding that quotes the comment without reproducing the interior // at
// each line break still matches. Unlike stripDiffMarkers it is applied to BOTH
// the haystack and the needle, so the two converge. Only // is stripped — not #,
// *, or -- — because those collide with legitimate leading content (a Markdown
// bullet, a diff marker) and would loosen the match past the point the
// quote-or-demote gate can still prove a snippet is real.
func stripLineComments(s string) string {
	lines := strings.Split(s, "\n")
	for i, line := range lines {
		if trimmed := strings.TrimLeft(line, " \t"); strings.HasPrefix(trimmed, "//") {
			lines[i] = trimmed[2:]
		}
	}
	return strings.Join(lines, "\n")
}

// matchable renders on-disk source (a haystack) into the comparison form: line
// comments and all whitespace removed. Both the changed-files and checkout
// haystacks pass through it so they compare identically to a needle.
func matchable(s string) string {
	return normalizeForMatch(stripLineComments(s))
}

// matchableSnippet renders a finding's quoted snippet into the same comparison
// form as matchable, first stripping the leading +/- diff markers a snippet
// quoted verbatim from `git diff` output carries (see stripDiffMarkers). Diff
// markers are stripped from the needle only; comment markers and whitespace from
// both sides.
func matchableSnippet(s string) string {
	return normalizeForMatch(stripLineComments(stripDiffMarkers(s)))
}

// located reports whether a finding's quoted snippet can be found in the
// already-normalized haystack. It passes on either signal:
//
//   - the whole normalized snippet appears as one contiguous substring — an exact
//     quote, whitespace/comment/diff-marker aside; or
//   - at least one of the snippet's distinctive lines appears on its own.
//
// The second signal is the deliberate loosening (#77): the gate's job is to
// catch a *fabricated* snippet — code nowhere in the checkout — not to punish an
// imprecise one. A model routinely elides a line with `...`, quotes non-adjacent
// lines together, or reconstructs one line slightly wrong, and under a
// whole-block contiguous match any of those sinks the entire finding into the
// Unverified section though its evidence is real. Requiring only one real
// distinctive line to be present keeps genuine fabrications demoted (none of
// their lines resolve) while sparing the far larger class of grounded findings
// that merely quoted imprecisely. Whether such a finding's conclusion holds is
// the claim gate's job (#55), not this one's.
func located(haystack, needle string, lines []string) bool {
	if strings.Contains(haystack, needle) {
		return true
	}
	for _, ln := range lines {
		if strings.Contains(haystack, ln) {
			return true
		}
	}
	return false
}

// minDistinctiveLineLen is the shortest a snippet line may be, after the same
// marker- and whitespace-stripping the whole-snippet needle gets, to count as
// distinctive evidence in the line-level match. Below it a line is boilerplate a
// fabricated snippet could carry by chance — `}`, `return err`, and `if err !=
// nil {` all normalize under this length — so it neither verifies nor demotes a
// finding; it is simply not evidence either way. Set where common scaffolding
// lines fall below it but a line naming a real symbol clears it.
const minDistinctiveLineLen = 16

// distinctiveSnippetLines returns the snippet's individually distinctive lines,
// each rendered into the same comparison form as the whole-snippet needle (diff
// marker, comment marker, and whitespace stripped) and kept only when it is long
// enough to be real evidence (see minDistinctiveLineLen). located() asks whether
// any one of them is present, so a snippet whose real code survives on even a
// single line is verified rather than demoted as fabricated.
func distinctiveSnippetLines(snippet string) []string {
	var out []string
	for _, line := range strings.Split(snippet, "\n") {
		n := normalizeForMatch(stripLineComments(stripDiffMarkers(line)))
		if len(n) >= minDistinctiveLineLen {
			out = append(out, n)
		}
	}
	return out
}

// normalizeForMatch strips every whitespace character so matching ignores
// indentation and line breaks. It is the final step of matchable (haystack) and
// matchableSnippet (needle), which first remove comment and diff markers so both
// sides compare identically.
func normalizeForMatch(s string) string {
	return strings.Map(func(r rune) rune {
		switch r {
		case ' ', '\t', '\n', '\r', '\f', '\v':
			return -1
		}
		return r
	}, s)
}
