package claude

import (
	"encoding/json"
	"errors"
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/planwerk/planwerk-agent/internal/address"
	"github.com/planwerk/planwerk-agent/internal/audit"
	"github.com/planwerk/planwerk-agent/internal/brain"
	"github.com/planwerk/planwerk-agent/internal/capture"
	"github.com/planwerk/planwerk-agent/internal/claudeplugin"
	"github.com/planwerk/planwerk-agent/internal/diagramdesign"
	"github.com/planwerk/planwerk-agent/internal/diffscope"
	"github.com/planwerk/planwerk-agent/internal/doccheck"
	"github.com/planwerk/planwerk-agent/internal/elaborate"
	"github.com/planwerk/planwerk-agent/internal/fix"
	"github.com/planwerk/planwerk-agent/internal/gapanalysis"
	"github.com/planwerk/planwerk-agent/internal/github"
	"github.com/planwerk/planwerk-agent/internal/glossary"
	"github.com/planwerk/planwerk-agent/internal/impeccable"
	"github.com/planwerk/planwerk-agent/internal/implement"
	"github.com/planwerk/planwerk-agent/internal/patterns"
	"github.com/planwerk/planwerk-agent/internal/planwerk"
	"github.com/planwerk/planwerk-agent/internal/propose"
	"github.com/planwerk/planwerk-agent/internal/rebase"
	"github.com/planwerk/planwerk-agent/internal/report"
	"github.com/planwerk/planwerk-agent/internal/reviewprepared"
	"github.com/planwerk/planwerk-agent/internal/search"
	"github.com/planwerk/planwerk-agent/internal/skills"
	"github.com/planwerk/planwerk-agent/internal/sync"
)

// updateGolden regenerates the prompt golden files under testdata/prompts/.
// Run `go test ./internal/claude -update` after an intentional prompt change.
var updateGolden = flag.Bool("update", false, "regenerate prompt golden files")

func assertGoldenPrompt(t *testing.T, name, got string) {
	t.Helper()
	path := filepath.Join("testdata", "prompts", name+".golden")
	if *updateGolden {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatalf("creating golden dir: %v", err)
		}
		if err := os.WriteFile(path, []byte(got), 0o644); err != nil {
			t.Fatalf("writing golden %s: %v", path, err)
		}
		return
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("reading golden %s: %v (run `go test ./internal/claude -update` to generate)", path, err)
	}
	if got != string(want) {
		t.Errorf("prompt %s differs from golden file %s.\nRun `go test ./internal/claude -update` if the change is intentional.\n\n--- want ---\n%s\n--- got ---\n%s", name, path, string(want), got)
	}
}

// goldenPatterns returns a deterministic pattern set covering both the
// technology and design-principle categories so FormatGroupedForPrompt
// emits both XML blocks in the snapshot.
func goldenPatterns() []patterns.Pattern {
	return []patterns.Pattern{
		{
			Name:          "Hardcoded secrets",
			ReviewArea:    "security",
			DetectionHint: "literal API keys or passwords in source",
			Severity:      "CRITICAL",
			Category:      "design-principle",
			Sources:       []patterns.Source{{Title: "OWASP ASVS", URL: "https://owasp.org/asvs"}},
			Body:          "## Rule\nSecrets MUST be loaded from environment variables or a secret manager.",
		},
		{
			Name:          "Missing context.Context parameter",
			ReviewArea:    "reliability",
			DetectionHint: "long-running Go functions without ctx",
			Severity:      "WARNING",
			Category:      "technology",
			AppliesWhen:   []string{"go"},
			Body:          "## Rule\nLong-running functions MUST accept a context.Context.",
		},
	}
}

// goldenCatalog returns goldenPatterns as an on-disk catalog, with the file
// names patterns.Materialize derives from their names, so a golden can lock
// the index form of patternCatalogBlock. Nothing is written to Dir.
func goldenCatalog() patterns.Catalog {
	pats := goldenPatterns()
	return patterns.Catalog{
		Dir: "/tmp/planwerk-agent-patterns-golden",
		Entries: []patterns.CatalogEntry{
			{Pattern: pats[0], File: "hardcoded-secrets.md"},
			{Pattern: pats[1], File: "missing-context-context-parameter.md"},
		},
	}
}

// goldenStyleGuidePath is the deterministic style-guide path shared by the
// implement, bare-implement, fix, and address style-guide goldens, locking the
// rendered styleGuideBlock citation.
const goldenStyleGuidePath = "STYLE_GUIDE.md"

// goldenAITrailersForbiddenBy is the instruction file the *_no_ai_trailers
// goldens and the trailer-ban tests name as forbidding AI trailers, locking the
// file citation commitTrailerBlock renders.
const goldenAITrailersForbiddenBy = "AGENTS.md"

// goldenSkills returns a deterministic set of project-provided skills (name +
// description, sorted by name as skills.Load returns them) so the implement,
// fix, and address goldens lock the rendered <project-skills> block. One skill
// carries no description to snapshot that branch of projectSkillsBlock.
func goldenSkills() []skills.Skill {
	return []skills.Skill{
		{Name: "drift-check", Description: "Reconcile drift between the issue spec, the plan, and the committed code before finishing."},
		{Name: "domain-glossary", Description: "Resolve project-specific domain terms before implementing."},
	}
}

// goldenDiff is a written branch diff, the form every diff-scoped finder
// prompt takes when its diff file was written. Nothing is written to Dir.
func goldenDiff() diffscope.Diff {
	return diffscope.Diff{
		Dir:   "/tmp/planwerk-agent-diff-golden",
		File:  "/tmp/planwerk-agent-diff-golden/branch.diff",
		Range: "origin/develop...HEAD",
		Lines: 1234,
	}
}

// goldenExcludedDiff is goldenDiff under --diff-exclusions: it left out a
// generated file, a lock file, and a vendored directory.
func goldenExcludedDiff() diffscope.Diff {
	d := goldenDiff()
	d.Excluded = []report.ExcludedFile{
		{Path: "api/v1/zz_generated.deepcopy.go", Reason: report.ExcludedGenerated},
		{Path: "go.sum", Reason: report.ExcludedLockfile},
		{Path: "vendor/", Reason: report.ExcludedVendored, Files: 12},
	}
	return d
}

func goldenReviewContext() ReviewContext {
	return ReviewContext{
		Patterns:    goldenPatterns(),
		MaxPatterns: 0,
		BaseBranch:  "develop",
		PRTitle:     "feat: add snapshot tests for prompt builders",
		PRBody:      "Adds golden-file tests for every prompt builder.\n\nFixes #3",
		Checklist:   "## Review Checklist\n- Verify prompt coverage\n- Verify golden files exist",
		CommitLog:   "abc1234 feat: add snapshot tests\ndef5678 chore: add -update flag",
		StaleDocs: []doccheck.StaleDocHint{
			{DocFile: "README.md", RelatedDirs: []string{"internal/claude", "internal/patterns"}},
		},
		NewFeatures: []doccheck.NewFeatureHint{
			{File: "internal/claude/prompts_golden_test.go", Description: "new test file"},
		},
		TodoContent: "- [ ] Add coverage map snapshot\n- [x] Add review prompt snapshot",
		Diff:        goldenDiff(),
	}
}

func goldenAuditContext() audit.AuditContext {
	return audit.AuditContext{
		Patterns:    goldenPatterns(),
		MaxPatterns: 0,
		MaxFindings: 25,
		RepoName:    "planwerk/planwerk-agent",
	}
}

func goldenAnalysisContext() propose.AnalysisContext {
	return propose.AnalysisContext{
		Patterns:    goldenPatterns(),
		Catalog:     goldenCatalog(),
		MaxPatterns: 0,
		RepoName:    "planwerk/planwerk-agent",
	}
}

func goldenSyncContext() sync.SyncContext {
	return sync.SyncContext{
		RepoName: "planwerk/planwerk-agent",
		Entries: []sync.Entry{
			{Path: "review_patterns/no-raw-sql.md", Kind: sync.KindPattern, Raw: "# Review Pattern: No raw SQL\n\n**Severity**: WARNING\n"},
			{Path: "memory/decisions.md", Kind: sync.KindMemory, Raw: "We pin every dependency and never float a version range.\n"},
		},
	}
}

func goldenFeature() *planwerk.Feature {
	return &planwerk.Feature{
		FeatureID:   "CC-0042",
		Title:       "Snapshot tests for prompt builders",
		Slug:        "prompt-snapshot-tests",
		Status:      "in-progress",
		Description: "Lock the prompt surface with golden files so drift shows up in PR diffs.",
		Stories: []planwerk.Story{
			{
				Title:    "Detect prompt drift",
				Role:     "maintainer",
				Want:     "failing tests when prompt text changes",
				SoThat:   "unintended prompt mutations cannot ship silently",
				Criteria: []string{"Golden file exists for every builder", "Tests fail when the prompt changes"},
			},
		},
		Requirements: []planwerk.Requirement{
			{
				ID:          "REQ-001",
				Description: "Snapshot tests MUST cover every prompt builder",
				Priority:    "SHALL",
				Rationale:   "Prompt mutations otherwise go unreviewed.",
				Scenarios: []planwerk.Scenario{
					{
						Name:    "Prompt text unchanged",
						When:    "the prompt builder is invoked with fixed input",
						Then:    "the output MUST equal the golden file byte-for-byte",
						AndThen: []string{"the test MUST pass"},
					},
				},
			},
		},
		Tasks: []planwerk.Task{
			{ID: "T1", Title: "Add golden helper", Description: "Write -update helper", Status: "done", Requirements: []string{"REQ-001"}},
		},
		TestSpecifications: []planwerk.TestSpecification{
			{
				TestFile:      "internal/claude/prompts_golden_test.go",
				TestFunction:  "TestBuildReviewPrompt_Golden",
				Story:         "Detect prompt drift",
				Expected:      "review prompt matches golden file",
				RequirementID: "REQ-001",
			},
		},
	}
}

func goldenElaborateContext() elaborate.Context {
	return elaborate.Context{
		Patterns:    goldenPatterns(),
		Catalog:     goldenCatalog(),
		MaxPatterns: 0,
		RepoName:    "planwerk/planwerk-agent",
		Issue: &github.Issue{
			Number: 42,
			Title:  "Add snapshot tests for prompt builders",
			URL:    "https://github.com/planwerk/planwerk-agent/issues/42",
			Body:   "Lock the prompt surface with golden files so drift shows up in PR diffs.",
			State:  "open",
		},
	}
}

func TestBuildReviewPrompt_Golden(t *testing.T) {
	assertGoldenPrompt(t, "review", buildReviewPrompt(goldenReviewContext()))
}

// goldenScopedReviewContext is goldenReviewContext under --scope-patterns: a
// third pattern for Kubernetes joins the catalog, the changed files are two Go
// files, and the catalog was written, so the Go and untagged bodies stay in
// the prompt and the Kubernetes pattern is listed in the index. Nothing is
// written to the catalog's Dir.
func goldenScopedReviewContext() ReviewContext {
	ctx := goldenReviewContext()
	ctx.Patterns = append(ctx.Patterns, patterns.Pattern{
		Name:          "Unbounded pod resources",
		ReviewArea:    "reliability",
		DetectionHint: "containers without CPU or memory limits",
		Severity:      "WARNING",
		Category:      "technology",
		AppliesWhen:   []string{"kubernetes"},
		Body:          "## Rule\nEvery container MUST set CPU and memory limits.",
	})
	files := []string{"cmd/main.go", "internal/x.go"}
	scope := patterns.ScopeToFiles(ctx.Patterns, files, map[string][]string{"cmd/main.go": {"go"}, "internal/x.go": {"go"}})
	ctx.Scope = &scope
	ctx.Catalog = patterns.Catalog{
		Dir: "/tmp/planwerk-agent-patterns-golden",
		Entries: []patterns.CatalogEntry{
			{Pattern: ctx.Patterns[0], File: "hardcoded-secrets.md"},
			{Pattern: ctx.Patterns[1], File: "missing-context-context-parameter.md"},
			{Pattern: ctx.Patterns[2], File: "unbounded-pod-resources.md"},
		},
	}
	return ctx
}

// TestBuildReviewPrompt_Scoped_Golden locks the review prompt's pattern section
// under --scope-patterns: the bodies the changed files match, grouped in a
// <patterns for> block, and the index of the rest (decision 141).
func TestBuildReviewPrompt_Scoped_Golden(t *testing.T) {
	assertGoldenPrompt(t, "review_scoped", buildReviewPrompt(goldenScopedReviewContext()))
}

// TestBuildReviewPrompt_DiffExclusions locks the review scope of a run under
// --diff-exclusions: the diff file bullet, then the bullet naming what the
// diff left out (decision 137).
func TestBuildReviewPrompt_DiffExclusions(t *testing.T) {
	ctx := goldenReviewContext()
	ctx.Diff = goldenExcludedDiff()
	assertGoldenPrompt(t, "review_diff_excluded", buildReviewPrompt(ctx))
}

// goldenChangedFiles is a changed-file list covering each line form of the
// Changed Files section: a modification, an addition, a deletion, a rename and
// a binary file.
func goldenChangedFiles() []github.FileChange {
	return []github.FileChange{
		{Path: "internal/claude/prompt.go", Status: github.FileModified, Added: 42, Deleted: 7},
		{Path: "internal/claude/prompts_golden_test.go", Status: github.FileAdded, Added: 120},
		{Path: "internal/claude/legacy_prompt.go", Status: github.FileDeleted, Deleted: 64},
		{Path: "docs/prompts.md", OldPath: "docs/prompt-notes.md", Status: github.FileRenamed, Added: 3, Deleted: 1},
		{Path: "docs/images/flow.png", Status: github.FileModified, Binary: true},
	}
}

// TestBuildReviewPrompt_ChangedFiles locks the Changed Files section and its
// place: right under the Review Scope it narrows and before the persona. The
// empty branch stays covered by review.golden (decision 138).
func TestBuildReviewPrompt_ChangedFiles(t *testing.T) {
	ctx := goldenReviewContext()
	ctx.ChangedFiles = goldenChangedFiles()
	got := buildReviewPrompt(ctx)
	assertGoldenPrompt(t, "review_changed_files", got)
	scope, files, persona := strings.Index(got, "## Review Scope"), strings.Index(got, "## Changed Files"), strings.Index(got, "You are a Staff Engineer")
	if scope < 0 || files < scope || persona < files {
		t.Errorf("want Review Scope, then Changed Files, then the persona; at %d, %d, %d", scope, files, persona)
	}
	if strings.Contains(buildReviewPrompt(goldenReviewContext()), "## Changed Files") {
		t.Error("a review without changed files must render no Changed Files section")
	}
}

// TestBuildReviewPrompt_PartitionFirst locks the Partition section of the
// first session of a partitioned review run without a changed-file list: it
// follows the Review Scope, fences the session's own files in
// <partition-files> beside the other sessions' files, and hands partition 1
// the findings no partition owns. The unpartitioned prompt stays covered by
// review.golden (decision 142).
func TestBuildReviewPrompt_PartitionFirst(t *testing.T) {
	ctx := goldenReviewContext()
	ctx.Partition = PartitionScope{
		Index:  1,
		Count:  3,
		Files:  []string{"internal/claude/prompt.go", "internal/claude/prompts_golden_test.go"},
		Others: []string{"README.md", "internal/patterns/load.go"},
	}
	got := buildReviewPrompt(ctx)
	assertGoldenPrompt(t, "review_partition_first", got)
	scope, partition, persona := strings.Index(got, "## Review Scope"), strings.Index(got, "## Partition 1 of 3"), strings.Index(got, "You are a Staff Engineer")
	if scope < 0 || partition < scope || persona < partition {
		t.Errorf("want Review Scope, then the Partition section, then the persona; at %d, %d, %d", scope, partition, persona)
	}
}

// TestBuildReviewPrompt_Partition locks a later session of a partitioned
// review with a changed-file list: the Changed Files section lists its
// partition, the Partition section follows it and fences only the other
// sessions' files, and partition 1 keeps the findings no partition owns
// (decision 142).
func TestBuildReviewPrompt_Partition(t *testing.T) {
	ctx := goldenReviewContext()
	ctx.ChangedFiles = []github.FileChange{
		{Path: "README.md", Status: github.FileModified, Added: 3, Deleted: 1},
		{Path: "internal/patterns/load.go", Status: github.FileModified, Added: 10, Deleted: 2},
	}
	ctx.Partition = PartitionScope{
		Index:  2,
		Count:  3,
		Files:  []string{"README.md", "internal/patterns/load.go"},
		Others: []string{"internal/claude/prompt.go", "internal/claude/prompts_golden_test.go"},
	}
	got := buildReviewPrompt(ctx)
	assertGoldenPrompt(t, "review_partition", got)
	files, partition := strings.Index(got, "## Changed Files"), strings.Index(got, "## Partition 2 of 3")
	if files < 0 || partition < files {
		t.Errorf("want the Changed Files section, then the Partition section; at %d, %d", files, partition)
	}
	if strings.Contains(got, "<partition-files>") {
		t.Error("with a changed-file list the session's own files are the listed ones, so no <partition-files> fence may render")
	}
}

// TestPartitionScopeBlock_DiffSentence pins that the Partition section says
// the diff file holds the partition's files only when the session reads one;
// a session whose diff could not be written runs git diff over the whole pull
// request (decision 142).
func TestPartitionScopeBlock_DiffSentence(t *testing.T) {
	const sentence = "The diff file the scope above names holds the changes to this partition's files only."
	ctx := ReviewContext{Partition: PartitionScope{Index: 2, Count: 2, Files: []string{"b.go"}, Others: []string{"a.go"}}}
	if got := partitionScopeBlock(ctx); strings.Contains(got, sentence) || !strings.Contains(got, "## Partition 2 of 2") {
		t.Errorf("without a diff file the section must render without the diff sentence, got:\n%s", got)
	}
	ctx.Diff = goldenDiff()
	if got := partitionScopeBlock(ctx); !strings.Contains(got, sentence) {
		t.Errorf("with a diff file the section must say it holds the partition's files only, got:\n%s", got)
	}
	if got := partitionScopeBlock(ReviewContext{Diff: goldenDiff()}); got != "" {
		t.Errorf("a session that reviews the whole pull request gets no Partition section, got:\n%s", got)
	}
}

// goldenMetaIssue and goldenSiblingIssues describe the Meta/Sub-Issue
// neighborhood shared by the elaborate and plan "meta" goldens: the source
// issue (#42) is a Sub Issue of Meta Issue #40, which has two other Sub Issues —
// an open follow-up (#43) that already carries an open PR and a draft PR, and a
// closed, already-implemented one (#41) with no open PRs. The PRs exercise the
// <linked-prs> sub-block and its open/draft labels.
func goldenMetaIssue() *github.Issue {
	return &github.Issue{
		Owner:  "planwerk",
		Name:   "planwerk-agent",
		Number: 40,
		Title:  "Lock the prompt surface against drift",
		URL:    "https://github.com/planwerk/planwerk-agent/issues/40",
		Body:   "Split the prompt-safety work into self-contained Sub Issues.\n\n- Golden snapshot tests (this batch)\n- Mutation tests over the goldens (follow-up)",
		State:  "open",
	}
}

func goldenSiblingIssues() []github.Issue {
	return []github.Issue{
		{
			Owner: "planwerk", Name: "planwerk-agent",
			Number: 43,
			Title:  "Add mutation tests for prompt builders",
			URL:    "https://github.com/planwerk/planwerk-agent/issues/43",
			Body:   "Follow-up to the golden tests: ensure the goldens actually fail on meaningful prompt drift.",
			State:  "open",
			LinkedPRs: []github.LinkedPR{
				{Number: 57, Title: "Add mutation testing harness", URL: "https://github.com/planwerk/planwerk-agent/pull/57", State: "open"},
				{Number: 58, Title: "WIP: mutate prompt builders", URL: "https://github.com/planwerk/planwerk-agent/pull/58", State: "open", IsDraft: true},
			},
		},
		{
			Owner: "planwerk", Name: "planwerk-agent",
			Number: 41,
			Title:  "Extract shared prompt blocks",
			URL:    "https://github.com/planwerk/planwerk-agent/issues/41",
			Body:   "Already done: the shared prompt blocks live in components.go.",
			State:  "closed",
		},
	}
}

// goldenSiblingIssuesWithDependencies is goldenSiblingIssues with native
// dependency edges: #41 blocks the source issue (#42) and #43, and #43 is
// blocked by #41 and #42 and blocks a counterpart in another repository. It
// exercises the (this issue) marker and a qualified foreign edge.
func goldenSiblingIssuesWithDependencies() []github.Issue {
	local := func(number int, state string) github.Issue {
		return github.Issue{Owner: "planwerk", Name: "planwerk-agent", Number: number, State: state}
	}
	siblings := goldenSiblingIssues()
	for i := range siblings {
		switch siblings[i].Number {
		case 41:
			siblings[i].Blocking = []github.Issue{local(42, "open"), local(43, "open")}
		case 43:
			siblings[i].BlockedBy = []github.Issue{local(41, "closed"), local(42, "open")}
			siblings[i].Blocking = []github.Issue{{Owner: "acme", Name: "widgets", Number: 7, State: "open"}}
		}
	}
	return siblings
}

func goldenElaborateMetaContext() elaborate.Context {
	ctx := goldenElaborateContext()
	ctx.MetaIssue = goldenMetaIssue()
	ctx.SiblingIssues = goldenSiblingIssues()
	return ctx
}

func TestBuildElaboratePrompt_Golden(t *testing.T) {
	assertGoldenPrompt(t, "elaborate", buildElaboratePrompt(goldenElaborateContext()))
}

// TestBuildElaboratePrompt_Meta_Golden locks the shape when the source issue is
// a Sub Issue: the "## Meta / Sub-Issue Context" section renders the Meta Issue
// and sibling Sub Issues with the cross-issue scoping guidance.
func TestBuildElaboratePrompt_Meta_Golden(t *testing.T) {
	assertGoldenPrompt(t, "elaborate_meta", buildElaboratePrompt(goldenElaborateMetaContext()))
}

func goldenElaborateMetaDepsContext() elaborate.Context {
	ctx := goldenElaborateMetaContext()
	ctx.SiblingIssues = goldenSiblingIssuesWithDependencies()
	return ctx
}

// TestBuildElaboratePrompt_MetaDeps_Golden locks the sibling blocks' Blocked by
// and Blocks lines and the delivery-order bullet that comes with them.
func TestBuildElaboratePrompt_MetaDeps_Golden(t *testing.T) {
	assertGoldenPrompt(t, "elaborate_meta_deps", buildElaboratePrompt(goldenElaborateMetaDepsContext()))
}

func TestBuildElaborateReviewPrompt_Golden(t *testing.T) {
	draft := "## Description\n\nAdd golden files for every prompt builder.\n\n## Acceptance Criteria\n\n- [ ] A golden file exists for every builder\n"
	assertGoldenPrompt(t, "elaborate_review", buildElaborateReviewPrompt(goldenElaborateContext(), draft))
}

func TestBuildAuditPrompt_Golden(t *testing.T) {
	assertGoldenPrompt(t, "audit", buildAuditPrompt(goldenAuditContext()))
}

func TestBuildAnalysisPrompt_Golden(t *testing.T) {
	assertGoldenPrompt(t, "analysis", buildAnalysisPrompt(goldenAnalysisContext()))
}

func TestBuildSyncPrompt_Golden(t *testing.T) {
	assertGoldenPrompt(t, "sync", buildSyncPrompt(goldenSyncContext()))
}

// TestBuildSyncStructurePrompt_Golden locks the sync-structuring prompt: the
// stale/redundant JSON schema and the analysis fence.
func TestBuildSyncStructurePrompt_Golden(t *testing.T) {
	raw := "Entry review_patterns/old.md references internal/db/legacy.go, which no longer exists.\n"
	assertGoldenPrompt(t, "sync_structure", buildSyncStructurePrompt(raw))
}

func goldenCaptureContext() capture.CaptureContext {
	return capture.CaptureContext{
		RepoName:    "planwerk/planwerk-agent",
		IssueNumber: 138,
		BaseBranch:  "main",
		Findings: []report.Finding{
			{
				Title:       "Unescaped untrusted fence",
				Severity:    report.SeverityWarning,
				Pattern:     "adversarial-review",
				File:        "internal/claude/prompt.go",
				Problem:     "An untrusted body can close the fenced block early and smuggle instructions.",
				Action:      "Escape the closing delimiter before injecting the body.",
				CodeSnippet: "fmt.Fprintf(&sb, \"<x>\\n%s\\n</x>\", body)",
			},
		},
		Plan:            "## Implementation Plan (issue #138)\n\n### Summary\n- Escape untrusted fences before injecting them into prompts.",
		ImplementReport: "## Implementation Report (issue #138)\n\n### Deviations from the issue\n- none\n\nSTATUS: DONE",
		Entries: []sync.Entry{
			{Path: "memory/decisions.md", Kind: sync.KindMemory, Raw: "We pin every dependency and never float a version range.\n"},
		},
		Patterns: goldenPatterns(),
	}
}

// TestBuildCapturePrompt_Golden locks the read-only proposal prompt: the two
// knowledge kinds, the quality bar, the dedup-against-entries-and-catalog
// instruction, the "# Review Pattern:" format spec, and the injected
// findings/plan/report/entries as fenced untrusted data.
func TestBuildCapturePrompt_Golden(t *testing.T) {
	assertGoldenPrompt(t, "capture", buildCapturePrompt(goldenCaptureContext()))
}

// TestBuildCaptureStructurePrompt_Golden locks the capture-structuring prompt:
// the patterns/memory JSON schema and the analysis fence.
func TestBuildCaptureStructurePrompt_Golden(t *testing.T) {
	raw := "Propose review_patterns/escape-untrusted-fences.md: the fence-escaping fix recurs.\n"
	assertGoldenPrompt(t, "capture_structure", buildCaptureStructurePrompt(raw))
}

func goldenBootstrapUnitContext() brain.UnitContext {
	return brain.UnitContext{
		RepoName: "planwerk/planwerk-agent",
		Unit: brain.Unit{
			Key:    "issue-138",
			Kind:   brain.KindIssue,
			Title:  "Capture knowledge after an implement run",
			Source: "planwerk/planwerk-agent#138",
			Issue:  138,
			PRs:    []int{141},
		},
		Items: []brain.Item{
			{Kind: brain.ItemIssue, Ref: "#138", Author: "maintainer", Body: "Title: Capture knowledge after an implement run\n\nAn implement run ends with findings nobody keeps."},
			{Kind: brain.ItemIssueComment, Ref: "#138", Author: "contributor", Date: "2026-06-01T10:00:00Z", Body: "The pass must never push on its own."},
			{Kind: brain.ItemPullRequest, Ref: "#141", Author: "contributor", Body: "Title: Add the capture pass\n\nCloses #138"},
			{Kind: brain.ItemReviewThread, Ref: "#141 internal/claude/capture.go:60", Body: "internal/claude/capture.go:60\n\nmaintainer (2026-06-02T09:00:00Z):\nEscape the fence before injecting the finding."},
			{Kind: brain.ItemCommit, Ref: "0123456789ab", Body: "Add the capture pass\n\nThe pass proposes pages and writes nothing."},
		},
		Omitted:  2,
		PagesDir: "/work/.planwerk-brain-sync/pages",
		Index:    "- memory/decisions.md: Pin every dependency | Dependencies are pinned and never float.\n- review_patterns/escape-untrusted-fences.md: Review Pattern: Escape untrusted fences\n",
		Patterns: goldenPatterns(),
	}
}

func goldenBootstrapReviewContext() brain.ReviewContext {
	return brain.ReviewContext{
		UnitContext: goldenBootstrapUnitContext(),
		Proposed: []capture.ProposedPage{
			{
				Path:  "memory/capture-is-propose-only.md",
				Kind:  capture.KindMemory,
				Title: "Capture is propose-only",
				Body:  "# Capture is propose-only\n\n**Summary**: The capture pass proposes wiki pages and never pushes them.\n\nA gated step writes them.",
			},
			{
				Path:     "review_patterns/escape-untrusted-fences.md",
				Kind:     capture.KindPattern,
				Title:    "Escape untrusted fences",
				Body:     "# Review Pattern: Escape untrusted fences\n\n**Review-Area**: security",
				IsUpdate: true,
			},
		},
	}
}

// TestBuildBootstrapUnitPrompt_Golden locks the analysis prompt of `brain
// bootstrap`: the propose-only role, the check against the code, the
// correction and deduplication rules, the page conventions, and the unit's
// items, the working-set index, and the pattern index as fenced data.
func TestBuildBootstrapUnitPrompt_Golden(t *testing.T) {
	assertGoldenPrompt(t, "bootstrap_unit", buildBootstrapUnitPrompt(goldenBootstrapUnitContext()))
}

// TestBuildBootstrapReviewPrompt_Golden locks the page review prompt: the
// three verdicts, the six checks, and the proposed pages beside the unit's
// items.
func TestBuildBootstrapReviewPrompt_Golden(t *testing.T) {
	assertGoldenPrompt(t, "bootstrap_review", buildBootstrapReviewPrompt(goldenBootstrapReviewContext()))
}

// TestBuildBootstrapReviewStructurePrompt_Golden locks the review-structuring
// prompt: the pages JSON schema and the review fence.
func TestBuildBootstrapReviewStructurePrompt_Golden(t *testing.T) {
	raw := "memory/capture-is-propose-only.md: accept.\n"
	assertGoldenPrompt(t, "bootstrap_review_structure", buildBootstrapReviewStructurePrompt(raw))
}

// TestBuildAnalysisPrompt_NoPatterns locks the fallback shape used when no
// patterns are loaded: the prompt MUST still render, without the
// pattern-injection blocks.
func TestBuildAnalysisPrompt_NoPatterns(t *testing.T) {
	assertGoldenPrompt(t, "analysis_no_patterns", buildAnalysisPrompt(propose.AnalysisContext{}))
}

// goldenOutOfScopeEntries returns two rejected-idea entries so the out-of-scope
// block snapshot covers the multi-entry shape and the name-from-heading
// derivation.
func goldenOutOfScopeEntries() []propose.OutOfScopeEntry {
	return []propose.OutOfScopeEntry{
		{Name: "Plugin system", Body: "# Plugin system\n\nA runtime plugin loader was rejected: the pattern catalog is compiled in on purpose."},
		{Name: "Hosted web dashboard", Body: "# Hosted web dashboard\n\nplanwerk-agent is a CLI; a hosted web UI is out of scope."},
	}
}

// TestBuildAnalysisPrompt_OutOfScope locks the "## Out of Scope" block injected
// when the target repo carries a .planwerk/out-of-scope/ knowledge base. The
// empty branch stays covered by analysis.golden.
func TestBuildAnalysisPrompt_OutOfScope(t *testing.T) {
	ctx := goldenAnalysisContext()
	ctx.OutOfScope = goldenOutOfScopeEntries()
	assertGoldenPrompt(t, "analysis_out_of_scope", buildAnalysisPrompt(ctx))
}

// goldenGlossary returns a representative glossary body — a context heading,
// a "## Language" section, and one "**Term**:" / "_Avoid_:" entry — so the
// domain-glossary block snapshots cover the rendered shape, including the
// untrusted-data framing and the <domain-glossary> wrapper.
func goldenGlossary() string {
	return "# Billing\n\n" +
		"The vocabulary for the billing context.\n\n" +
		"## Language\n\n" +
		"**Invoice**: a finalized, immutable statement of charges issued to a customer.\n" +
		"_Avoid_: bill, statement\n"
}

// TestBuildReviewPrompt_Glossary locks the "## Domain Glossary" block injected
// into the review prompt when the target repo commits a glossary. The empty
// branch stays covered by review.golden.
func TestBuildReviewPrompt_Glossary(t *testing.T) {
	ctx := goldenReviewContext()
	ctx.Glossary = goldenGlossary()
	assertGoldenPrompt(t, "review_glossary", buildReviewPrompt(ctx))
}

// TestBuildElaboratePrompt_Glossary locks the domain-glossary block in the
// elaborate prompt. The empty branch stays covered by elaborate.golden.
func TestBuildElaboratePrompt_Glossary(t *testing.T) {
	ctx := goldenElaborateContext()
	ctx.Glossary = goldenGlossary()
	assertGoldenPrompt(t, "elaborate_glossary", buildElaboratePrompt(ctx))
}

// TestBuildAnalysisPrompt_Glossary locks the domain-glossary block in the
// propose analysis prompt. The empty branch stays covered by analysis.golden.
func TestBuildAnalysisPrompt_Glossary(t *testing.T) {
	ctx := goldenAnalysisContext()
	ctx.Glossary = goldenGlossary()
	assertGoldenPrompt(t, "analysis_glossary", buildAnalysisPrompt(ctx))
}

// goldenMemory returns a representative project memory, the shape
// patterns.MaterializeMemory produces from a wiki's memory/ pages: a directory
// and two pages, one with a summary and one without. The project-memory block
// snapshots therefore cover the index form, including the untrusted-data
// framing and the <project-memory-index> wrapper.
func goldenMemory() patterns.MemoryCatalog {
	return patterns.MemoryCatalog{
		Dir: "/tmp/planwerk-agent-memory-golden",
		Pages: []patterns.MemoryPage{
			{
				Name:  "conventions.md",
				Title: "conventions",
				Body:  "All HTTP errors use the Problem Details format.",
			},
			{
				Name:    "pin-every-dependency.md",
				Title:   "Pin every dependency",
				Summary: "Dependencies are pinned to exact versions and never float a version range.",
				Body:    "# Pin every dependency\n\n**Summary**: Dependencies are pinned to exact versions and never float a version range.\n\nA floating range broke the release build twice.",
			},
		},
	}
}

// TestBuildReviewPrompt_Memory locks the "## Project Memory" block injected into
// the review prompt when the target repo's wiki carries memory pages. The empty
// branch stays covered by review.golden.
func TestBuildReviewPrompt_Memory(t *testing.T) {
	ctx := goldenReviewContext()
	ctx.Memory = goldenMemory()
	assertGoldenPrompt(t, "review_memory", buildReviewPrompt(ctx))
}

// TestBuildReviewPrompt_MemoryBodies locks the fallback form of the
// project-memory block: a memory whose directory could not be written is
// carried as page bodies in <project-memory> tags. The block is shared, so the
// review prompt stands in for the other readers.
func TestBuildReviewPrompt_MemoryBodies(t *testing.T) {
	ctx := goldenReviewContext()
	ctx.Memory = patterns.MemoryCatalog{Pages: goldenMemory().Pages}
	assertGoldenPrompt(t, "review_memory_bodies", buildReviewPrompt(ctx))
}

// TestBuildAuditPrompt_Memory locks the project-memory block in the audit
// prompt. The empty branch stays covered by audit.golden.
func TestBuildAuditPrompt_Memory(t *testing.T) {
	ctx := goldenAuditContext()
	ctx.Memory = goldenMemory()
	assertGoldenPrompt(t, "audit_memory", buildAuditPrompt(ctx))
}

// TestBuildAnalysisPrompt_Memory locks the project-memory block in the propose
// analysis prompt. The empty branch stays covered by analysis.golden.
func TestBuildAnalysisPrompt_Memory(t *testing.T) {
	ctx := goldenAnalysisContext()
	ctx.Memory = goldenMemory()
	assertGoldenPrompt(t, "analysis_memory", buildAnalysisPrompt(ctx))
}

// TestBuildPlanPrompt_Memory locks the project-memory block in the planning
// prompt. The empty branch stays covered by plan.golden.
func TestBuildPlanPrompt_Memory(t *testing.T) {
	ctx := goldenImplementContext()
	ctx.Memory = goldenMemory()
	assertGoldenPrompt(t, "plan_memory", BuildPlanPrompt(ctx))
}

// TestBuildElaboratePrompt_Memory locks the project-memory block in the
// elaboration prompt, directly after the review-pattern section. The empty
// branch stays covered by elaborate.golden.
func TestBuildElaboratePrompt_Memory(t *testing.T) {
	ctx := goldenElaborateContext()
	ctx.Memory = goldenMemory()
	assertGoldenPrompt(t, "elaborate_memory", buildElaboratePrompt(ctx))
}

// TestBuildElaborateReviewPrompt_CarriesNoMemory locks the reviewer prompt as
// the one elaborate prompt without the project memory: the reviewer scores
// executability and reads neither the pattern catalog nor the memory.
func TestBuildElaborateReviewPrompt_CarriesNoMemory(t *testing.T) {
	ctx := goldenElaborateContext()
	ctx.Memory = goldenMemory()
	got := buildElaborateReviewPrompt(ctx, "## Description\n\nA draft.\n")
	for _, absent := range []string{"## Project Memory", "<project-memory", ctx.Memory.Dir} {
		if strings.Contains(got, absent) {
			t.Errorf("the reviewer prompt must not carry %q", absent)
		}
	}
}

// TestBuildFixPrompt_Memory locks the project-memory block in the fix prompt,
// directly after the review-pattern section. The empty branch stays covered by
// fix.golden.
func TestBuildFixPrompt_Memory(t *testing.T) {
	ctx := goldenFixContext()
	ctx.Memory = goldenMemory()
	assertGoldenPrompt(t, "fix_memory", BuildFixPrompt(ctx))
}

// TestBuildFixPrompt_MemoryBodies covers a fix iteration whose memory
// directory could not be written (MaterializeMemory failed with "creating the
// project memory directory"): the prompt carries the page bodies in
// <project-memory> tags and names no directory.
func TestBuildFixPrompt_MemoryBodies(t *testing.T) {
	ctx := goldenFixContext()
	ctx.Memory = patterns.MemoryCatalog{Pages: goldenMemory().Pages}
	got := BuildFixPrompt(ctx)
	for _, want := range []string{"## Project Memory", "<project-memory>\n", "A floating range broke the release build twice."} {
		if !strings.Contains(got, want) {
			t.Errorf("the fix prompt must carry %q in the bodies form", want)
		}
	}
	if strings.Contains(got, "<project-memory-index>") {
		t.Error("a memory without a directory must not render the index form")
	}
}

// TestBuildAddressPrompt_Memory locks the project-memory block in the address
// prompt, directly after the review-pattern section. The empty branch stays
// covered by address.golden.
func TestBuildAddressPrompt_Memory(t *testing.T) {
	ctx := goldenAddressContext()
	ctx.Memory = goldenMemory()
	assertGoldenPrompt(t, "address_memory", BuildAddressPrompt(ctx))
}

// goldenBrain returns the search surface of a run with the brain on: the
// command of an installed binary for acme/widgets, the end of the last sync,
// and the mirror's revision.
func goldenBrain() search.Surface {
	return search.Surface{
		Command:  "/usr/local/bin/planwerk-agent brain search acme/widgets",
		SyncedAt: "2026-10-02T09:00:00Z",
		Revision: "2026-10-01T08:00:00Z@1a2b3c4d5e6f70819293a4b5c6d7e8f901234567",
	}
}

// assertBrainFollowsMemory checks that the search block of goldenBrain stands
// directly after the project memory block of goldenMemory in prompt.
func assertBrainFollowsMemory(t *testing.T, prompt string) {
	t.Helper()
	if !strings.Contains(prompt, projectMemoryBlock(goldenMemory())+brainSearchBlock(goldenBrain())) {
		t.Error("the Project History Search block must directly follow the Project Memory block")
	}
}

// TestBuildReviewPrompt_Brain locks the "## Project History Search" block in
// the review prompt of a run with the brain on. The branch without the block
// stays covered by review.golden and review_memory.golden.
func TestBuildReviewPrompt_Brain(t *testing.T) {
	ctx := goldenReviewContext()
	ctx.Memory, ctx.Brain = goldenMemory(), goldenBrain()
	got := buildReviewPrompt(ctx)
	assertGoldenPrompt(t, "review_brain", got)
	assertBrainFollowsMemory(t, got)
}

// TestBuildAuditPrompt_Brain locks the search block in the audit prompt.
func TestBuildAuditPrompt_Brain(t *testing.T) {
	ctx := goldenAuditContext()
	ctx.Memory, ctx.Brain = goldenMemory(), goldenBrain()
	got := buildAuditPrompt(ctx)
	assertGoldenPrompt(t, "audit_brain", got)
	assertBrainFollowsMemory(t, got)
}

// TestBuildAnalysisPrompt_Brain locks the search block in the propose analysis
// prompt.
func TestBuildAnalysisPrompt_Brain(t *testing.T) {
	ctx := goldenAnalysisContext()
	ctx.Memory, ctx.Brain = goldenMemory(), goldenBrain()
	got := buildAnalysisPrompt(ctx)
	assertGoldenPrompt(t, "analysis_brain", got)
	assertBrainFollowsMemory(t, got)
}

// TestBuildPlanPrompt_Brain locks the search block in the planning prompt.
func TestBuildPlanPrompt_Brain(t *testing.T) {
	ctx := goldenImplementContext()
	ctx.Memory, ctx.Brain = goldenMemory(), goldenBrain()
	got := BuildPlanPrompt(ctx)
	assertGoldenPrompt(t, "plan_brain", got)
	assertBrainFollowsMemory(t, got)
}

// TestBuildElaboratePrompt_Brain locks the search block in the elaboration
// prompt.
func TestBuildElaboratePrompt_Brain(t *testing.T) {
	ctx := goldenElaborateContext()
	ctx.Memory, ctx.Brain = goldenMemory(), goldenBrain()
	got := buildElaboratePrompt(ctx)
	assertGoldenPrompt(t, "elaborate_brain", got)
	assertBrainFollowsMemory(t, got)
}

// TestBrainSearchBlock_OnlyInThePromptsOfTheSessionsThatSearch locks the two
// prompts a context with a surface must leave alone: the implement prompt,
// whose session edits and receives the plan, and the elaboration reviewer's,
// which scores a draft.
func TestBrainSearchBlock_OnlyInThePromptsOfTheSessionsThatSearch(t *testing.T) {
	const heading = "## Project History Search"
	implCtx := goldenImplementContext()
	implCtx.Brain = goldenBrain()
	if got := BuildImplementPrompt(implCtx); strings.Contains(got, heading) || strings.Contains(got, implCtx.Brain.Command) {
		t.Error("the implement prompt must not carry the search block")
	}
	elabCtx := goldenElaborateContext()
	elabCtx.Brain = goldenBrain()
	if got := buildElaborateReviewPrompt(elabCtx, "## Description\n\nA draft.\n"); strings.Contains(got, heading) || strings.Contains(got, elabCtx.Brain.Command) {
		t.Error("the elaboration reviewer prompt must not carry the search block")
	}
}

// goldenDomains is a deterministic .planwerk/domains.md override, deliberately
// unlike the embedded default so a golden that silently fell back to the default
// list is visible as one.
func goldenDomains() string {
	return "- **Tenancy** — the change reads or writes data another tenant can see. Name the scoping predicate.\n" +
		"- **Clock** — the change depends on wall-clock time or a time zone. Name the fixed instant the tests pin.\n"
}

// TestBuildPlanPrompt_Domains locks the "## Domain Sweep" block when the target
// repo overrides the list via .planwerk/domains.md. The embedded-default branch
// is covered by plan.golden, which renders the sweep unconditionally — unlike
// the glossary and memory blocks, an absent override does not remove it.
func TestBuildPlanPrompt_Domains(t *testing.T) {
	ctx := goldenImplementContext()
	ctx.Domains = goldenDomains()
	assertGoldenPrompt(t, "plan_domains", BuildPlanPrompt(ctx))
}

// TestBuildElaboratePrompt_Domains locks the same override in the elaboration
// prompt, whose landing sentence differs from the plan's. The default branch is
// covered by elaborate.golden.
func TestBuildElaboratePrompt_Domains(t *testing.T) {
	ctx := goldenElaborateContext()
	ctx.Domains = goldenDomains()
	assertGoldenPrompt(t, "elaborate_domains", buildElaboratePrompt(ctx))
}

// TestBuildGlossaryPrompt_Golden locks the EMIT-stage glossary-generation
// prompt: the CONTEXT-FORMAT schema, the inclusion rules (be opinionated, only
// context-specific terms), and the "output the Markdown only" tail.
func TestBuildGlossaryPrompt_Golden(t *testing.T) {
	ctx := glossary.GenerateContext{RepoName: "planwerk/planwerk-agent"}
	assertGoldenPrompt(t, "glossary_prompt", buildGlossaryPrompt(ctx))
}

func TestBuildAdversarialPrompt_Golden(t *testing.T) {
	assertGoldenPrompt(t, "adversarial", buildAdversarialPrompt("develop", "", goldenDiff(), nil, 0))
}

// TestBuildAdversarialPrompt_DiffExclusions locks the finder scope lines of a
// run under --diff-exclusions, which every diff-scoped finder shares through
// diffScopeLines (decision 137).
func TestBuildAdversarialPrompt_DiffExclusions(t *testing.T) {
	assertGoldenPrompt(t, "adversarial_diff_excluded", buildAdversarialPrompt("develop", "", goldenExcludedDiff(), nil, 0))
}

// TestBuildAdversarialPrompt_Patterns_Golden locks the adversarial prompt when
// the finder is grounded in the project review-pattern catalog: the
// <review-patterns> block appears with its grounding-not-widening framing.
func TestBuildAdversarialPrompt_Patterns_Golden(t *testing.T) {
	assertGoldenPrompt(t, "adversarial_patterns", buildAdversarialPrompt("develop", "", goldenDiff(), goldenPatterns(), 0))
}

func TestBuildCompliancePrompt_Golden(t *testing.T) {
	assertGoldenPrompt(t, "compliance", buildCompliancePrompt("develop", goldenDiff(), goldenFeature()))
}

func TestBuildCoveragePrompt_Golden(t *testing.T) {
	assertGoldenPrompt(t, "coverage", buildCoveragePrompt("develop"))
}

func goldenImplementContext() implement.Context {
	return implement.Context{
		Patterns:     goldenPatterns(),
		Catalog:      goldenCatalog(),
		MaxPatterns:  0,
		Skills:       goldenSkills(),
		RepoFullName: "planwerk/planwerk-agent",
		IssueNumber:  42,
		IssueTitle:   "Add snapshot tests for prompt builders",
		IssueBody:    "## Description\n\nLock the prompt surface with golden files so drift shows up in PR diffs.\n\n## Acceptance Criteria\n- Golden file exists for every builder\n",
		IssueURL:     "https://github.com/planwerk/planwerk-agent/issues/42",
		IssueState:   "open",
	}
}

func TestBuildImplementPrompt_Golden(t *testing.T) {
	assertGoldenPrompt(t, "implement", BuildImplementPrompt(goldenImplementContext()))
}

// TestBuildImplementPrompt_StyleGuide locks the "## Documentation Style Guide"
// block injected into the implement prompt when the target repo commits a
// STYLE_GUIDE.md. The empty branch stays covered by implement.golden.
func TestBuildImplementPrompt_StyleGuide(t *testing.T) {
	ctx := goldenImplementContext()
	ctx.StyleGuidePath = goldenStyleGuidePath
	assertGoldenPrompt(t, "implement_styleguide", BuildImplementPrompt(ctx))
}

// TestBuildImplementPrompt_NoAITrailers locks the "## Commit trailers" block
// for a repository whose rules forbid AI trailers. The empty branch stays
// covered by implement.golden.
func TestBuildImplementPrompt_NoAITrailers(t *testing.T) {
	ctx := goldenImplementContext()
	ctx.AITrailersForbiddenBy = goldenAITrailersForbiddenBy
	assertGoldenPrompt(t, "implement_no_ai_trailers", BuildImplementPrompt(ctx))
}

// TestBuildImplementPromptWithPlan_Golden locks the shape used when a
// planning session preceded the implement session: the plan is embedded
// verbatim and workflow step 3 switches from PLAN to VALIDATE.
func TestBuildImplementPromptWithPlan_Golden(t *testing.T) {
	ctx := goldenImplementContext()
	ctx.Plan = "## Implementation Plan (issue #42)\n\n### Summary\n- Add a golden file per prompt builder and a -update helper.\n\n### Status\nSTATUS: PLAN_READY"
	assertGoldenPrompt(t, "implement_with_plan", BuildImplementPrompt(ctx))
}

// TestBuildImplementPromptOrchestrated_Golden locks the orchestrator-mode
// shape (--implement-worker-model set): the prompt carries the "Orchestrated
// implementation" section, workflow step 5 delegates package by package to the
// implementer agent, and the hard rules gain the never-edit-yourself rule. The
// plan is included because orchestrator mode leans on the plan's
// commit-sequence order for its delegation order.
func TestBuildImplementPromptOrchestrated_Golden(t *testing.T) {
	ctx := goldenImplementContext()
	ctx.Plan = "## Implementation Plan (issue #42)\n\n### Summary\n- Add a golden file per prompt builder and a -update helper.\n\n### Status\nSTATUS: PLAN_READY"
	ctx.WorkerModel = "opus"
	ctx.WorkerEffort = "xhigh"
	assertGoldenPrompt(t, "implement_orchestrated", BuildImplementPrompt(ctx))
}

// TestImplementSystemPromptGolden locks the status contract the implement
// session receives via --append-system-prompt. The text rides every request of
// the session, so it stays well under 10,000 characters.
func TestImplementSystemPromptGolden(t *testing.T) {
	got := ImplementSystemPrompt()
	if n := len(got); n >= 10000 {
		t.Errorf("ImplementSystemPrompt() is %d characters, want under 10,000", n)
	}
	assertGoldenPrompt(t, "implement_system_prompt", got)
}

// TestBuildImplementerAgentPrompt_Golden locks the implementer subagent's
// system prompt — the static half of the --agents definition an orchestrated
// implement session passes to Claude Code. Determinism matters most here:
// the worker sees neither the issue nor the plan, so everything in this golden
// is the entirety of what every delegated work package inherits.
func TestBuildImplementerAgentPrompt_Golden(t *testing.T) {
	assertGoldenPrompt(t, "implementer_agent", buildImplementerAgentPrompt(""))
}

// TestBuildImplementerAgentPrompt_NoAITrailers locks the worker prompt for a
// repository whose rules forbid AI trailers. The empty branch stays covered by
// implementer_agent.golden.
func TestBuildImplementerAgentPrompt_NoAITrailers(t *testing.T) {
	assertGoldenPrompt(t, "implementer_agent_no_ai_trailers", buildImplementerAgentPrompt(goldenAITrailersForbiddenBy))
}

// goldenPlugins is a plugin that ships one skill and a plugin that ships none.
func goldenPlugins() []claudeplugin.Plugin {
	return []claudeplugin.Plugin{
		{Dir: "/plugins/impeccable", Name: "impeccable", Version: "4.7.1", Skills: []claudeplugin.Skill{{Name: "impeccable", Description: "Use when the user wants to design, critique, audit, polish, or harden a frontend interface."}}},
		{Dir: "/plugins/formatter", Name: "formatter"},
	}
}

// TestPluginSessionPrompt_Golden locks the system-prompt section a session
// that edits carries when the operator loaded plugins (decision 154), with a
// skill to list and for plugins that ship none.
func TestPluginSessionPrompt_Golden(t *testing.T) {
	assertGoldenPrompt(t, "plugin_session", pluginSessionPrompt(goldenPlugins()))
	assertGoldenPrompt(t, "plugin_session_hooks_only", pluginSessionPrompt(goldenPlugins()[1:]))
}

// TestDiagramDrawingBlock_Golden locks the subsection a session that edits
// carries after the plugin rules when the diagram-design skill is loaded
// (decision 180).
func TestDiagramDrawingBlock_Golden(t *testing.T) {
	kit := diagramdesign.Kit{SkillDir: "/plugins/diagram-design/skills/diagram-design", Skill: "diagram-design:diagram-design"}
	assertGoldenPrompt(t, "plugin_session_diagrams", diagramDrawingBlock(kit))
}

// TestBuildImplementerAgentPrompt_Plugins_Golden locks the worker prompt of an
// orchestrated implement session that loads plugins: the implementer prompt,
// then the plugin section, since a subagent sees none of the parent's system
// prompt (decision 154).
func TestBuildImplementerAgentPrompt_Plugins_Golden(t *testing.T) {
	raw, err := implementAgentsJSON(implement.Context{WorkerModel: "sonnet"}, goldenPlugins())
	if err != nil {
		t.Fatal(err)
	}
	var defs map[string]agentDefinition
	if err := json.Unmarshal([]byte(raw), &defs); err != nil {
		t.Fatal(err)
	}
	assertGoldenPrompt(t, "implementer_agent_plugins", defs[implementerAgentName].Prompt)
}

// TestBuildSpecialistPrompt_UIDesign_Golden locks the ui specialist's prompt
// with the design section a run adds when the impeccable skill is loaded: the
// reference documents a review reads and two detector leads, one with an
// excerpt cut at maxLeadSnippet (decision 155).
func TestBuildSpecialistPrompt_UIDesign_Golden(t *testing.T) {
	leads := []impeccable.Finding{
		{Rule: "side-tab", Name: "Side-tab accent border", Category: "slop", Severity: "warning", File: "web/card.css", Line: 3, Snippet: "border-left: 4px solid #7c3aed"},
		{Rule: "skipped-heading", Name: "Skipped heading", Category: "quality", Severity: "warning", File: "web/index.html", Snippet: strings.Repeat("h1 followed by h3 with a long heading text ", 6)},
	}
	design := designGuidanceBlock("/tmp/planwerk-agent-impeccable-golden/reference", impeccable.ReviewGuides(), leads)
	assertGoldenPrompt(t, "specialist_ui_design", specialistPrompt("develop", goldenDiff(), specialistByKey(t, "ui"), nil, 0, design))
}

// TestBuildSpecialistPrompt_DiagramGuidance_Golden locks the diagram
// specialist's prompt with the section a run adds when the diagram-design
// skill is loaded: the reference documents a review reads, the type
// references, and two checker leads, one with a report cut at
// maxDiagramLeadMessage (decision 179).
func TestBuildSpecialistPrompt_DiagramGuidance_Golden(t *testing.T) {
	leads := []diagramdesign.Finding{
		{Check: diagramdesign.SelfCheck, File: "docs/diagrams/flow.html", Message: "svg 1 needs role=img"},
		{Check: diagramdesign.VerifyGeometry, File: "docs/diagrams/flow.html", Line: 84, Message: "connector <line 168,272 -> 220,999> has a diagonal segment " + strings.Repeat("168,272 -> 220,999 ", 14)},
	}
	guidance := diagramGuidanceBlock("/tmp/planwerk-agent-diagram-design-golden/references", diagramdesign.ReviewGuides(), true, leads)
	assertGoldenPrompt(t, "specialist_diagram_guidance", specialistPrompt("develop", goldenDiff(), specialistByKey(t, "diagram"), nil, 0, guidance))
}

// TestBuildImplementPromptResume_Golden locks the shape used when an earlier
// aborted run left commits on the branch: a "Resuming a partial implementation"
// section lists them, embeds the stopped session's last account (its progress
// note or partial report, recovered from the issue), and workflow step 4 stays
// on the existing branch instead of creating a fresh one.
func TestBuildImplementPromptResume_Golden(t *testing.T) {
	ctx := goldenImplementContext()
	ctx.Resume = &implement.ResumeContext{
		Branch: "implement/issue-42-golden-tests",
		Commits: []github.Commit{
			{SHA: "abc1234def5678", Subject: "Add golden helper and -update flag"},
			{SHA: "0f1e2d3c4b5a69", Subject: "Snapshot the review prompt builder"},
		},
		PriorReport: "Verified so far: go test ./... green, golangci-lint clean.\nOutstanding: the envtest integration run exceeded the foreground cap.",
	}
	assertGoldenPrompt(t, "implement_resume", BuildImplementPrompt(ctx))
}

// TestBuildImplementPrompt_ResumeSection locks the resume block's essentials: it
// appears only with a resume context, lists the already-present commits by short
// SHA, keeps the session on the existing branch, and — in a fresh prompt —
// mandates the resumable branch-name prefix that detection keys on.
func TestBuildImplementPrompt_ResumeSection(t *testing.T) {
	fresh := BuildImplementPrompt(goldenImplementContext())
	if strings.Contains(fresh, "Resuming a partial implementation") {
		t.Error("fresh implement prompt should not carry the resume section")
	}
	if !strings.Contains(fresh, `MUST begin with "implement/issue-42-"`) {
		t.Error("implement prompt should mandate the resumable branch-name prefix")
	}

	ctx := goldenImplementContext()
	ctx.Resume = &implement.ResumeContext{
		Branch:  "implement/issue-42-foo",
		Commits: []github.Commit{{SHA: "abc1234def", Subject: "Add scaffolding"}},
	}
	got := BuildImplementPrompt(ctx)
	for _, want := range []string{
		"## Resuming a partial implementation",
		"STAY on the existing feature branch `implement/issue-42-foo`",
		"abc1234 Add scaffolding",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("resume prompt missing %q", want)
		}
	}
	if strings.Contains(got, "<previous-session-account>") {
		t.Error("resume prompt without a PriorReport should not carry the account block")
	}

	ctx.Resume.PriorReport = "Outstanding: the envtest run."
	withAccount := BuildImplementPrompt(ctx)
	for _, want := range []string{
		"<previous-session-account>\nOutstanding: the envtest run.\n</previous-session-account>",
		"Treat it as your map, not as truth",
	} {
		if !strings.Contains(withAccount, want) {
			t.Errorf("resume prompt with an account missing %q", want)
		}
	}
}

func goldenPlanMetaContext() implement.Context {
	ctx := goldenImplementContext()
	ctx.MetaIssue = goldenMetaIssue()
	ctx.SiblingIssues = goldenSiblingIssues()
	return ctx
}

func TestBuildPlanPrompt_Golden(t *testing.T) {
	assertGoldenPrompt(t, "plan", BuildPlanPrompt(goldenImplementContext()))
}

// TestBuildPlanPrompt_Meta_Golden locks the shape when the issue being planned
// is a Sub Issue: BuildPlanPrompt renders the "## Meta / Sub-Issue Context"
// section so the planning session scopes to this issue's slice and references
// siblings for adjacent parts.
func TestBuildPlanPrompt_Meta_Golden(t *testing.T) {
	assertGoldenPrompt(t, "plan_meta", BuildPlanPrompt(goldenPlanMetaContext()))
}

func goldenPlanMetaDepsContext() implement.Context {
	ctx := goldenPlanMetaContext()
	ctx.SiblingIssues = goldenSiblingIssuesWithDependencies()
	return ctx
}

// TestBuildPlanPrompt_MetaDeps_Golden locks the planning prompt's rendering of
// the siblings' native dependency edges and the delivery-order bullet.
func TestBuildPlanPrompt_MetaDeps_Golden(t *testing.T) {
	assertGoldenPrompt(t, "plan_meta_deps", BuildPlanPrompt(goldenPlanMetaDepsContext()))
}

// goldenReviewedPlan is the plan the plan-review and plan-revision goldens
// judge and revise; it is the plan TestBuildImplementPromptWithPlan_Golden
// embeds.
const goldenReviewedPlan = "## Implementation Plan (issue #42)\n\n### Summary\n- Add a golden file per prompt builder and a -update helper.\n\n### Status\nSTATUS: PLAN_READY"

// TestBuildPlanReviewPrompt_Golden locks the plan reviewer's prompt: the issue
// and the plan fenced as data, the nine checks, the rubric, and the JSON shape.
func TestBuildPlanReviewPrompt_Golden(t *testing.T) {
	assertGoldenPrompt(t, "plan_review", buildPlanReviewPrompt(goldenImplementContext(), goldenReviewedPlan))
}

// TestBuildPlanReviewPrompt_RendersRelations locks that the reviewer judges a
// Sub Issue's plan against its Meta Issue and siblings, as the planner wrote it.
func TestBuildPlanReviewPrompt_RendersRelations(t *testing.T) {
	if got := buildPlanReviewPrompt(goldenPlanMetaContext(), goldenReviewedPlan); !strings.Contains(got, "## Meta / Sub-Issue Context") {
		t.Errorf("the plan review prompt of a Sub Issue carries no Meta / Sub-Issue context:\n%s", got)
	}
}

// TestBuildPlanReviewPrompt_SaysItRunsUnattended locks the sentence that keeps
// the reviewer from ending on a question or on prose: the session runs without
// --json-schema, and a reply that carries no JSON makes the run implement the
// plan unreviewed.
func TestBuildPlanReviewPrompt_SaysItRunsUnattended(t *testing.T) {
	got := buildPlanReviewPrompt(goldenImplementContext(), goldenReviewedPlan)
	want := unattendedSessionLine("A question only a human can settle is a gap: name the decision the plan leaves open.", "the JSON object below")
	if !strings.Contains(got, want) {
		t.Errorf("the plan review prompt does not say that it runs unattended:\n%s", got)
	}
}

// TestBuildPlanPrompt_Revision_Golden locks the "## Revising a Prior Plan"
// block of the one re-plan a plan review below the bar triggers.
func TestBuildPlanPrompt_Revision_Golden(t *testing.T) {
	ctx := goldenImplementContext()
	ctx.PriorPlan = goldenReviewedPlan
	ctx.PlanReviewGaps = []string{"Test Plan: no test exercises the -update flag's write error"}
	ctx.PlanReviewTarget = "A 10 names a test for every Acceptance Criterion."
	assertGoldenPrompt(t, "plan_revision", BuildPlanPrompt(ctx))
}

// TestBuildPlanPrompt_RevisionOmitsEmptyParts locks that the revision block
// writes only the parts the review gave, and none at all without a prior plan.
func TestBuildPlanPrompt_RevisionOmitsEmptyParts(t *testing.T) {
	ctx := goldenImplementContext()
	ctx.PriorPlan = goldenReviewedPlan
	got := BuildPlanPrompt(ctx)
	if !strings.Contains(got, "## Revising a Prior Plan") || !strings.Contains(got, "<prior-plan>") {
		t.Fatalf("a prior plan rendered no revision block:\n%s", got)
	}
	for _, absent := range []string{"Gaps to close:", "What a 10/10 plan would look like:", "the reviewer's verdict on the previous plan"} {
		if strings.Contains(got, absent) {
			t.Errorf("a revision without gaps or target rendered %q", absent)
		}
	}
	if !strings.Contains(got, "It is the previous plan.") {
		t.Errorf("a revision without gaps or target does not name its one fence as the previous plan:\n%s", got)
	}

	ctx.PriorPlan = " \n\t"
	if got := BuildPlanPrompt(ctx); strings.Contains(got, "## Revising a Prior Plan") {
		t.Errorf("a whitespace-only prior plan rendered a revision block")
	}
}

// TestBuildSimplifyFindPrompt_Golden locks the read-only ponytail-style finder
// prompt: the decision ladder, the delete-list framing, and the hard guardrail
// that keeps validation/error-handling/security/accessibility/tests off the
// flag list.
func TestBuildSimplifyFindPrompt_Golden(t *testing.T) {
	assertGoldenPrompt(t, "simplify_find", buildSimplifyFindPrompt("develop", goldenDiff()))
}

func goldenSimplifyApplyContext() implement.SimplifyApplyContext {
	return implement.SimplifyApplyContext{
		RepoFullName: "planwerk/planwerk-agent",
		BaseBranch:   "main",
		Findings: []report.Finding{
			{
				Severity:    report.SeverityWarning,
				Title:       "Single-implementation interface adds indirection",
				File:        "internal/claude/runner.go",
				Problem:     "Runner is an interface with one implementation and no test mocks.",
				Action:      "Drop the interface; call the concrete *Client directly.",
				CodeSnippet: "type Runner interface {\n\tRun(dir string) error\n}",
			},
		},
		Patterns:    goldenPatterns(),
		Catalog:     goldenCatalog(),
		MaxPatterns: 0,
	}
}

// TestBuildSimplifyApplyPrompt_Golden locks the apply prompt: the findings
// delete-list, the hard guardrail, and the fold/autosquash steps that fold each
// removal into the commit it belongs to on the local branch (no push).
func TestBuildSimplifyApplyPrompt_Golden(t *testing.T) {
	assertGoldenPrompt(t, "simplify_apply", BuildSimplifyApplyPrompt(goldenSimplifyApplyContext()))
}

func goldenReviewApplyContext() implement.ReviewApplyContext {
	return implement.ReviewApplyContext{
		RepoFullName: "planwerk/planwerk-agent",
		BaseBranch:   "main",
		Findings: []report.Finding{
			{
				Severity:     report.SeverityCritical,
				Title:        "Unparameterized SQL query allows injection",
				File:         "internal/store/query.go",
				Problem:      "User input is concatenated straight into the SQL string.",
				SuggestedFix: "Use a parameterized query with bind variables instead of string concatenation.",
				CodeSnippet:  "db.Query(\"SELECT * FROM users WHERE name = '\" + name + \"'\")",
			},
		},
		Patterns:    goldenPatterns(),
		Catalog:     goldenCatalog(),
		MaxPatterns: 0,
	}
}

// TestBuildReviewApplyPrompt_Golden locks the review-apply prompt: the findings
// fix-list, the regression-test requirement, and the fold/autosquash steps that
// fold each fix into the commit it belongs to on the local branch (no push).
func TestBuildReviewApplyPrompt_Golden(t *testing.T) {
	assertGoldenPrompt(t, "review_apply", BuildReviewApplyPrompt(goldenReviewApplyContext()))
}

func goldenFinalizeContext() implement.FinalizeContext {
	return implement.FinalizeContext{
		RepoFullName:         "planwerk/planwerk-agent",
		IssueNumber:          42,
		IssueTitle:           "Add snapshot tests for prompt builders",
		ImplementationReport: "## Implementation Report (issue #42)\n\nDONE — golden tests cover every builder.\n\n### Deviations from the issue\n- none\n### Noticed but not touching\n- none\n### Status\nSTATUS: DONE",
	}
}

// TestBuildFinalizePrompt_Golden locks the finalize prompt: the session resolves
// the base branch and change set itself, pushes the branch, and opens the draft
// PR with the mandatory "Closes #N" link — and opens nothing when the branch
// carries no commits. Finalize only runs for a complete implementation (a
// PARTIAL run persists its branch and aborts first), so there is no non-closing
// variant.
func TestBuildFinalizePrompt_Golden(t *testing.T) {
	assertGoldenPrompt(t, "finalize", BuildFinalizePrompt(goldenFinalizeContext()))
}

// TestBuildFinalizePrompt_NoAITrailers locks the footer's reason in a
// repository that forbids AI attribution in commits: the footer cannot mirror a
// trailer no commit carries (decision 150).
func TestBuildFinalizePrompt_NoAITrailers(t *testing.T) {
	ctx := goldenFinalizeContext()
	ctx.AITrailersForbiddenBy = "AGENTS.md"
	got := BuildFinalizePrompt(ctx)
	if strings.Contains(got, "This mirrors the Assisted-by commit trailer.") {
		t.Errorf("the finalize footer names a trailer the repository forbids:\n%s", got)
	}
	if !strings.Contains(got, "this footer is where the assistance is disclosed") {
		t.Errorf("the finalize footer does not say where the assistance is disclosed:\n%s", got)
	}
}

func goldenFixContext() fix.Context {
	return fix.Context{
		RepoFullName:  "planwerk/planwerk-agent",
		PRNumber:      42,
		PRTitle:       "Add the snapshot tests",
		HeadBranch:    "feat/snapshot-tests",
		BaseBranch:    "main",
		HeadSHA:       "abc1234def5678",
		Iteration:     2,
		MaxIterations: 5,
		PriorReport:   "## Fix Report (iteration 1)\n\nDONE_WITH_CONCERNS — widened the retry window; the test still fails in CI.\n\n### Status\nSTATUS: DONE_WITH_CONCERNS",
		FailedChecks: []fix.FailedCheck{
			{
				Name:          "test",
				Conclusion:    "failure",
				HTMLURL:       "https://github.com/planwerk/planwerk-agent/actions/runs/99",
				OutputTitle:   "1 failing test",
				OutputSummary: "--- FAIL: TestParse",
				Logs:          "--- FAIL: TestParse (0.00s)\n    parse_test.go:12: got 1, want 2\nFAIL",
				WorkflowRunID: 99,
			},
		},
		Patterns:      goldenPatterns(),
		Catalog:       goldenCatalog(),
		MaxPatterns:   0,
		Skills:        goldenSkills(),
		ChangedSkills: []string{"deploy"},
		Fixup:         true,
	}
}

// TestBuildFixPrompt_Golden locks the default fix prompt: each change is folded
// into the commit it belongs to (git commit --fixup + git rebase --autosquash)
// and published with git push --force-with-lease. This is independent of
// --local — the same fixup strategy is the default in temp-dir and local runs.
func TestBuildFixPrompt_Golden(t *testing.T) {
	assertGoldenPrompt(t, "fix", BuildFixPrompt(goldenFixContext()))
}

// TestBuildFixPrompt_StyleGuide locks the documentation-style-guide block in
// the fix prompt. The empty branch stays covered by fix.golden.
func TestBuildFixPrompt_StyleGuide(t *testing.T) {
	ctx := goldenFixContext()
	ctx.StyleGuidePath = goldenStyleGuidePath
	assertGoldenPrompt(t, "fix_styleguide", BuildFixPrompt(ctx))
}

// TestBuildFixPrompt_NoAITrailers locks the trailer block and the standalone
// commit command of the fold for a repository whose rules forbid AI trailers.
// The empty branch stays covered by fix.golden.
func TestBuildFixPrompt_NoAITrailers(t *testing.T) {
	ctx := goldenFixContext()
	ctx.AITrailersForbiddenBy = goldenAITrailersForbiddenBy
	assertGoldenPrompt(t, "fix_no_ai_trailers", BuildFixPrompt(ctx))
}

// TestBuildFixPrompt_NoFixup_Golden locks the --no-fixup fix prompt: a single
// on-top follow-up commit, a normal push, and the "NEVER force-push" hard rule.
func TestBuildFixPrompt_NoFixup_Golden(t *testing.T) {
	ctx := goldenFixContext()
	ctx.Fixup = false
	assertGoldenPrompt(t, "fix_no_fixup", BuildFixPrompt(ctx))
}

func goldenBareFixContext() fix.BareContext {
	return fix.BareContext{
		RepoFullName: "planwerk/planwerk-agent",
		PRNumber:     42,
		BaseBranch:   "main",
		TechTags:     []string{"go"},
		PatternCatalog: []patterns.CatalogReference{
			{
				Name:       "Hardcoded secrets",
				Severity:   "CRITICAL",
				Category:   "design-principle",
				ReviewArea: "security",
				URL:        "https://raw.githubusercontent.com/planwerk/planwerk-agent/main/internal/patterns/patterns/hardcoded-secrets.md",
			},
		},
		BundledURLBase: "https://raw.githubusercontent.com/planwerk/planwerk-agent/main/internal/patterns/patterns",
		Fixup:          true,
	}
}

// TestBuildBareFixPrompt_Golden locks the portable self-contained fix prompt for
// the default fixup strategy: discover the base branch, fold via
// fixup/autosquash, and publish with git push --force-with-lease.
func TestBuildBareFixPrompt_Golden(t *testing.T) {
	assertGoldenPrompt(t, "fix_bare", BuildBareFixPrompt(goldenBareFixContext()))
}

// TestBuildBareFixPrompt_NoFixup_Golden locks the --no-fixup bare prompt: a
// single on-top follow-up commit and a normal push.
func TestBuildBareFixPrompt_NoFixup_Golden(t *testing.T) {
	ctx := goldenBareFixContext()
	ctx.Fixup = false
	assertGoldenPrompt(t, "fix_bare_no_fixup", BuildBareFixPrompt(ctx))
}

func goldenAddressContext() address.Context {
	return address.Context{
		RepoFullName: "planwerk/planwerk-agent",
		PRNumber:     42,
		PRTitle:      "Add the snapshot tests",
		HeadBranch:   "feat/snapshot-tests",
		BaseBranch:   "main",
		Threads: []github.ReviewThread{
			{
				ID:       "PRRT_kwDOAbc123",
				Path:     "internal/claude/runner.go",
				Line:     42,
				DiffHunk: "@@ -40,3 +40,3 @@\n-\trunClaude(dir, prompt)\n+\trunSession(dir, prompt)",
				Comments: []github.ReviewThreadComment{
					{Author: "reviewer", Body: "This should call runSession, not runClaude.", CreatedAt: "2026-06-01T10:00:00Z"},
					{Author: "author", Body: "Will fix.", CreatedAt: "2026-06-01T11:00:00Z"},
				},
			},
		},
		OneCommitPerThread: true,
		Patterns:           goldenPatterns(),
		Catalog:            goldenCatalog(),
		MaxPatterns:        0,
		Skills:             goldenSkills(),
	}
}

func goldenBareAddressContext() address.BareContext {
	return address.BareContext{
		RepoFullName: "planwerk/planwerk-agent",
		PRNumber:     42,
		BaseBranch:   "main",
		TechTags:     []string{"go"},
		PatternCatalog: []patterns.CatalogReference{
			{
				Name:       "Hardcoded secrets",
				Severity:   "CRITICAL",
				Category:   "design-principle",
				ReviewArea: "security",
				URL:        "https://raw.githubusercontent.com/planwerk/planwerk-agent/main/internal/patterns/patterns/hardcoded-secrets.md",
			},
			{
				Name:       "Wrap errors",
				Severity:   "WARNING",
				Category:   "technology",
				ReviewArea: "error-handling",
				LocalPath:  ".planwerk/review_patterns/wrap-errors.md",
			},
		},
		HasRepoLocalRefs: true,
		BundledURLBase:   "https://raw.githubusercontent.com/planwerk/planwerk-agent/main/internal/patterns/patterns",
	}
}

// TestBuildAddressPrompt_Golden locks the per-thread address prompt: address
// the thread, commit one focused follow-up commit, never push.
func TestBuildAddressPrompt_Golden(t *testing.T) {
	assertGoldenPrompt(t, "address", BuildAddressPrompt(goldenAddressContext()))
}

// TestBuildAddressPrompt_StyleGuide locks the documentation-style-guide block
// in the address prompt. The empty branch stays covered by address.golden.
func TestBuildAddressPrompt_StyleGuide(t *testing.T) {
	ctx := goldenAddressContext()
	ctx.StyleGuidePath = goldenStyleGuidePath
	assertGoldenPrompt(t, "address_styleguide", BuildAddressPrompt(ctx))
}

// TestBuildAddressPrompt_NoAITrailers locks the trailer block and the
// per-thread commit command for a repository whose rules forbid AI trailers.
// The empty branch stays covered by address.golden.
func TestBuildAddressPrompt_NoAITrailers(t *testing.T) {
	ctx := goldenAddressContext()
	ctx.AITrailersForbiddenBy = goldenAITrailersForbiddenBy
	assertGoldenPrompt(t, "address_no_ai_trailers", BuildAddressPrompt(ctx))
}

// TestBuildAddressPrompt_Aggregate_Golden locks the aggregate variant: fold
// every selected thread into one commit.
func TestBuildAddressPrompt_Aggregate_Golden(t *testing.T) {
	ctx := goldenAddressContext()
	ctx.OneCommitPerThread = false
	assertGoldenPrompt(t, "address_aggregate", BuildAddressPrompt(ctx))
}

// TestBuildBareAddressPrompt_Golden locks the portable self-contained prompt.
func TestBuildBareAddressPrompt_Golden(t *testing.T) {
	assertGoldenPrompt(t, "address_bare", BuildBareAddressPrompt(goldenBareAddressContext()))
}

func goldenRebaseConflictContext() rebase.ConflictContext {
	return rebase.ConflictContext{
		RepoFullName:    "planwerk/planwerk-agent",
		PRNumber:        42,
		Onto:            "main",
		HeadBranch:      "feat/snapshot-tests",
		Commit:          github.Commit{SHA: "abc1234def5678", Subject: "Add the snapshot helper"},
		ConflictedFiles: []string{"internal/claude/runner.go", "internal/claude/runner_test.go"},
		Patterns:        goldenPatterns(),
		Catalog:         goldenCatalog(),
		MaxPatterns:     0,
	}
}

func goldenRebaseAnalysisContext() rebase.AnalysisContext {
	return rebase.AnalysisContext{
		RepoFullName:    "planwerk/planwerk-agent",
		PRNumber:        42,
		Onto:            "main",
		RebasedCommits:  []github.Commit{{SHA: "1111111aaaa", Subject: "Add the snapshot helper"}, {SHA: "2222222bbbb", Subject: "Wire the helper into the runner"}},
		UpstreamCommits: []github.Commit{{SHA: "9999999zzzz", Subject: "Rename runClaude to runSession"}},
		Patterns:        goldenPatterns(),
		Catalog:         goldenCatalog(),
		MaxPatterns:     0,
	}
}

func goldenRebaseApplyContext() rebase.ApplyContext {
	return rebase.ApplyContext{
		RepoFullName: "planwerk/planwerk-agent",
		PRNumber:     42,
		Onto:         "main",
		HeadBranch:   "feat/snapshot-tests",
		Analysis: report.RebaseAnalysis{
			Commits: []report.CommitAnalysis{
				{
					SHA:     "1111111aaaa",
					Subject: "Add the snapshot helper",
					Adjustments: []report.Adjustment{
						{
							Kind:        "renamed-symbol",
							File:        "internal/claude/runner.go",
							Detail:      "Upstream renamed runClaude to runSession; this commit still calls runClaude.",
							Action:      "Call runSession instead of runClaude.",
							UpstreamRef: "9999999 Rename runClaude to runSession",
							Confidence:  "verified",
						},
					},
				},
			},
			Summary:        "One commit references a renamed symbol.",
			Recommendation: "Apply the rename before pushing.",
		},
		Patterns:    goldenPatterns(),
		Catalog:     goldenCatalog(),
		MaxPatterns: 0,
	}
}

func goldenBareRebaseContext() rebase.BareContext {
	return rebase.BareContext{
		RepoFullName: "planwerk/planwerk-agent",
		PRNumber:     42,
		Onto:         "main",
		TechTags:     []string{"go"},
		PatternCatalog: []patterns.CatalogReference{
			{
				Name:       "Hardcoded secrets",
				Severity:   "CRITICAL",
				Category:   "design-principle",
				ReviewArea: "security",
				URL:        "https://raw.githubusercontent.com/planwerk/planwerk-agent/main/internal/patterns/patterns/hardcoded-secrets.md",
			},
		},
		BundledURLBase: "https://raw.githubusercontent.com/planwerk/planwerk-agent/main/internal/patterns/patterns",
	}
}

// TestBuildRebaseConflictPrompt_Golden locks the conflict-resolution prompt:
// resolve semantically, git add the resolved files, never continue or push.
func TestBuildRebaseConflictPrompt_Golden(t *testing.T) {
	assertGoldenPrompt(t, "rebase_conflict", BuildRebaseConflictPrompt(goldenRebaseConflictContext()))
}

// TestBuildRebaseAnalysisPrompt_Golden locks the structured analysis prompt.
func TestBuildRebaseAnalysisPrompt_Golden(t *testing.T) {
	assertGoldenPrompt(t, "rebase_analysis", BuildRebaseAnalysisPrompt(goldenRebaseAnalysisContext()))
}

// TestBuildRebaseAnalysisPrompt_NoPatterns locks the fallback shape used when
// no patterns are loaded: the prompt MUST still render, without the
// pattern-injection block.
func TestBuildRebaseAnalysisPrompt_NoPatterns(t *testing.T) {
	ctx := goldenRebaseAnalysisContext()
	ctx.Patterns = nil
	assertGoldenPrompt(t, "rebase_analysis_no_patterns", BuildRebaseAnalysisPrompt(ctx))
}

// TestPrintedPromptsCarryTheBodies covers the render half of the
// --print-prompt contract. A printed prompt renders before any catalog is
// written, so its context holds the zero Catalog, and the prompt carries the
// pattern bodies with no catalog index and no catalog directory.
func TestPrintedPromptsCarryTheBodies(t *testing.T) {
	addressCtx := goldenAddressContext()
	addressCtx.Catalog = patterns.Catalog{}
	rebaseCtx := goldenRebaseAnalysisContext()
	rebaseCtx.Catalog = patterns.Catalog{}

	for _, tc := range []struct{ name, prompt string }{
		{"address", BuildAddressPrompt(addressCtx)},
		{"rebase-analysis", BuildRebaseAnalysisPrompt(rebaseCtx)},
	} {
		if !strings.Contains(tc.prompt, "<review-patterns>") {
			t.Errorf("%s prompt lacks the <review-patterns> bodies", tc.name)
		}
		for _, unwanted := range []string{"<review-patterns-index>", patterns.CatalogDirPrefix} {
			if strings.Contains(tc.prompt, unwanted) {
				t.Errorf("%s prompt contains %q; a printed prompt names no catalog", tc.name, unwanted)
			}
		}
	}
}

// TestBuildRebaseApplyPrompt_Golden locks the apply prompt: fold the
// adjustments into the commits they belong to, never push.
func TestBuildRebaseApplyPrompt_Golden(t *testing.T) {
	assertGoldenPrompt(t, "rebase_apply", BuildRebaseApplyPrompt(goldenRebaseApplyContext()))
}

// TestBuildBareRebasePrompt_Golden locks the portable self-contained prompt.
func TestBuildBareRebasePrompt_Golden(t *testing.T) {
	assertGoldenPrompt(t, "rebase_bare", BuildBareRebasePrompt(goldenBareRebaseContext()))
}

// The remaining goldens net the prompt builders that previously had no
// snapshot, so the prompt-design audit has a safety net across every builder
// (see docs/explanation/prompt-design.md).

// TestBuildDedupFindingsPrompt_Golden locks the structure-tier dedup prompt:
// the numbered finding list, the index-group output shape, and the "an empty
// duplicate_groups array is the correct answer" rule that stops force-grouping.
func TestBuildDedupFindingsPrompt_Golden(t *testing.T) {
	findings := []report.Finding{
		{Severity: report.SeverityCritical, Title: "Race on shared counter", Problem: "The counter is incremented without a lock."},
		{Severity: report.SeverityCritical, Title: "Data race incrementing the counter", File: "worker.go", Line: 12, Problem: "Concurrent increments corrupt the count."},
	}
	assertGoldenPrompt(t, "dedup_findings", buildDedupFindingsPrompt(findings))
}

// TestBuildClaimVerificationPrompt_Golden locks the claim-verification prompt:
// the confirm-or-refute-the-claim framing, the three verdicts with
// unverifiable for a claim the checkout cannot settle, the read-only rule, and
// the per-finding output shape, which puts the verdict after its evidence and
// reason (decision 136).
func TestBuildClaimVerificationPrompt_Golden(t *testing.T) {
	findings := []report.Finding{
		{Severity: report.SeverityBlocking, Title: "SQL injection in user query", File: "db/users.go", Line: 87, Problem: "User input is concatenated into a SQL query.", CodeSnippet: "db.Query(\"... \" + id)"},
		{Severity: report.SeverityCritical, Title: "Nil dereference on missing session", File: "handlers/session.go", Line: 55, Problem: "session may be nil when the cookie is absent."},
	}
	assertGoldenPrompt(t, "verify_claims", buildClaimVerificationPrompt(findings))
}

// TestBuildSameIntentPrompt_Golden locks the eval's same-intent judge prompt:
// the shared location named as no evidence, both answer branches, the reason
// before the verdict, and the two comments each in its own fence.
func TestBuildSameIntentPrompt_Golden(t *testing.T) {
	assertGoldenPrompt(t, "same_intent_judge", buildSameIntentPrompt(sameIntentFixture()))
}

// TestBuildProposalStructurePrompt_Golden locks the propose-structuring prompt:
// the proposal JSON schema, the priority/category/scope vocabularies, and the
// 5-20 proposal budget.
func TestBuildProposalStructurePrompt_Golden(t *testing.T) {
	raw := "The repo is a Go CLI. Suggestion: add golden tests for the prompt builders.\n"
	assertGoldenPrompt(t, "proposal_structure", buildProposalStructurePrompt(raw))
}

// TestBuildElaborateStructurePrompt_Golden locks the elaborate-structuring
// prompt, including the verbatim source title pinned into the field rules.
func TestBuildElaborateStructurePrompt_Golden(t *testing.T) {
	raw := "## Description\n\nAdd golden files for every prompt builder.\n\n## Acceptance Criteria\n\n- [ ] A golden file exists for every builder\n"
	assertGoldenPrompt(t, "elaborate_structure", buildElaborateStructurePrompt(raw, goldenElaborateContext()))
}

// TestBuildRepairPrompt_Golden locks the malformed-JSON repair prompt: the
// parse error is fed back verbatim and the model is told to output only the
// corrected JSON.
func TestBuildRepairPrompt_Golden(t *testing.T) {
	parseErr := errors.New("invalid character ']' looking for beginning of value")
	malformed := `{"findings": [}`
	assertGoldenPrompt(t, "repair", buildRepairPrompt(malformed, parseErr, ""))
}

// TestBuildRepairPrompt_Schema_Golden locks the schema-carrying variant: when a
// target schema is supplied, the repair prompt appends the "MUST match this JSON
// Schema" section so the model repairs toward the right shape.
func TestBuildRepairPrompt_Schema_Golden(t *testing.T) {
	parseErr := errors.New("invalid character ']' looking for beginning of value")
	malformed := `{"findings": [}`
	sch := `{"type":"object","required":["findings"]}`
	assertGoldenPrompt(t, "repair_schema", buildRepairPrompt(malformed, parseErr, sch))
}

// TestBuildValidationRepairPrompt_Golden locks the schema-repair prompt: the
// validation error is fed back and the finding-schema rules are restated so the
// model fixes the one finding it is handed without touching the fields the
// error does not name.
func TestBuildValidationRepairPrompt_Golden(t *testing.T) {
	validationErr := errors.New("title is empty")
	invalid := `{"title":"","severity":"WARNING","confidence":"likely"}`
	assertGoldenPrompt(t, "validation_repair", buildValidationRepairPrompt(invalid, validationErr))
}

// TestBuildSpecialistPrompt_Golden locks the fan-out specialist prompt for the
// security domain: the domain-scoped framing, the shared communication/output
// blocks, and the finding-enrichment tail.
func TestBuildSpecialistPrompt_Golden(t *testing.T) {
	assertGoldenPrompt(t, "specialist_security", buildSpecialistPrompt("develop", goldenDiff(), specialistByKey(t, "security"), nil, 0))
}

// TestBuildSpecialistPrompt_EveryDomain_Golden locks the prompt of every
// registered specialist, so an edit to one domain's Focus text shows up as a
// golden diff like any other prompt edit; the security goldens above cover the
// catalog forms, which the Focus text does not change.
func TestBuildSpecialistPrompt_EveryDomain_Golden(t *testing.T) {
	for _, sp := range Specialists {
		if sp.Key == "security" {
			continue
		}
		assertGoldenPrompt(t, "specialist_"+sp.Key, buildSpecialistPrompt("develop", goldenDiff(), sp, nil, 0))
	}
}

// TestBuildSpecialistPrompt_Patterns_Golden locks a domain specialist's prompt
// when it is grounded in the project review-pattern catalog: the
// <review-patterns> block appears with its in-domain framing, carrying only the
// patterns of the areas the specialist declares — the security specialist gets
// the security pattern, not the reliability one.
func TestBuildSpecialistPrompt_Patterns_Golden(t *testing.T) {
	assertGoldenPrompt(t, "specialist_security_patterns", buildSpecialistPrompt("develop", goldenDiff(), specialistByKey(t, "security"), goldenPatterns(), 0))
}

// TestBuildSpecialistPrompt_UnscopedPatterns_Golden locks the fallback a
// specialist that declares no areas gets: the whole catalog, exactly as every
// specialist did before areas existed. Every registered specialist declares its
// areas today, so the golden is built from a synthetic one — the fallback exists
// for the specialist added next, before anyone has decided what it covers.
func TestBuildSpecialistPrompt_UnscopedPatterns_Golden(t *testing.T) {
	sp := Specialist{Key: "unscoped", Focus: "Everything the catalog covers."}
	assertGoldenPrompt(t, "specialist_unscoped_patterns", buildSpecialistPrompt("develop", goldenDiff(), sp, goldenPatterns(), 0))
}

// specialistByKey looks a specialist up by key so the goldens name the domain
// they lock instead of indexing into the registry, where inserting a specialist
// would silently repoint them at a different one.
func specialistByKey(t *testing.T, key string) Specialist {
	t.Helper()
	for _, sp := range Specialists {
		if sp.Key == key {
			return sp
		}
	}
	t.Fatalf("no specialist with key %q in the registry", key)
	return Specialist{}
}

// TestBuildVerifyImplementationPrompt_Golden locks the independent
// implementation-verification prompt with a plan: the fenced plan, the
// change-set discovery steps, the work packages from the issue and the plan,
// the per-criterion classification, the planned-test check, and the scope
// check. TestBuildVerifyImplementationPrompt_WithoutPlan covers the plan-less
// branch.
func TestBuildVerifyImplementationPrompt_Golden(t *testing.T) {
	ctx := goldenImplementContext()
	assertGoldenPrompt(t, "verify_implementation", buildVerifyImplementationPrompt(ctx.IssueTitle, ctx.IssueBody, goldenReviewedPlan, "develop", goldenDiff()))
}

// TestBuildVerifyImplementationPrompt_WithoutPlan: an empty or blank plan
// renders no plan section, so the verifier checks the issue alone, and the
// prompt names no plan entry it could not find.
func TestBuildVerifyImplementationPrompt_WithoutPlan(t *testing.T) {
	ctx := goldenImplementContext()
	for name, plan := range map[string]string{"empty": "", "whitespace": " \n\t\n"} {
		t.Run(name, func(t *testing.T) {
			got := buildVerifyImplementationPrompt(ctx.IssueTitle, ctx.IssueBody, plan, "develop", goldenDiff())
			for _, absent := range []string{"## Implementation Plan", "<implementation-plan>", "Work Breakdown Coverage", "Test Plan"} {
				if strings.Contains(got, absent) {
					t.Errorf("a plan-less prompt contains %q", absent)
				}
			}
			if !strings.Contains(got, "against its issue: that it delivers what the issue asks") {
				t.Error("a plan-less prompt does not verify the branch against the issue alone")
			}
		})
	}
}

// TestBuildVerifyImplementationPrompt_NamesTheScopePattern: the scope check
// writes the pattern the run partitions scope findings by, from the constant,
// and lists it as the prompt's one review pattern, so the shared output
// block's rule for the pattern field asks for it.
func TestBuildVerifyImplementationPrompt_NamesTheScopePattern(t *testing.T) {
	ctx := goldenImplementContext()
	for name, plan := range map[string]string{"with a plan": goldenReviewedPlan, "without a plan": ""} {
		t.Run(name, func(t *testing.T) {
			got := buildVerifyImplementationPrompt(ctx.IssueTitle, ctx.IssueBody, plan, "develop", goldenDiff())
			for _, want := range []string{
				"This prompt lists one review pattern, `" + implement.VerificationScopePattern + "`",
				"`pattern` set to `" + implement.VerificationScopePattern + "`",
				"actionability needs-discussion",
			} {
				if !strings.Contains(got, want) {
					t.Errorf("prompt does not contain %q", want)
				}
			}
		})
	}
}

func goldenBareImplementContext() implement.BareContext {
	return implement.BareContext{
		RepoFullName: "planwerk/planwerk-agent",
		IssueNumber:  42,
		TechTags:     []string{"go"},
		PatternCatalog: []patterns.CatalogReference{
			{
				Name:       "Hardcoded secrets",
				Severity:   "CRITICAL",
				Category:   "design-principle",
				ReviewArea: "security",
				URL:        "https://raw.githubusercontent.com/planwerk/planwerk-agent/main/internal/patterns/patterns/hardcoded-secrets.md",
			},
			{
				Name:       "Wrap errors",
				Severity:   "WARNING",
				Category:   "technology",
				ReviewArea: "error-handling",
				LocalPath:  ".planwerk/review_patterns/wrap-errors.md",
			},
		},
		HasRepoLocalRefs: true,
		BundledURLBase:   "https://raw.githubusercontent.com/planwerk/planwerk-agent/main/internal/patterns/patterns",
		Skills:           goldenSkills(),
	}
}

// TestBuildBareImplementPrompt_Golden locks the portable self-contained
// implement prompt: it fetches the issue itself, implements, pushes a branch,
// opens a draft PR, and reports.
func TestBuildBareImplementPrompt_Golden(t *testing.T) {
	assertGoldenPrompt(t, "implement_bare", BuildBareImplementPrompt(goldenBareImplementContext()))
}

// TestBuildBareImplementPrompt_StyleGuide locks the documentation-style-guide
// block in the bare implement prompt. The empty branch stays covered by
// implement_bare.golden.
func TestBuildBareImplementPrompt_StyleGuide(t *testing.T) {
	ctx := goldenBareImplementContext()
	ctx.StyleGuidePath = goldenStyleGuidePath
	assertGoldenPrompt(t, "implement_bare_styleguide", BuildBareImplementPrompt(ctx))
}

func goldenGapAnalysisContext() gapanalysis.AnalysisContext {
	f := goldenFeature()
	f.FilePath = ".planwerk/completed/CC-0042-prompt-snapshot-tests.json"
	return gapanalysis.AnalysisContext{
		Features:    []*planwerk.Feature{f},
		Patterns:    goldenPatterns(),
		Catalog:     goldenCatalog(),
		MaxPatterns: 0,
		RepoName:    "planwerk/planwerk-agent",
	}
}

// TestBuildGapAnalysisPrompt_Golden locks the spec-vs-code gap analysis prompt:
// the four gap-type checks, the severity mapping, and the mandatory
// evidence-citation rules.
func TestBuildGapAnalysisPrompt_Golden(t *testing.T) {
	assertGoldenPrompt(t, "gap_analysis", buildGapAnalysisPrompt(goldenGapAnalysisContext()))
}

// TestBuildGapStructurePrompt_Golden locks the gap-structuring prompt: the
// per-feature gap JSON schema and the "never BLOCKING" severity rule.
func TestBuildGapStructurePrompt_Golden(t *testing.T) {
	raw := "Feature CC-0042: missing_test for TestBuildReviewPrompt_Golden — no such test found.\n"
	assertGoldenPrompt(t, "gap_structure", buildGapStructurePrompt(raw))
}

func goldenReviewPreparedContext(includeImproved bool) reviewprepared.AnalysisContext {
	f := goldenFeature()
	f.FilePath = ".planwerk/prepared/CC-0042-prompt-snapshot-tests.json"
	return reviewprepared.AnalysisContext{
		Features: []reviewprepared.PreparedFeature{
			{
				Feature: f,
				Raw:     []byte(`{"feature_id":"CC-0042","title":"Snapshot tests for prompt builders","status":"prepared"}`),
			},
		},
		Patterns:        goldenPatterns(),
		Catalog:         goldenCatalog(),
		MaxPatterns:     0,
		RepoName:        "planwerk/planwerk-agent",
		IncludeImproved: includeImproved,
	}
}

// TestBuildReviewPreparedPrompt_Golden locks the prepared-spec review prompt
// with the improved-JSON rewrite block enabled.
func TestBuildReviewPreparedPrompt_Golden(t *testing.T) {
	assertGoldenPrompt(t, "review_prepared", buildReviewPreparedPrompt(goldenReviewPreparedContext(true)))
}

// TestBuildReviewPreparedPrompt_NoImproved_Golden locks the fallback shape used
// when IncludeImproved is false: the "## Improved JSON" rewrite block is omitted.
func TestBuildReviewPreparedPrompt_NoImproved_Golden(t *testing.T) {
	assertGoldenPrompt(t, "review_prepared_no_improved", buildReviewPreparedPrompt(goldenReviewPreparedContext(false)))
}

// TestBuildReviewPreparedStructurePrompt_Golden locks the prepared-review
// structuring prompt with the improved_json schema field present.
func TestBuildReviewPreparedStructurePrompt_Golden(t *testing.T) {
	raw := "Feature CC-0042: stories[0].criteria[0] uses the vague verb \"handle\".\n"
	assertGoldenPrompt(t, "review_prepared_structure", buildReviewPreparedStructurePrompt(raw, true))
}

// TestBuildReviewPreparedStructurePrompt_NoImproved_Golden locks the structuring
// prompt when improved_json is not requested.
func TestBuildReviewPreparedStructurePrompt_NoImproved_Golden(t *testing.T) {
	raw := "Feature CC-0042: stories[0].criteria[0] uses the vague verb \"handle\".\n"
	assertGoldenPrompt(t, "review_prepared_structure_no_improved", buildReviewPreparedStructurePrompt(raw, false))
}
