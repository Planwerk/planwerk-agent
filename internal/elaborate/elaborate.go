package elaborate

import (
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"strings"
	"time"

	"github.com/planwerk/planwerk-agent/internal/cache"
	"github.com/planwerk/planwerk-agent/internal/detect"
	"github.com/planwerk/planwerk-agent/internal/domains"
	"github.com/planwerk/planwerk-agent/internal/github"
	"github.com/planwerk/planwerk-agent/internal/glossary"
	"github.com/planwerk/planwerk-agent/internal/patterns"
	"github.com/planwerk/planwerk-agent/internal/search"
)

// CommandElaborate is the cache scope identifier for elaboration entries.
const CommandElaborate = "elaborate"

// UpdateMode controls how the rendered body is written back to GitHub.
type UpdateMode int

const (
	// UpdateNone leaves the issue untouched and only writes to the local writer.
	UpdateNone UpdateMode = iota
	// UpdateReplace overwrites the issue body with the elaborated body.
	UpdateReplace
	// UpdateComment posts the elaborated body as a new comment on the issue.
	UpdateComment
)

// Options configures the elaboration pipeline.
type Options struct {
	IssueRef        string
	PatternDirs     []string
	NoRepoPatterns  bool
	NoLocalPatterns bool
	NoCache         bool
	Format          string // "markdown" or "json"
	Version         string
	MaxPatterns     int
	UpdateMode      UpdateMode
	CacheMaxAge     time.Duration
	// Review enables the optional reviewer gate: after the draft is produced,
	// a reviewer pass checks it for executability and a bounded refine loop
	// closes any gaps before the elaboration is rendered or published.
	Review              bool
	MaxReviewIterations int
	Local               bool // operate on the current working directory instead of cloning
	Force               bool // with Local, skip the dirty-working-tree confirmation prompt
	// Remote configures how remote pattern URIs (--patterns github:..., git+...)
	// resolve into local directories; carries the --remote-patterns-ttl value.
	Remote patterns.RemoteOptions
	// Wiki configures the target repo's GitHub Wiki as a knowledge source: its
	// review_patterns/ load as a pattern tier and its memory pages are handed
	// to the elaboration session as project memory.
	Wiki patterns.WikiOptions
	// Brain lets the elaboration session search the local mirror of the repository's
	// issues, pull requests, and wiki (`brain search`); carries the
	// --brain/--no-brain value. Off by default.
	Brain bool
}

// defaultMaxReviewIterations bounds the reviewer refine loop so a reviewer and
// elaborator that keep disagreeing cannot spin forever. Unresolved gaps after
// this many rounds are surfaced in the output instead.
const defaultMaxReviewIterations = 3

// passingReviewScore is the executability bar (0-10) a draft must clear for the
// reviewer refine loop to stop. Below it, the loop refines the draft until it
// clears the bar or the iteration budget runs out. It is a package constant —
// not a flag — because the issue does not ask for a configurable threshold.
const passingReviewScore = 8

// Runner executes the elaborate pipeline using injected Claude and GitHub
// clients.
type Runner struct {
	Claude ClaudeElaborator
	GitHub GitHubClient
	// Reviewer is the optional elaboration reviewer. When nil (or opts.Review
	// is false) the reviewer gate is skipped entirely.
	Reviewer ElaborationReviewer
	// ResolveWiki resolves the target repo's wiki. Defaults to
	// patterns.ResolveWiki; a Runner seam so the project-memory wiring can be
	// exercised without cloning a real wiki.
	ResolveWiki resolveWikiFn
	// ResolveBrain resolves the search surface the elaboration session is handed when
	// opts.Brain is set. Defaults to search.ResolveSurface; a Runner seam so the
	// wiring can be exercised without a mirror.
	ResolveBrain func(owner, name string) search.Surface
}

// NewRunner returns a Runner wired with the production GitHub backend, the
// given Claude elaborate function, and an optional reviewer function. A nil
// reviewFn leaves the reviewer gate disabled.
func NewRunner(fn ElaborateFn, reviewFn ReviewFn) *Runner {
	r := &Runner{
		Claude: elaborateFnAdapter{fn: fn},
		GitHub: github.Client{},
	}
	if reviewFn != nil {
		r.Reviewer = reviewFnAdapter{fn: reviewFn}
	}
	return r
}

// Run is a package-level convenience that delegates to NewRunner(fn, reviewFn).Run.
func Run(w io.Writer, opts Options, fn ElaborateFn, reviewFn ReviewFn) error {
	return NewRunner(fn, reviewFn).Run(w, opts)
}

// Run executes the full elaboration pipeline: parse the issue ref, fetch
// the issue, resolve HEAD, check the cache, on miss clone the repo, load
// patterns, ask Claude to elaborate, render and (optionally) write the
// elaborated body back to GitHub.
func (r *Runner) Run(w io.Writer, opts Options) error {
	owner, name, number, err := github.ParseIssueRef(opts.IssueRef)
	if err != nil {
		return fmt.Errorf("parsing issue ref: %w", err)
	}

	issue, err := r.GitHub.GetIssue(owner, name, number)
	if err != nil {
		return fmt.Errorf("fetching issue: %w", err)
	}
	slog.Info("fetched issue", "repo", fmt.Sprintf("%s/%s", owner, name), "issue", number, "title", issue.Title)

	// A body over GitHub's cap continues in comments; re-elaborating such an
	// issue must start from the whole document, and the cache fingerprint
	// below must cover it. Whether it was continued decides, in finish,
	// whether a comment-mode elaboration may be posted as a run of its own.
	sourceContinued := github.IsContinued(issue.Body)
	if err := github.CompleteIssueBody(r.GitHub, issue); err != nil {
		return err
	}

	// Resolve the issue's Meta/Sub-Issue neighborhood so a Sub Issue is
	// elaborated against its Meta Issue and sibling Sub Issues, not in
	// isolation. Best-effort: a repo without sub-issue relationships, a token
	// lacking the scope, or an older GHES surfaces an error here and degrades to
	// "no relations" rather than aborting the elaboration.
	relations, err := r.GitHub.GetIssueRelations(owner, name, number)
	if err != nil {
		slog.Warn("could not fetch sub-issue relations; elaborating without Meta/sibling context", "issue", number, "err", err)
		relations = &github.IssueRelations{}
	}
	if relations.Parent != nil {
		slog.Info("issue is a sub-issue; including Meta and sibling context", "issue", number, "meta", relations.Parent.Number, "siblings", len(relations.Siblings))
	}
	github.CompleteRelationBodies(r.GitHub, relations)

	headSHA, err := r.GitHub.DefaultBranchHEAD(owner, name)
	if err != nil {
		slog.Warn("could not fetch HEAD SHA, caching disabled", "err", err)
		opts.NoCache = true
		headSHA = ""
	}

	// Resolve the target repo's GitHub Wiki (best-effort) before the cache key,
	// so the resolved wiki commit folds into the key. An absent, disabled, or
	// offline wiki returns the zero value and leaves the run unchanged.
	resolveWiki := r.ResolveWiki
	if resolveWiki == nil {
		resolveWiki = patterns.ResolveWiki
	}
	wiki := resolveWiki(owner, name, opts.Wiki, opts.Remote)
	// A wiki that resolved without a commit cannot be keyed: its memory and
	// patterns reach the prompt, while the key would be that of a run without
	// a wiki. Such a run neither reads nor writes the cache.
	if wiki.Dir != "" && wiki.CommitSHA == "" {
		slog.Warn("the wiki resolved without a commit, caching disabled", "wiki", wiki.Repo)
		opts.NoCache = true
	}

	// The search of the local mirror is resolved before the cache key: the
	// mirror's revision is part of it (search.Surface.CacheFlag).
	surface := search.SurfaceFor(opts.Brain, r.ResolveBrain, owner, name)

	cacheKey := elaborateCacheKey(owner, name, number, issue, relations, headSHA, opts.Review,
		patterns.Fingerprint(opts.PatternDirs, opts.NoRepoPatterns, opts.NoLocalPatterns, opts.MaxPatterns), wiki.CommitSHA, surface.CacheFlag())

	if !opts.NoCache && headSHA != "" {
		if data, ok := cache.GetRaw(cacheKey, opts.CacheMaxAge); ok {
			var result Result
			if err := json.Unmarshal(data, &result); err == nil {
				slog.Info("using cached elaboration — skipping clone", "issue", number)
				return r.finish(w, &result, owner, name, number, opts, sourceContinued)
			}
			slog.Warn("cache corrupted, running fresh elaboration")
		}
	}

	repo, err := github.OpenRepo(r.GitHub, fmt.Sprintf("%s/%s", owner, name), opts.Local, opts.Force)
	if err != nil {
		return fmt.Errorf("cloning repo: %w", err)
	}
	defer repo.Cleanup()
	slog.Info("cloned repository", "dir", repo.Dir)

	techTags := detect.Technologies(repo.Dir)
	if len(techTags) > 0 {
		slog.Info("detected technologies", "technologies", strings.Join(techTags, ", "))
	}

	pats, err := patterns.LoadForRepo(patterns.RepoLoadOptions{
		RepoDir:    repo.Dir,
		Wiki:       wiki.PatternsDir,
		Extra:      opts.PatternDirs,
		Tags:       techTags,
		NoEmbedded: opts.NoLocalPatterns,
		NoRepo:     opts.NoRepoPatterns,
		Remote:     opts.Remote,
	})
	if err != nil {
		return err
	}
	if len(pats) > 0 {
		slog.Info("loaded review patterns", "count", len(pats))
	} else {
		slog.Warn("no review patterns loaded — elaboration will not be grounded in the pattern catalog")
	}
	// One catalog serves the elaboration and every refinement turn; it is
	// removed when Run returns.
	cat, cleanupCatalog := patterns.MaterializeOrWarn(pats)
	defer cleanupCatalog()
	// The memory directory has the same lifetime. A run served from the cache
	// returns before this point and writes none.
	mem, cleanupMemory := patterns.MaterializeMemoryOrWarn(wiki.MemoryPages)
	defer cleanupMemory()

	// Load the repo's domain glossary (glossary.LoadBody).
	// Best-effort: an unreadable glossary warns and proceeds.
	glossaryBody := glossary.LoadBody(repo.Dir)

	slog.Info("elaborating issue with Claude")
	baseCtx := Context{
		Patterns:      pats,
		Catalog:       cat,
		Memory:        mem,
		Brain:         surface,
		MaxPatterns:   opts.MaxPatterns,
		RepoName:      repo.FullName(),
		Issue:         issue,
		MetaIssue:     relations.Parent,
		SiblingIssues: relations.Siblings,
		ChildIssues:   relations.Children,
		Glossary:      glossaryBody,
		Domains:       domains.Load(repo.Dir),
	}
	result, err := r.Claude.Elaborate(repo.Dir, baseCtx)
	if err != nil {
		return fmt.Errorf("claude elaborate: %w", err)
	}
	if emptyShell(result) {
		return fmt.Errorf("the elaboration came back without a Description or without Acceptance Criteria; nothing was written to issue #%d (rerun, or use --no-cache if a cached result is involved)", number)
	}
	if result.Title == "" {
		result.Title = issue.Title
	}
	result.Header = categoryHeader(issue.Body)
	result.Body = BuildIssueBody(result)

	if opts.Review && r.Reviewer != nil {
		result = r.runReviewLoop(repo.Dir, baseCtx, result, opts)
	}

	if !opts.NoCache && headSHA != "" {
		if data, err := json.Marshal(result); err == nil {
			if err := cache.PutRaw(cacheKey, CommandElaborate, data); err != nil {
				slog.Warn("could not cache result", "err", err)
			}
		}
	}

	slog.Info("elaboration complete")
	return r.finish(w, result, owner, name, number, opts, sourceContinued)
}

// emptyShell reports whether an elaboration lacks a Description or Acceptance
// Criteria. A session that ended on a question or a closing remark structures
// into such a result; written back, it would replace the issue's own text.
func emptyShell(r *Result) bool {
	return strings.TrimSpace(r.Description) == "" || len(r.AcceptanceCriteria) == 0
}

// finish renders the elaborated result and applies the configured update
// mode to the upstream issue. sourceContinued says whether the issue body
// was itself continued in comments when it was fetched.
func (r *Runner) finish(w io.Writer, result *Result, owner, name string, number int, opts Options, sourceContinued bool) error {
	switch opts.Format {
	case "json":
		enc := json.NewEncoder(w)
		enc.SetIndent("", "  ")
		if err := enc.Encode(result); err != nil {
			return err
		}
	default:
		RenderMarkdown(w, fmt.Sprintf("%s/%s", owner, name), number, opts.Version, result)
	}

	if n := len(result.Body); n > BodyBudget {
		slog.Warn("elaborated body exceeds the size budget", "issue", number, "chars", n, "budget", BodyBudget, "cap", github.MaxIssueBodyLen)
	}

	switch opts.UpdateMode {
	case UpdateReplace:
		parts, err := github.PublishIssueBody(r.GitHub, owner, name, number, result.Body)
		if err != nil {
			return fmt.Errorf("updating issue body: %w", err)
		}
		if parts > 1 {
			slog.Info("updated issue body; it exceeds GitHub's cap and continues in comments", "issue", number, "continuations", parts-1)
		} else {
			slog.Info("updated issue body", "issue", number)
		}
	case UpdateComment:
		// A comment has the same cap as a body, so an oversized elaboration is
		// posted as a run of comments, the later ones marked as continuations
		// of the first. Not on an issue whose body is itself continued: the
		// run's comments carry the same markers as the body's, and every later
		// read would merge them into the body.
		parts := github.SplitIssueBody(result.Body)
		if len(parts) > 1 && sourceContinued {
			return fmt.Errorf("posting the elaboration of issue #%d as a comment: it is %d characters, over GitHub's %d cap, and the issue body itself continues in comments; a second run of continuation comments would be merged into the body on every later read. Use --update-issue", number, len(result.Body), github.MaxIssueBodyLen)
		}
		for i, part := range parts {
			url, err := r.GitHub.AddIssueComment(owner, name, number, part)
			if err != nil {
				return fmt.Errorf("posting issue comment %d: %w", i+1, err)
			}
			slog.Info("posted elaboration comment", "issue", number, "url", url)
		}
	}
	return nil
}

// elaborateCacheKey scopes the cache by repo, issue number, head SHA, and a
// short fingerprint of the issue body so the cache invalidates whenever the
// upstream issue is edited or the repo head moves. When the issue is a Sub
// Issue (or itself a Meta Issue), a fingerprint of the Meta and sibling/child
// issues is folded in too, so editing the Meta Issue or a sibling re-elaborates.
// The relations flag is appended only when relations exist, so a plain issue's
// key stays stable. wikiCommit is the resolved wiki commit: the memory and the
// wiki's review patterns reach the prompt, so a moved wiki re-elaborates. Its
// flag is appended only when a wiki resolved, so the key of a run without a
// wiki carries no wiki part. brainFlag names the revision of the mirror the
// session could search (search.Surface.CacheFlag), empty for a run without the
// search: it is appended only when it is not empty, so such a run keeps its
// key.
func elaborateCacheKey(owner, name string, number int, issue *github.Issue, relations *github.IssueRelations, headSHA string, review bool, patternsFingerprint, wikiCommit, brainFlag string) string {
	flags := []string{
		fmt.Sprintf("issue=%d", number),
		"body=" + issueFingerprint(issue),
	}
	if fp := relationsFingerprint(relations); fp != "" {
		flags = append(flags, "relations="+fp)
	}
	if review {
		flags = append(flags, "review")
	}
	flags = append(flags, "patterns="+patternsFingerprint)
	if wikiCommit != "" {
		flags = append(flags, "wiki="+wikiCommit)
	}
	if brainFlag != "" {
		flags = append(flags, brainFlag)
	}
	return cache.AuditKey(owner, name, "elaborate@"+headSHA, flags...)
}

// runReviewLoop runs the optional reviewer gate: it asks the reviewer to score
// the current draft for executability (0-10) and, while the score stays below
// passingReviewScore, refines the draft to close the reported gaps — bounded by
// opts.MaxReviewIterations. The final score is attached to the result so
// near-misses are surfaced; gaps and the "what a 10 looks like" target that
// survive the loop are surfaced too rather than silently published. A reviewer
// error, a refinement error, and a refinement that comes back empty all keep
// the draft at hand.
//
// The reviewer is a fresh call per round that sees the issue and the draft but
// never the previous score, so it cannot be talked upward by a number it
// already agreed to. The one way this loop could still spin without improving
// is a refinement that hands back the draft it was given; that case exits early
// rather than paying for a reviewer call whose verdict cannot differ.
func (r *Runner) runReviewLoop(dir string, baseCtx Context, result *Result, opts Options) *Result {
	maxIter := opts.MaxReviewIterations
	if maxIter <= 0 {
		maxIter = defaultMaxReviewIterations
	}

	for i := 1; i <= maxIter; i++ {
		review, err := r.Reviewer.ReviewElaboration(dir, baseCtx, result.Body)
		if err != nil {
			slog.Warn("elaboration review failed; keeping current draft", "iteration", i, "err", err)
			return result
		}
		score := review.Score
		result.ReviewScore = &score
		// The reviewer cannot count characters; the runner can. A body over
		// BodyBudget is a gap like the reviewer's own, closed in the same round,
		// and it keeps a draft the reviewer already passed in the loop.
		gaps := review.Gaps
		if g := sizeGap(result.Body); g != "" {
			gaps = append(append([]string{}, gaps...), g)
		}
		if review.Score >= passingReviewScore && len(gaps) == len(review.Gaps) {
			slog.Info("elaboration cleared the executability bar", "iteration", i, "score", review.Score)
			result.Body = BuildIssueBody(result)
			return result
		}
		slog.Info("elaboration has gaps; refining", "iteration", i, "score", review.Score, "gaps", len(gaps), "chars", len(result.Body))

		if i == maxIter {
			// Out of budget — surface the score, surviving gaps, and target.
			slog.Warn("elaboration still has gaps after max iterations", "score", review.Score, "gaps", len(gaps))
			return stopLoop(result, review)
		}

		priorBody := result.Body
		refineCtx := baseCtx
		refineCtx.PriorDraft = priorBody
		refineCtx.ReviewGaps = gaps
		refineCtx.ReviewTarget = review.ToReachTen
		refined, err := r.Claude.Elaborate(dir, refineCtx)
		if err != nil {
			slog.Warn("elaboration refinement failed; keeping current draft", "iteration", i, "err", err)
			return stopLoop(result, review)
		}
		if emptyShell(refined) {
			slog.Warn("refinement came back without a Description or without Acceptance Criteria; keeping current draft", "iteration", i)
			return stopLoop(result, review)
		}
		if refined.Title == "" {
			refined.Title = result.Title
		}
		// Header is derived from the source issue, not from Claude, so a refined
		// draft would otherwise lose the Category/Scope line the first pass kept.
		refined.Header = result.Header
		refined.Body = BuildIssueBody(refined)

		// A refinement that returned the draft it was given did not close a gap.
		// Re-reviewing the identical body cannot yield a different verdict, so a
		// further round would only re-score the same text — the loop looking busy
		// while nothing improves. Stop and surface the gaps this round reported.
		if refined.Body == priorBody {
			slog.Warn("refinement returned an unchanged draft; stopping the loop",
				"iteration", i, "score", review.Score, "gaps", len(gaps))
			return stopLoop(result, review)
		}
		result = refined
	}
	return result
}

// stopLoop ends the review loop on the draft at hand. A draft whose last review
// scored it below the bar is published with that review's gaps and target. The
// size gap is not among them: it is written for the refinement, which has the
// Size section it names, and finish warns about the size.
func stopLoop(result *Result, review *ReviewResult) *Result {
	if review.Score < passingReviewScore {
		result.UnresolvedGaps = review.Gaps
		result.ReviewTarget = review.ToReachTen
	}
	result.Body = BuildIssueBody(result)
	return result
}

// issueFingerprint returns a stable short hash of the issue's title+body so
// cache entries invalidate when the upstream issue is edited.
func issueFingerprint(issue *github.Issue) string {
	if issue == nil {
		return ""
	}
	return shortHash(issue.Title + "\n" + issue.Body)
}

// relationsFingerprint returns a stable short hash over the Meta Issue and the
// sibling/child Sub Issues (number, title, body, state, linked PRs and
// dependency edges of each) so the cache invalidates when any of them changes.
// It returns "" when the issue has no relations, so elaborateCacheKey can leave
// a plain issue's key untouched.
func relationsFingerprint(relations *github.IssueRelations) string {
	if relations == nil || (relations.Parent == nil && len(relations.Children) == 0) {
		return ""
	}
	var sb strings.Builder
	writeIssueFingerprint(&sb, relations.Parent)
	for i := range relations.Siblings {
		writeIssueFingerprint(&sb, &relations.Siblings[i])
	}
	for i := range relations.Children {
		writeIssueFingerprint(&sb, &relations.Children[i])
	}
	return shortHash(sb.String())
}

// writeIssueFingerprint appends an issue's identifying fields to sb for the
// relations fingerprint. A nil issue contributes nothing.
func writeIssueFingerprint(sb *strings.Builder, issue *github.Issue) {
	if issue == nil {
		return
	}
	fmt.Fprintf(sb, "%d\n%s\n%s\n%s\n", issue.Number, issue.Title, issue.State, issue.Body)
	// Fold each sibling/child's open linked PRs into the fingerprint so a newly
	// opened, merged, or removed Sub Issue PR busts the elaboration cache.
	for _, pr := range issue.LinkedPRs {
		fmt.Fprintf(sb, "pr=%d:%s:%t\n", pr.Number, pr.State, pr.IsDraft)
	}
	// Fold in the native dependency edges too, so adding or removing an edge,
	// or closing its endpoint, re-elaborates. An issue without edges writes
	// nothing here, which keeps an edge-free neighborhood's key unchanged.
	for _, e := range issue.BlockedBy {
		fmt.Fprintf(sb, "blocked_by=%s/%s#%d:%s\n", e.Owner, e.Name, e.Number, e.State)
	}
	for _, e := range issue.Blocking {
		fmt.Fprintf(sb, "blocking=%s/%s#%d:%s\n", e.Owner, e.Name, e.Number, e.State)
	}
}
