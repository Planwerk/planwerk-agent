package patterns

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
)

// DefaultMaxPatternsInPrompt is the default cap on patterns injected into the
// prompt when no explicit limit is configured. The default is 0, meaning all
// loaded patterns are injected without truncation. Override via the
// --max-patterns flag or PLANWERK_MAX_PATTERNS environment variable.
// A value <= 0 disables truncation.
const DefaultMaxPatternsInPrompt = 0

// maxPatternBytes caps a single pattern file. Patterns run a few kilobytes; the
// cap exists because a pattern directory is not always trusted input — the wiki
// carries a review_patterns/ tree and the wiki is world-editable — so a runaway
// page must be skipped rather than read whole into a prompt. It mirrors
// maxMemoryBytes, which guards the wiki's memory pages for the same reason.
const maxPatternBytes = 256 * 1024

// errPatternTooLarge marks a file past maxPatternBytes so the walk skips the
// whole file instead of parsing a truncated one.
var errPatternTooLarge = errors.New("pattern file exceeds size cap")

// reviewCategory is the Category value for patterns about the review process
// itself. They group under a dedicated <review-patterns> prompt block and are
// tallied separately by CountByCategory.
const reviewCategory = "review"

// severityOrder maps severity strings to priority (lower = higher priority for truncation).
var severityOrder = map[string]int{
	"BLOCKING": 0,
	"CRITICAL": 1,
	"WARNING":  2,
	"INFO":     3,
}

// LoadOptions bundles tunables that influence pattern loading.
type LoadOptions struct {
	// Remote controls how remote pattern URIs (see IsRemote) are resolved
	// into local directories. The zero value uses sensible defaults.
	Remote RemoteOptions
	// NoEmbedded suppresses the binary's embedded pattern catalog. The zero
	// value (false) keeps the embedded source active as the lowest-priority
	// source, so any on-disk or remote source overrides an embedded pattern of
	// the same name. Callers honoring --no-local-patterns set this to
	// opts.NoLocalPatterns so the flag suppresses the embedded fallback too.
	NoEmbedded bool
}

// LoadFilteredWithOptions is the explicit-options variant of LoadFiltered.
// It resolves remote sources via opts.Remote (instead of the package-level
// configuration) so callers — chiefly tests — can isolate themselves from
// any global state. Unless opts.NoEmbedded is set, the binary's embedded
// catalog is loaded first as the lowest-priority source; every explicit
// source overrides an embedded pattern of the same name.
func LoadFilteredWithOptions(opts LoadOptions, tags []string, sources ...string) ([]Pattern, error) {
	groups, err := loadOrderedSources(opts, sources)
	if err != nil {
		return nil, err
	}

	seen := make(map[string]int) // pattern name -> index in result
	var result []Pattern

	for _, group := range groups {
		for _, p := range group {
			if idx, ok := seen[p.Name]; ok {
				result[idx] = p // override with higher-priority pattern
			} else {
				seen[p.Name] = len(result)
				result = append(result, p)
			}
		}
	}

	// Filter by technology tags
	if len(tags) > 0 {
		filtered := result[:0]
		for _, p := range result {
			if p.AppliesTo(tags) {
				filtered = append(filtered, p)
			}
		}
		result = filtered
	}

	return result, nil
}

// loadDir recursively reads all .md files from a directory and parses them as patterns.
func loadDir(dir string) ([]Pattern, error) {
	info, err := os.Stat(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, fmt.Errorf("reading pattern directory %s: %w", dir, err)
	}
	if !info.IsDir() {
		return nil, nil
	}

	var result []Pattern

	err = filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil // skip unreadable entries
		}
		if d.IsDir() {
			return nil
		}
		// Skip symlinks. The guard is required: a pattern directory is not
		// always trusted input — the wiki ships a review_patterns/ tree and a
		// wiki is world-editable, and a reviewed repo's .planwerk/review_patterns
		// travels with the pull request — so a *.md symlink pointing at
		// ~/.aws/credentials or /dev/zero would otherwise be followed by the read
		// below and its target concatenated into the prompt. fs.DirEntry reports
		// the entry's own type without following it, so the link is rejected here
		// before anything opens its target. LoadMemoryPages guards the wiki's
		// memory pages the same way.
		if d.Type()&fs.ModeSymlink != 0 {
			slog.Warn("skipping symlinked pattern file", "path", path)
			return nil
		}
		if !d.Type().IsRegular() {
			return nil
		}
		if !strings.HasSuffix(d.Name(), ".md") {
			return nil
		}
		// Skip SOURCES.md (documentation catalog, not a pattern)
		if strings.EqualFold(d.Name(), "SOURCES.md") {
			return nil
		}

		content, err := readPatternFile(path)
		if err != nil {
			if errors.Is(err, errPatternTooLarge) {
				slog.Warn("pattern file exceeds size cap; skipping", "path", path, "cap", maxPatternBytes)
				return nil
			}
			// One unreadable file must not cost the whole catalog: a permission
			// error on a single page leaves every other pattern loadable.
			slog.Warn("skipping unreadable pattern file", "path", path, "err", err)
			return nil
		}

		p, err := Parse(content)
		if err != nil {
			// Skip files that don't parse as patterns (e.g. README.md)
			return nil
		}

		// Record the absolute on-disk path so downstream consumers can
		// classify the pattern by source dir (bundled / repo / explicit).
		// Falling back to the as-walked path keeps the field non-empty even
		// if Abs fails, which is good enough for prefix-based matching.
		if abs, err := filepath.Abs(path); err == nil {
			p.FilePath = abs
		} else {
			p.FilePath = path
		}

		result = append(result, p)
		return nil
	})
	if err != nil {
		return nil, err
	}

	return result, nil
}

// FormatAllForPrompt concatenates all patterns into a single string for prompt inclusion.
func FormatAllForPrompt(patterns []Pattern) string {
	if len(patterns) == 0 {
		return ""
	}
	var sb strings.Builder
	for _, p := range patterns {
		sb.WriteString(p.FormatForPrompt())
		sb.WriteString("\n")
	}
	return sb.String()
}

// PartitionByArea splits pats into the ones whose Review-Area is listed in
// areas and the ones that are not, preserving the input order within each half.
// Matching is case- and space-insensitive because the area is free-form
// front-matter: the embedded catalog writes it lowercase, but a repo- or
// wiki-authored pattern is written by hand.
//
// It exists so a narrowly scoped pass can render its own area's patterns in full
// and the rest as an index (see FormatIndexForPrompt) instead of carrying the
// whole catalog: for a Go repo the full catalog is ~129 KB of prompt, and a
// domain specialist needs a fraction of it in full. An empty areas list puts
// everything in out, which is the "no scope declared" case and leaves the caller
// free to fall back to the full catalog.
func PartitionByArea(pats []Pattern, areas ...string) (in, out []Pattern) {
	if len(areas) == 0 {
		return nil, pats
	}
	want := make(map[string]bool, len(areas))
	for _, a := range areas {
		want[normalizeArea(a)] = true
	}
	for _, p := range pats {
		if want[normalizeArea(p.ReviewArea)] {
			in = append(in, p)
		} else {
			out = append(out, p)
		}
	}
	return in, out
}

// normalizeArea folds a Review-Area value to the form PartitionByArea compares
// on, so "Security", " security " and "security" are one area.
func normalizeArea(area string) string {
	return strings.ToLower(strings.TrimSpace(area))
}

// FormatIndexForPrompt renders one line per pattern — name, area, severity, and
// detection hint — instead of the full body FormatGroupedForPrompt emits. The
// line is what a reader needs to recognize that a pattern applies: the detection
// hint is the pattern's own statement of what triggers it.
//
// It is the cheap half of the scoped catalog. A pattern body averages ~2 KB; its
// index line is under 300 bytes, so a pass that needs one area in full can still
// be told the whole catalog exists for a twentieth of the tokens. maxPatterns
// bounds the list the same way FormatGroupedForPrompt does (severity first);
// <= 0 renders every pattern. An empty slice renders the empty string, so a
// caller can append the block unconditionally.
func FormatIndexForPrompt(pats []Pattern, maxPatterns int) string {
	if len(pats) == 0 {
		return ""
	}
	pats = truncatePatterns(pats, maxPatterns)
	var sb strings.Builder
	for _, p := range pats {
		sb.WriteString("- ")
		sb.WriteString(indexLine(p))
		sb.WriteString("\n")
	}
	return sb.String()
}

// indexLine renders one pattern's index entry without the bullet or the
// newline: "<Name> (<ReviewArea>[, <Severity>]): <DetectionHint>". The
// severity clause is left out when Severity is empty, and the hint is
// trimmed. FormatIndexForPrompt and FormatCatalogIndex share it.
func indexLine(p Pattern) string {
	var sb strings.Builder
	sb.WriteString(p.Name)
	sb.WriteString(" (")
	sb.WriteString(p.ReviewArea)
	if p.Severity != "" {
		sb.WriteString(", ")
		sb.WriteString(p.Severity)
	}
	sb.WriteString("): ")
	sb.WriteString(strings.TrimSpace(p.DetectionHint))
	return sb.String()
}

// FormatGroupedForPrompt groups patterns by category and formats them with XML tags
// for structured prompt injection. If maxPatterns > 0, patterns are truncated
// to that limit, prioritizing by severity. A value <= 0 disables truncation.
func FormatGroupedForPrompt(pats []Pattern, maxPatterns int) string {
	return formatGrouped(pats, maxPatterns, nil)
}

// formatGrouped is FormatGroupedForPrompt and FormatScopedForPrompt: pats,
// truncated to maxPatterns, in one block per category. files is a
// FileScope.Files map; a pattern with an entry in it is written inside its
// category block in a `<patterns for="…">` block shared by the patterns that
// matched the same files, after the patterns without one. With nil files every
// pattern is written in order, which is FormatGroupedForPrompt's output.
func formatGrouped(pats []Pattern, maxPatterns int, files map[string][]string) string {
	if len(pats) == 0 {
		return ""
	}

	// Apply prompt budget via truncation
	pats = truncatePatterns(pats, maxPatterns)

	// Group by category
	var technology, design, review, general []Pattern
	for _, p := range pats {
		switch p.Category {
		case "technology":
			technology = append(technology, p)
		case "design-principle":
			design = append(design, p)
		case reviewCategory:
			review = append(review, p)
		default:
			general = append(general, p)
		}
	}

	var sb strings.Builder
	writeCategoryBlock(&sb, "technology-patterns", technology, files)
	writeCategoryBlock(&sb, "design-patterns", design, files)
	writeCategoryBlock(&sb, "review-patterns", review, files)
	writeCategoryBlock(&sb, "project-patterns", general, files)
	return sb.String()
}

// writeCategoryBlock writes one category block of formatGrouped to sb: the
// <tag> line, the patterns without an entry in files, then one
// `<patterns for="…">` block per distinct set of matched files in order of
// first appearance, and the closing tag. It writes nothing for no patterns.
func writeCategoryBlock(sb *strings.Builder, tag string, pats []Pattern, files map[string][]string) {
	if len(pats) == 0 {
		return
	}
	sb.WriteString("<" + tag + ">\n")
	var keys []string
	groups := make(map[string][]Pattern)
	for _, p := range pats {
		matched := files[p.Name]
		if len(matched) == 0 {
			sb.WriteString(p.FormatForPrompt())
			sb.WriteString("\n")
			continue
		}
		// A NUL cannot occur in a path, so it joins the files without
		// letting two different sets share a key.
		key := strings.Join(matched, "\x00")
		if _, ok := groups[key]; !ok {
			keys = append(keys, key)
		}
		groups[key] = append(groups[key], p)
	}
	for _, key := range keys {
		group := groups[key]
		sb.WriteString("<patterns for=" + scopeForAttr(files[group[0].Name]) + ">\n")
		for _, p := range group {
			sb.WriteString(p.FormatForPrompt())
			sb.WriteString("\n")
		}
		sb.WriteString("</patterns>\n")
	}
	sb.WriteString("</" + tag + ">\n\n")
}

// CountByCategory tallies patterns by their Category field, mirroring the
// grouping FormatGroupedForPrompt uses for prompt injection. It lets callers
// log a loaded catalog broken down by kind — design-principle patterns (which
// always apply) versus technology patterns (filtered by detected tags) versus
// review patterns versus uncategorized project patterns — instead of a single
// opaque total that hides whether the design principles made it in.
func CountByCategory(pats []Pattern) (design, technology, review, general int) {
	for _, p := range pats {
		switch p.Category {
		case "technology":
			technology++
		case "design-principle":
			design++
		case reviewCategory:
			review++
		default:
			general++
		}
	}
	return design, technology, review, general
}

// truncatePatterns limits the number of patterns to maxPatterns,
// prioritizing by severity (BLOCKING > CRITICAL > WARNING > INFO).
// A maxPatterns value <= 0 disables truncation and returns pats unchanged.
func truncatePatterns(pats []Pattern, maxPatterns int) []Pattern {
	if maxPatterns <= 0 || len(pats) <= maxPatterns {
		return pats
	}
	keep := truncatedIndices(pats, maxPatterns)
	result := make([]Pattern, len(keep))
	for j, i := range keep {
		result[j] = pats[i]
	}
	return result
}

// truncatedIndices returns the indices into pats of the patterns
// truncatePatterns keeps, in the order it keeps them: every index in input
// order when maxPatterns <= 0 or pats fits the budget, otherwise the first
// maxPatterns by severity (BLOCKING > CRITICAL > WARNING > INFO, unknown
// last), in input order within one severity. A caller holding data parallel
// to pats, such as the file names of a Catalog, reads it through the indices.
func truncatedIndices(pats []Pattern, maxPatterns int) []int {
	if maxPatterns <= 0 || len(pats) <= maxPatterns {
		keep := make([]int, len(pats))
		for i := range keep {
			keep[i] = i
		}
		return keep
	}

	orders := make([]int, len(pats))
	for i, p := range pats {
		ord, ok := severityOrder[p.Severity]
		if !ok {
			ord = 99 // unknown severity goes last
		}
		orders[i] = ord
	}

	// Simple stable selection: pick the first maxPatterns by severity
	// We do a simple multi-pass to preserve original order within same severity
	keep := make([]int, 0, maxPatterns)
	for targetOrd := 0; targetOrd <= 99 && len(keep) < maxPatterns; targetOrd++ {
		for i, ord := range orders {
			if ord == targetOrd {
				keep = append(keep, i)
				if len(keep) >= maxPatterns {
					break
				}
			}
		}
	}

	slog.Warn("patterns truncated for prompt budget", "loaded", len(pats), "kept", maxPatterns)
	return keep
}

// CatalogReference is a single entry in a bare-prompt pattern catalog. It
// pairs the pattern's identity (name, severity, area, technology hints)
// with a way for a remote Claude session to acquire its body — either a
// public URL (for patterns shipped in this repo) or a path in the target
// repository (for project-specific patterns). The prompt says whether to read
// that path from the checkout or from the base branch.
type CatalogReference struct {
	Name          string
	Severity      string
	Category      string
	ReviewArea    string
	AppliesWhen   []string
	URL           string // public URL (raw markdown); empty when LocalPath is set
	LocalPath     string // path within the target repository; empty when URL is set
	OriginNote    string // free-form note shown next to the entry (e.g. "user-supplied via --patterns")
}

// CatalogRefOptions configures BuildCatalogReferences. The orchestrator
// passes in the target-repo override root it knows about so the helper can
// map each pattern's FilePath back to either a remote URL or a repository
// path. The root path should be absolute (BuildCatalogReferences will Abs it
// defensively).
type CatalogRefOptions struct {
	// BundledURLBase is the URL prefix embedded patterns (FilePath prefixed
	// "embedded:patterns/") map to, e.g.
	// https://raw.githubusercontent.com/planwerk/planwerk-agent/main/internal/patterns/patterns
	// (no trailing slash). Empty marks them as bundled in the binary instead.
	BundledURLBase string
	// RepoRoot is the target repository's .planwerk/review_patterns/
	// directory. Patterns under this dir are emitted as repository paths the
	// pasted-into Claude session can read itself.
	RepoRoot string
	// RepoRelBase is the path prefix to print for RepoRoot patterns
	// (typically ".planwerk/review_patterns"). Required iff RepoRoot is
	// non-empty.
	RepoRelBase string
}

// BuildCatalogReferences classifies each pattern by file-path prefix
// against the source roots in opts and returns a catalog suitable for
// embedding in a bare prompt. Patterns whose FilePath does not match any
// known root land in the slice with both URL and LocalPath empty and an
// OriginNote describing the situation — the prompt builder can then
// either skip them or list them by name as a "you'll have to load this
// yourself" footnote.
func BuildCatalogReferences(pats []Pattern, opts CatalogRefOptions) []CatalogReference {
	repo := absOrEmpty(opts.RepoRoot)

	refs := make([]CatalogReference, 0, len(pats))
	for _, p := range pats {
		ref := CatalogReference{
			Name:        p.Name,
			Severity:    p.Severity,
			Category:    p.Category,
			ReviewArea:  p.ReviewArea,
			AppliesWhen: append([]string(nil), p.AppliesWhen...),
		}

		// Embedded patterns carry a synthetic "embedded:patterns/<relPath>"
		// FilePath (slash-separated, see loadEmbedded). Map them to the
		// bundled URL base when one is configured, else mark them as bundled
		// in the binary. Checked before the on-disk classification because the
		// synthetic path is not a real filesystem path.
		if rel, ok := strings.CutPrefix(p.FilePath, "embedded:patterns/"); ok {
			if opts.BundledURLBase != "" {
				ref.URL = strings.TrimRight(opts.BundledURLBase, "/") + "/" + rel
			} else {
				ref.OriginNote = "bundled (embedded in binary)"
			}
			refs = append(refs, ref)
			continue
		}

		path := p.FilePath
		if abs, err := filepath.Abs(path); err == nil {
			path = abs
		}

		switch {
		case repo != "" && opts.RepoRelBase != "" && hasDirPrefix(path, repo):
			rel, err := filepath.Rel(repo, path)
			if err == nil {
				ref.LocalPath = strings.TrimRight(opts.RepoRelBase, "/") + "/" + filepath.ToSlash(rel)
			}
		default:
			ref.OriginNote = "user-supplied via --patterns; load it yourself if needed"
		}
		refs = append(refs, ref)
	}
	return refs
}

// FormatCatalogReferences renders the catalog produced by
// BuildCatalogReferences as a markdown bullet list suitable for embedding
// in a bare prompt. The result is empty (zero-length string) when refs is
// empty so the caller can branch on `if block != ""`.
func FormatCatalogReferences(refs []CatalogReference) string {
	if len(refs) == 0 {
		return ""
	}
	var sb strings.Builder
	for _, r := range refs {
		sb.WriteString("- **")
		sb.WriteString(r.Name)
		sb.WriteString("**")
		if r.Severity != "" {
			sb.WriteString(" (")
			sb.WriteString(r.Severity)
			sb.WriteString(")")
		}
		switch {
		case r.URL != "":
			sb.WriteString(" — fetch ")
			sb.WriteString(r.URL)
		case r.LocalPath != "":
			sb.WriteString(" — repository path `")
			sb.WriteString(r.LocalPath)
			sb.WriteString("`")
		case r.OriginNote != "":
			sb.WriteString(" — ")
			sb.WriteString(r.OriginNote)
		}
		if r.Category != "" || len(r.AppliesWhen) > 0 || r.ReviewArea != "" {
			sb.WriteString("  \n  ")
			var meta []string
			if r.Category != "" {
				meta = append(meta, "category="+r.Category)
			}
			if r.ReviewArea != "" {
				meta = append(meta, "area="+r.ReviewArea)
			}
			if len(r.AppliesWhen) > 0 {
				meta = append(meta, "applies-when="+strings.Join(r.AppliesWhen, ","))
			}
			sb.WriteString(strings.Join(meta, "; "))
		}
		sb.WriteString("\n")
	}
	return sb.String()
}

func absOrEmpty(p string) string {
	if p == "" {
		return ""
	}
	abs, err := filepath.Abs(p)
	if err != nil {
		return p
	}
	return abs
}

// hasDirPrefix reports whether path lives under dir, treating both as
// directory paths so a sibling like "/dir2/x" does not match "/dir".
func hasDirPrefix(path, dir string) bool {
	if dir == "" {
		return false
	}
	dir = strings.TrimRight(dir, string(filepath.Separator))
	return path == dir || strings.HasPrefix(path, dir+string(filepath.Separator))
}

// readPatternFile reads one pattern through a bounded read: it pulls at most
// maxPatternBytes+1 bytes via an io.LimitReader, so a runaway file never
// allocates more than the cap before it is rejected. os.ReadFile would allocate
// the whole file before any size check could run — and on a FIFO or /dev/zero
// it would never return at all. Returns errPatternTooLarge past the cap so the
// caller skips the file rather than parsing a truncated one.
func readPatternFile(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer func() { _ = f.Close() }()
	data, err := io.ReadAll(io.LimitReader(f, maxPatternBytes+1))
	if err != nil {
		return "", err
	}
	if len(data) > maxPatternBytes {
		return "", errPatternTooLarge
	}
	return string(data), nil
}

// Fingerprint returns a stable short digest of a run's pattern-source
// selection: the extra sources, whether the bundled and repo-local catalogs are
// suppressed, and the truncation cap. It exists for cache keys — the loaded
// catalog decides what an analysis looks for, so `--patterns ./new-rules` must
// not serve the result of a run that never saw those rules. Order is
// significant and preserved: later sources override earlier ones by name.
func Fingerprint(dirs []string, noRepo, noLocal bool, maxPatterns int) string {
	h := sha256.New()
	for _, d := range dirs {
		_, _ = io.WriteString(h, d)
		_, _ = h.Write([]byte{0})
	}
	_, _ = fmt.Fprintf(h, "|repo=%t|local=%t|max=%d", !noRepo, !noLocal, maxPatterns)
	return fmt.Sprintf("%x", h.Sum(nil)[:8])
}
