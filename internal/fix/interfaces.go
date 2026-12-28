package fix

import (
	"github.com/planwerk/planwerk-agent/internal/github"
	"github.com/planwerk/planwerk-agent/internal/patterns"
	"github.com/planwerk/planwerk-agent/internal/skills"
)

// FailedCheck is a flattened, prompt-friendly view of a single failing check
// run plus its truncated logs. The orchestrator builds these from the
// GitHub Checks API response and hands them to Claude.
type FailedCheck struct {
	Name          string
	Conclusion    string
	HTMLURL       string
	OutputTitle   string
	OutputSummary string
	Logs          string
	WorkflowRunID int64
}

// Context is the input for the Claude fix prompt for a single iteration.
//
// Patterns + MaxPatterns are injected so the fix is grounded in the same
// review/audit/elaborate pattern catalog used by the rest of the tool, and
// honors any project-specific patterns under .planwerk/review_patterns/ in
// the target repo.
type Context struct {
	RepoFullName  string
	PRNumber      int
	PRTitle       string
	HeadBranch    string
	HeadSHA       string
	Iteration     int
	MaxIterations int
	// PriorReport is the fix report the previous iteration ended on, so a
	// session told that its predecessor's approach did not work can read what
	// that approach was: each iteration is a fresh clone with no history of
	// its own. Empty on the first iteration.
	PriorReport  string
	FailedChecks []FailedCheck
	Patterns     []patterns.Pattern
	// Catalog is the on-disk form of Patterns the session reads (written by
	// patterns.Materialize); a zero Catalog puts the bodies in the prompt.
	Catalog patterns.Catalog
	// Memory is the target repo's project memory from its GitHub Wiki: the
	// pages, listed in the fix prompt, and the directory a session reads them
	// from. Zero for a run without a wiki, and for a printed prompt.
	Memory      patterns.MemoryCatalog
	MaxPatterns int
	// Skills lists the Agent Skills the target repo ships under .claude/skills/
	// as the base branch has them and the pull request left them
	// (skills.LoadShared), rendered into the fix prompt so the session uses a
	// matching project skill for a specialized fix instead of improvising.
	// Empty when the repo ships none.
	Skills []skills.Skill
	// ChangedSkills names the skills the pull request adds or changes under
	// .claude/skills/ (the second result of skills.LoadShared). They are left
	// out of Skills, named in the prompt as left out, and denied to the Skill
	// tool for the session, because Claude Code loads a skill's body from the
	// checkout and a pull request must not hand the session that repairs it a
	// recipe.
	ChangedSkills []string
	// StyleGuidePath is the repo-relative path of the documentation style
	// guide the target repo commits (found by styleguide.Find from the
	// checkout, e.g. "STYLE_GUIDE.md"). Rendered into the fix prompt so any
	// documentation prose the fix touches — doc comments, CHANGELOG entries,
	// docs pages — follows the repo's own guide. Empty when the repo ships
	// none.
	StyleGuidePath string
	// AITrailersForbiddenBy is the repo-relative path of the instruction file
	// whose rule on the base branch forbids attributing commits to an AI
	// (aitrailers.ForbiddenBy, e.g. "AGENTS.md"). When set, the prompt asks
	// for the Signed-off-by trailer alone and names the file; empty keeps the
	// Assisted-by trailer (decision 150).
	AITrailersForbiddenBy string

	// Local marks a --local run: the fix operates on the user's own checkout
	// (PullFFOnly each iteration) instead of a throw-away temp-dir clone. It
	// controls only WHERE the fix happens, not HOW it is committed — the commit
	// strategy is selected by Fixup.
	Local bool
	// Fixup selects the commit strategy. When true (the default) each change is
	// folded into the branch commit it belongs to (git commit --fixup + git
	// rebase --autosquash) and the rewritten branch is published with
	// git push --force-with-lease. When false (--no-fixup) the fix is appended
	// as a single on-top follow-up commit and pushed without rewriting history.
	Fixup bool
	// BaseBranch is the PR's base (e.g. "main"). In Fixup mode it bounds the
	// autosquash rebase to the branch's own commits (origin/<base>..HEAD) so
	// the fold never rewrites history that already exists on the base branch.
	BaseBranch string
}

// resolveWikiFn resolves the target repo's wiki. It matches patterns.ResolveWiki.
// Mirrors propose.resolveWikiFn.
type resolveWikiFn func(owner, name string, wopts patterns.WikiOptions, ropts patterns.RemoteOptions) patterns.ResolvedWiki

// FixFn is the bare-function shape the CLI passes in to wire Claude into the
// orchestrator. Returns a short human-readable summary of what Claude did
// (already trimmed) — the orchestrator logs/prints this verbatim — and the
// resolved Claude model id for the report's attribution footer.
type FixFn func(dir string, ctx Context) (report, model string, err error)

// PromptBuildFn renders the fix prompt for a single iteration without invoking
// Claude. Wired in by the CLI so the fix subcommand can support --print-prompt
// mode while keeping the import direction claude -> fix.
type PromptBuildFn func(ctx Context) string

// BareContext is the input for the self-contained ("bare") fix prompt
// rendered by --print-bare-prompt. The orchestrator clones the target repo
// at prompt-build time so it can run technology detection and prepare a
// reference catalog of the relevant review patterns — the resulting prompt
// is then portable: it is pasted into a manual Claude session that
// operates on its own checkout, with no further coordination required.
//
// The pattern catalog is shipped as a list of remote URLs (for patterns
// from the bundled planwerk-agent catalog) plus repository paths (for
// project-specific patterns under .planwerk/review_patterns/). The
// pasted-into Claude session fetches each URL itself, so the prompt stays
// short and the patterns Claude sees are always the same as those
// displayed on github.com/planwerk/planwerk-agent.
type BareContext struct {
	RepoFullName string
	PRNumber     int
	// BaseBranch is the pull request's base branch. The repo tier of
	// PatternCatalog is read from it, and the prompt sends the session there
	// for the bodies (decision 97).
	BaseBranch       string
	TechTags         []string
	PatternCatalog   []patterns.CatalogReference
	BundledURLBase   string // for the prompt to mention canonical source
	HasRepoLocalRefs bool   // signals that LocalPath entries exist
	// Fixup mirrors Context.Fixup for the self-contained bare prompt: when true
	// (the default) the manual session is told to discover the PR's base branch
	// itself, fold each change via git commit --fixup + git rebase --autosquash,
	// and publish with git push --force-with-lease; when false (--no-fixup) it
	// appends a single on-top follow-up commit and pushes plainly.
	Fixup bool
	// AITrailersForbiddenBy is the repo-relative path of the instruction file
	// whose rule on the base branch forbids attributing commits to an AI
	// (aitrailers.ForbiddenBy, e.g. "AGENTS.md"). When set, the prompt asks
	// for the Signed-off-by trailer alone and names the file; empty keeps the
	// Assisted-by trailer (decision 150).
	AITrailersForbiddenBy string
}

// BarePromptBuildFn renders a self-contained fix prompt — no failing-check
// analysis, no log retrieval. Wired in by the CLI for --print-bare-prompt
// mode while keeping the import direction claude -> fix. The context is
// populated by the orchestrator from a fresh checkout of the target repo
// so the resulting prompt can embed the filtered pattern catalog inline.
type BarePromptBuildFn func(ctx BareContext) string

// ClaudeFixer is the injected dependency the orchestrator uses to run a
// single fix iteration. It returns the fix report and the resolved Claude
// model id (threaded into the report's attribution footer). The production
// implementation is claude.Fix; tests substitute a fake that returns scripted
// summaries without invoking the real Claude CLI.
type ClaudeFixer interface {
	Fix(dir string, ctx Context) (report, model string, err error)
}

type fixFnAdapter struct {
	fn FixFn
}

func (a fixFnAdapter) Fix(dir string, ctx Context) (string, string, error) {
	return a.fn(dir, ctx)
}

// GitHubClient is the subset of github operations the fix loop needs. Each
// method maps to a single gh CLI invocation.
type GitHubClient interface {
	FetchAndCheckout(ref string) (*github.PR, error)
	OpenLocalPR(ref string, opts github.LocalOptions) (*github.PR, error)
	ListChecks(owner, name, sha string) ([]github.CheckRun, error)
	FailedRunLogs(owner, name string, runID int64) (string, error)
	BranchHeadSHA(owner, name string, branch string) (string, error)
	// PullFFOnly fast-forwards the local checkout in dir to the latest
	// commits on branch. Used in --local mode to pick up the previous
	// iteration's follow-up commit without re-cloning.
	PullFFOnly(dir, branch string) error
	// AddPRComment posts a fresh comment on the PR — one per fix iteration —
	// recording what the pushed follow-up commit changed.
	AddPRComment(owner, name string, number int, body string) (string, error)
}

// Prompter abstracts the "should we continue?" question asked between
// iterations when --interactive is set. The default reads y/n from stdin.
type Prompter interface {
	Confirm(message string) (bool, error)
}

// The production client satisfies the interface structurally; a drift in
// either fails the build here rather than at the call site.
var _ GitHubClient = github.Client{}
