package elaborate

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/planwerk/planwerk-agent/internal/cache"
	"github.com/planwerk/planwerk-agent/internal/github"
	"github.com/planwerk/planwerk-agent/internal/github/githubtest"
	"github.com/planwerk/planwerk-agent/internal/patterns"
	"github.com/planwerk/planwerk-agent/internal/patterns/patternstest"
	"github.com/planwerk/planwerk-agent/internal/search"
)

type fakeClaude struct {
	calls int32
	fn    func(dir string, ctx Context) (*Result, error)
}

func (f *fakeClaude) Elaborate(dir string, ctx Context) (*Result, error) {
	atomic.AddInt32(&f.calls, 1)
	if f.fn == nil {
		return &Result{Description: "desc", Motivation: "motiv", AcceptanceCriteria: []string{"ac"}}, nil
	}
	return f.fn(dir, ctx)
}

type fakeReviewer struct {
	calls int32
	fn    func(dir string, ctx Context, draft string) (*ReviewResult, error)
}

func (f *fakeReviewer) ReviewElaboration(dir string, ctx Context, draft string) (*ReviewResult, error) {
	atomic.AddInt32(&f.calls, 1)
	return f.fn(dir, ctx, draft)
}

func reviewLoopGitHub(t *testing.T, repo *github.Repo) *githubtest.Fake {
	t.Helper()
	return &githubtest.Fake{
		GetIssueFn: func(owner, name string, number int) (*github.Issue, error) {
			return &github.Issue{Owner: owner, Name: name, Number: number, Title: "Title", Body: "Body"}, nil
		},
		CloneRepoFn: func(ref string) (*github.Repo, error) { return repo, nil },
	}
}

func TestRun_ReviewLoop_RefinesUntilApproved(t *testing.T) {
	restore := cache.SetDir(t.TempDir())
	t.Cleanup(restore)
	patternDir := seedPatternDir(t)
	gh := reviewLoopGitHub(t, fakeRepo(t, "acme", "widgets"))

	var elabCalls int32
	cl := &fakeClaude{fn: func(dir string, ctx Context) (*Result, error) {
		if atomic.AddInt32(&elabCalls, 1) == 1 {
			return &Result{Title: "Title", Description: "first draft", AcceptanceCriteria: []string{"ac"}}, nil
		}
		if ctx.PriorDraft == "" || len(ctx.ReviewGaps) == 0 {
			t.Errorf("refine pass missing prior draft/gaps: %+v", ctx)
		}
		return &Result{Title: "Title", Description: "refined draft", AcceptanceCriteria: []string{"ac"}}, nil
	}}
	rv := &fakeReviewer{}
	rv.fn = func(dir string, ctx Context, draft string) (*ReviewResult, error) {
		if atomic.LoadInt32(&rv.calls) == 1 {
			return &ReviewResult{Score: 4, Gaps: []string{"close gap X"}, ToReachTen: "name the io.EOF path"}, nil
		}
		return &ReviewResult{Score: 9}, nil
	}
	r := &Runner{Claude: cl, GitHub: gh, Reviewer: rv}

	opts := baseOpts(patternDir)
	opts.Review = true
	var out bytes.Buffer
	if err := r.Run(&out, opts); err != nil {
		t.Fatalf("Run error: %v", err)
	}
	if got := atomic.LoadInt32(&elabCalls); got != 2 {
		t.Errorf("elaborate calls = %d, want 2 (initial + one refine)", got)
	}
	if got := atomic.LoadInt32(&rv.calls); got != 2 {
		t.Errorf("reviewer calls = %d, want 2", got)
	}
	s := out.String()
	if !strings.Contains(s, "refined draft") || strings.Contains(s, "Reviewer Notes") {
		t.Errorf("expected refined draft and no unresolved-gap note, got:\n%s", s)
	}
	if !strings.Contains(s, "**Executability score:** 9/10") {
		t.Errorf("expected passing score surfaced, got:\n%s", s)
	}
}

func TestRun_ReviewLoop_SurfacesUnresolvedGaps(t *testing.T) {
	restore := cache.SetDir(t.TempDir())
	t.Cleanup(restore)
	patternDir := seedPatternDir(t)
	gh := reviewLoopGitHub(t, fakeRepo(t, "acme", "widgets"))

	// Each refinement genuinely moves the draft — it just never moves it far
	// enough. A fake that returned the same text twice would exit through the
	// unchanged-draft guard instead of exhausting the iteration budget this test
	// is about.
	var elabCalls int32
	cl := &fakeClaude{fn: func(dir string, ctx Context) (*Result, error) {
		n := atomic.AddInt32(&elabCalls, 1)
		return &Result{Title: "Title", Description: fmt.Sprintf("draft revision %d", n), AcceptanceCriteria: []string{"ac"}}, nil
	}}
	rv := &fakeReviewer{fn: func(dir string, ctx Context, draft string) (*ReviewResult, error) {
		return &ReviewResult{Score: 4, Gaps: []string{"persistent gap Y"}, ToReachTen: "enumerate the empty-slice path"}, nil
	}}
	r := &Runner{Claude: cl, GitHub: gh, Reviewer: rv}

	opts := baseOpts(patternDir)
	opts.Review = true
	opts.MaxReviewIterations = 2
	var out bytes.Buffer
	if err := r.Run(&out, opts); err != nil {
		t.Fatalf("Run error: %v", err)
	}
	if got := atomic.LoadInt32(&rv.calls); got != 2 {
		t.Errorf("reviewer calls = %d, want 2 (bounded by MaxReviewIterations)", got)
	}
	s := out.String()
	if !strings.Contains(s, "Reviewer Notes (unresolved)") || !strings.Contains(s, "persistent gap Y") {
		t.Errorf("expected unresolved-gap note in output, got:\n%s", s)
	}
	if !strings.Contains(s, "**Executability score:** 4/10") {
		t.Errorf("expected near-miss score surfaced, got:\n%s", s)
	}
	if !strings.Contains(s, "enumerate the empty-slice path") {
		t.Errorf("expected the what-a-10-looks-like target surfaced, got:\n%s", s)
	}
}

func TestRun_ReviewLoop_DisabledByDefault(t *testing.T) {
	restore := cache.SetDir(t.TempDir())
	t.Cleanup(restore)
	patternDir := seedPatternDir(t)
	gh := reviewLoopGitHub(t, fakeRepo(t, "acme", "widgets"))

	cl := &fakeClaude{fn: func(dir string, ctx Context) (*Result, error) {
		return &Result{Title: "Title", Description: "draft", AcceptanceCriteria: []string{"ac"}}, nil
	}}
	rv := &fakeReviewer{fn: func(dir string, ctx Context, draft string) (*ReviewResult, error) {
		t.Fatal("reviewer must not run when opts.Review is false")
		return nil, nil
	}}
	r := &Runner{Claude: cl, GitHub: gh, Reviewer: rv}

	if err := r.Run(&bytes.Buffer{}, baseOpts(patternDir)); err != nil {
		t.Fatalf("Run error: %v", err)
	}
	if got := atomic.LoadInt32(&rv.calls); got != 0 {
		t.Errorf("reviewer calls = %d, want 0 when --review is off", got)
	}
}

func seedPatternDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	body := "# Review Pattern: Test Pattern\n\n**Review-Area**: testing\n\n## What to check\n\n- presence\n"
	if err := os.WriteFile(filepath.Join(dir, "test.md"), []byte(body), 0o600); err != nil {
		t.Fatalf("writing pattern: %v", err)
	}
	return dir
}

func fakeRepo(t *testing.T, owner, name string) *github.Repo {
	t.Helper()
	return &github.Repo{Owner: owner, Name: name, Dir: t.TempDir()}
}

func baseOpts(patternDir string) Options {
	return Options{
		IssueRef:        "acme/widgets#42",
		PatternDirs:     []string{patternDir},
		NoLocalPatterns: true,
		NoRepoPatterns:  true,
		Format:          "markdown",
		Version:         "test",
	}
}

func TestRun_RendersMarkdownAndCachesResult(t *testing.T) {
	restore := cache.SetDir(t.TempDir())
	t.Cleanup(restore)

	patternDir := seedPatternDir(t)
	repo := fakeRepo(t, "acme", "widgets")
	gh := &githubtest.Fake{
		GetIssueFn: func(owner, name string, number int) (*github.Issue, error) {
			return &github.Issue{Owner: owner, Name: name, Number: number, Title: "Title", Body: "Body", URL: "u"}, nil
		},
		CloneRepoFn: func(ref string) (*github.Repo, error) { return repo, nil },
	}
	cl := &fakeClaude{
		fn: func(dir string, ctx Context) (*Result, error) {
			if ctx.Issue == nil || ctx.Issue.Title != "Title" {
				t.Fatalf("issue not threaded into context: %+v", ctx.Issue)
			}
			return &Result{
				Title:              "Title",
				Description:        "Description body.",
				Motivation:         "Motivation body.",
				AffectedAreas:      []string{"a.go (changes)"},
				AcceptanceCriteria: []string{"AC1", "AC2"},
				NonGoals:           []string{"NG1"},
				References:         []string{"README"},
			}, nil
		},
	}
	r := &Runner{Claude: cl, GitHub: gh}

	var out bytes.Buffer
	if err := r.Run(&out, baseOpts(patternDir)); err != nil {
		t.Fatalf("Run error: %v", err)
	}
	if cl.calls != 1 {
		t.Fatalf("Claude calls = %d, want 1", cl.calls)
	}
	got := out.String()
	for _, want := range []string{"Description body.", "Motivation body.", "a.go (changes)", "[ ] AC1", "NG1", "README"} {
		if !strings.Contains(got, want) {
			t.Errorf("output missing %q\n%s", want, got)
		}
	}

	// Second run with same head should hit the cache and not call Claude again.
	cl2 := &fakeClaude{
		fn: func(dir string, ctx Context) (*Result, error) {
			t.Fatal("Claude must not be called on cache hit")
			return nil, nil
		},
	}
	r2 := &Runner{Claude: cl2, GitHub: gh}
	var out2 bytes.Buffer
	if err := r2.Run(&out2, baseOpts(patternDir)); err != nil {
		t.Fatalf("cache-hit Run error: %v", err)
	}
	if !strings.Contains(out2.String(), "Description body.") {
		t.Errorf("cache-hit output missing description, got:\n%s", out2.String())
	}
}

func TestRun_ThreadsMetaAndSiblingContext(t *testing.T) {
	restore := cache.SetDir(t.TempDir())
	t.Cleanup(restore)

	patternDir := seedPatternDir(t)
	repo := fakeRepo(t, "acme", "widgets")
	gh := &githubtest.Fake{
		GetIssueFn: func(owner, name string, number int) (*github.Issue, error) {
			return &github.Issue{Owner: owner, Name: name, Number: number, Title: "Sub", Body: "Body"}, nil
		},
		GetIssueRelationsFn: func(owner, name string, number int) (*github.IssueRelations, error) {
			return &github.IssueRelations{
				Parent:   &github.Issue{Owner: owner, Name: name, Number: 1, Title: "Meta", Body: "Meta body"},
				Siblings: []github.Issue{{Owner: owner, Name: name, Number: 2, Title: "Sibling", Body: "Sibling body", State: "open"}},
			}, nil
		},
		CloneRepoFn: func(ref string) (*github.Repo, error) { return repo, nil },
	}
	cl := &fakeClaude{fn: func(dir string, ctx Context) (*Result, error) {
		if ctx.MetaIssue == nil || ctx.MetaIssue.Number != 1 {
			t.Fatalf("MetaIssue not threaded into context: %+v", ctx.MetaIssue)
		}
		if len(ctx.SiblingIssues) != 1 || ctx.SiblingIssues[0].Number != 2 {
			t.Fatalf("SiblingIssues not threaded into context: %+v", ctx.SiblingIssues)
		}
		return &Result{Title: "Sub", Description: "d", Motivation: "m", AcceptanceCriteria: []string{"ac"}}, nil
	}}
	r := &Runner{Claude: cl, GitHub: gh}

	var out bytes.Buffer
	if err := r.Run(&out, baseOpts(patternDir)); err != nil {
		t.Fatalf("Run error: %v", err)
	}
	if cl.calls != 1 {
		t.Fatalf("Claude calls = %d, want 1", cl.calls)
	}
}

// TestRun_PassesPatternCatalogToClaude locks that one elaborate run writes one
// pattern catalog, shares it with the elaboration and its refinement turn, and
// removes it when Run returns.
func TestRun_PassesPatternCatalogToClaude(t *testing.T) {
	restore := cache.SetDir(t.TempDir())
	t.Cleanup(restore)

	patternDir := t.TempDir()
	body := "# Review Pattern: Sample wiring check\n\n**Review-Area**: meta\n\n## Rule\nWired patterns must reach the elaborate Context.\n"
	if err := os.WriteFile(filepath.Join(patternDir, "sample.md"), []byte(body), 0o600); err != nil {
		t.Fatalf("writing pattern: %v", err)
	}
	gh := reviewLoopGitHub(t, fakeRepo(t, "acme", "widgets"))

	var ctxs []Context
	cl := &fakeClaude{fn: func(dir string, ctx Context) (*Result, error) {
		ctxs = append(ctxs, ctx)
		if ctx.Catalog.Dir == "" {
			t.Errorf("elaborate call %d got no catalog directory, want the one Run wrote", len(ctxs))
		} else if _, err := os.Stat(filepath.Join(ctx.Catalog.Dir, "sample-wiring-check.md")); err != nil {
			t.Errorf("stat sample-wiring-check.md in the catalog during call %d: %v, want the file on disk", len(ctxs), err)
		}
		return &Result{Title: "Title", Description: fmt.Sprintf("draft %d", len(ctxs)), AcceptanceCriteria: []string{"ac"}}, nil
	}}
	rv := &fakeReviewer{}
	rv.fn = func(dir string, ctx Context, draft string) (*ReviewResult, error) {
		if atomic.LoadInt32(&rv.calls) == 1 {
			return &ReviewResult{Score: 4, Gaps: []string{"close gap X"}}, nil
		}
		return &ReviewResult{Score: 9}, nil
	}
	r := &Runner{Claude: cl, GitHub: gh, Reviewer: rv}

	opts := baseOpts(patternDir)
	opts.Review = true
	if err := r.Run(&bytes.Buffer{}, opts); err != nil {
		t.Fatalf("Run error: %v", err)
	}
	if len(ctxs) != 2 {
		t.Fatalf("elaborate calls = %d, want 2 (initial + one refine)", len(ctxs))
	}
	if n := len(ctxs[0].Patterns); n != 1 {
		t.Fatalf("elaborate got %d patterns, want 1 (wiring broken)", n)
	}
	dir := ctxs[0].Catalog.Dir
	if dir == "" {
		t.Fatalf("elaborate got no catalog directory, want the one Run wrote")
	}
	if got := ctxs[1].Catalog.Dir; got != dir {
		t.Errorf("refine call got catalog %q, want the first call's %q", got, dir)
	}
	if _, err := os.Stat(dir); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("stat %s after Run: %v, want fs.ErrNotExist (the catalog is removed when Run returns)", dir, err)
	}
}

// TestRun_SiblingChangeBustsCache locks the cache-key contribution of the
// relations fingerprint: editing a sibling Sub Issue between two otherwise
// identical runs (same repo head, same issue body) must miss the cache and
// re-elaborate, so a stale sibling cannot leak into the plan.
func TestRun_SiblingChangeBustsCache(t *testing.T) {
	restore := cache.SetDir(t.TempDir())
	t.Cleanup(restore)

	patternDir := seedPatternDir(t)
	repo := fakeRepo(t, "acme", "widgets")
	siblingBody := "Sibling body v1"
	gh := &githubtest.Fake{
		GetIssueFn: func(owner, name string, number int) (*github.Issue, error) {
			return &github.Issue{Owner: owner, Name: name, Number: number, Title: "Sub", Body: "Body"}, nil
		},
		GetIssueRelationsFn: func(owner, name string, number int) (*github.IssueRelations, error) {
			return &github.IssueRelations{
				Parent:   &github.Issue{Owner: owner, Name: name, Number: 1, Title: "Meta", Body: "Meta body"},
				Siblings: []github.Issue{{Owner: owner, Name: name, Number: 2, Title: "Sibling", Body: siblingBody, State: "open"}},
			}, nil
		},
		CloneRepoFn: func(ref string) (*github.Repo, error) { return repo, nil },
	}
	cl := &fakeClaude{fn: func(dir string, ctx Context) (*Result, error) {
		return &Result{Title: "Sub", Description: "d", Motivation: "m", AcceptanceCriteria: []string{"ac"}}, nil
	}}
	r := &Runner{Claude: cl, GitHub: gh}

	var out bytes.Buffer
	if err := r.Run(&out, baseOpts(patternDir)); err != nil {
		t.Fatalf("first Run error: %v", err)
	}
	// Same inputs ⇒ cache hit, no second Claude call.
	if err := r.Run(&out, baseOpts(patternDir)); err != nil {
		t.Fatalf("cache-hit Run error: %v", err)
	}
	if cl.calls != 1 {
		t.Fatalf("after identical re-run, Claude calls = %d, want 1 (cache hit)", cl.calls)
	}
	// Edit the sibling ⇒ relations fingerprint changes ⇒ cache miss.
	siblingBody = "Sibling body v2"
	if err := r.Run(&out, baseOpts(patternDir)); err != nil {
		t.Fatalf("post-edit Run error: %v", err)
	}
	if cl.calls != 2 {
		t.Fatalf("after sibling edit, Claude calls = %d, want 2 (cache miss)", cl.calls)
	}
}

// TestRun_SiblingPRChangeBustsCache locks the cache-key contribution of a
// sibling's linked PRs: when an otherwise-identical sibling gains an open PR
// between two runs (same repo head, same issue and sibling bodies), the
// relations fingerprint must change so the elaboration re-runs and the newly
// prepared implementation is accounted for instead of served from a stale cache.
func TestRun_SiblingPRChangeBustsCache(t *testing.T) {
	restore := cache.SetDir(t.TempDir())
	t.Cleanup(restore)

	patternDir := seedPatternDir(t)
	repo := fakeRepo(t, "acme", "widgets")
	var siblingPRs []github.LinkedPR
	gh := &githubtest.Fake{
		GetIssueFn: func(owner, name string, number int) (*github.Issue, error) {
			return &github.Issue{Owner: owner, Name: name, Number: number, Title: "Sub", Body: "Body"}, nil
		},
		GetIssueRelationsFn: func(owner, name string, number int) (*github.IssueRelations, error) {
			return &github.IssueRelations{
				Parent:   &github.Issue{Owner: owner, Name: name, Number: 1, Title: "Meta", Body: "Meta body"},
				Siblings: []github.Issue{{Owner: owner, Name: name, Number: 2, Title: "Sibling", Body: "Sibling body", State: "open", LinkedPRs: siblingPRs}},
			}, nil
		},
		CloneRepoFn: func(ref string) (*github.Repo, error) { return repo, nil },
	}
	cl := &fakeClaude{fn: func(dir string, ctx Context) (*Result, error) {
		return &Result{Title: "Sub", Description: "d", Motivation: "m", AcceptanceCriteria: []string{"ac"}}, nil
	}}
	r := &Runner{Claude: cl, GitHub: gh}

	var out bytes.Buffer
	if err := r.Run(&out, baseOpts(patternDir)); err != nil {
		t.Fatalf("first Run error: %v", err)
	}
	if err := r.Run(&out, baseOpts(patternDir)); err != nil {
		t.Fatalf("cache-hit Run error: %v", err)
	}
	if cl.calls != 1 {
		t.Fatalf("after identical re-run, Claude calls = %d, want 1 (cache hit)", cl.calls)
	}
	// A sibling gains an open PR ⇒ relations fingerprint changes ⇒ cache miss.
	siblingPRs = []github.LinkedPR{{Number: 9, Title: "Implement sibling", URL: "https://example.com/pull/9", State: "open"}}
	if err := r.Run(&out, baseOpts(patternDir)); err != nil {
		t.Fatalf("post-PR Run error: %v", err)
	}
	if cl.calls != 2 {
		t.Fatalf("after sibling PR appears, Claude calls = %d, want 2 (cache miss)", cl.calls)
	}
}

// TestRun_SiblingDependencyChangeBustsCache locks the cache-key contribution of
// a sibling's dependency edges: when an otherwise-identical sibling gains a
// blocked-by edge between two runs, the relations fingerprint must change so
// the elaboration re-runs against the new delivery order.
func TestRun_SiblingDependencyChangeBustsCache(t *testing.T) {
	restore := cache.SetDir(t.TempDir())
	t.Cleanup(restore)

	patternDir := seedPatternDir(t)
	repo := fakeRepo(t, "acme", "widgets")
	withEdge := false
	gh := &githubtest.Fake{
		GetIssueFn: func(owner, name string, number int) (*github.Issue, error) {
			return &github.Issue{Owner: owner, Name: name, Number: number, Title: "Sub", Body: "Body"}, nil
		},
		GetIssueRelationsFn: func(owner, name string, number int) (*github.IssueRelations, error) {
			sibling := github.Issue{Owner: owner, Name: name, Number: 2, Title: "Sibling", Body: "Sibling body", State: "open"}
			if withEdge {
				sibling.BlockedBy = []github.Issue{{Owner: owner, Name: name, Number: 1, State: "open"}}
			}
			return &github.IssueRelations{
				Parent:   &github.Issue{Owner: owner, Name: name, Number: 1, Title: "Meta", Body: "Meta body"},
				Siblings: []github.Issue{sibling},
			}, nil
		},
		CloneRepoFn: func(ref string) (*github.Repo, error) { return repo, nil },
	}
	cl := &fakeClaude{fn: func(dir string, ctx Context) (*Result, error) {
		return &Result{Title: "Sub", Description: "d", Motivation: "m", AcceptanceCriteria: []string{"ac"}}, nil
	}}
	r := &Runner{Claude: cl, GitHub: gh}

	var out bytes.Buffer
	if err := r.Run(&out, baseOpts(patternDir)); err != nil {
		t.Fatalf("first Run error: %v", err)
	}
	if err := r.Run(&out, baseOpts(patternDir)); err != nil {
		t.Fatalf("cache-hit Run error: %v", err)
	}
	if cl.calls != 1 {
		t.Fatalf("after identical re-run, Claude calls = %d, want 1 (cache hit)", cl.calls)
	}
	// The sibling gains a blocked-by edge ⇒ relations fingerprint changes ⇒ cache miss.
	withEdge = true
	if err := r.Run(&out, baseOpts(patternDir)); err != nil {
		t.Fatalf("post-edge Run error: %v", err)
	}
	if cl.calls != 2 {
		t.Fatalf("after sibling edge appears, Claude calls = %d, want 2 (cache miss)", cl.calls)
	}
}

// TestRelationsFingerprint_EmptyEdgesUnchanged confirms empty edge slices
// fingerprint like nil ones, so a neighborhood without edges keeps its cache
// key, while a real edge (here a blocking one) changes it.
func TestRelationsFingerprint_EmptyEdgesUnchanged(t *testing.T) {
	relations := func(sibling github.Issue) *github.IssueRelations {
		return &github.IssueRelations{
			Parent:   &github.Issue{Number: 1, Title: "Meta", Body: "Meta body"},
			Siblings: []github.Issue{sibling},
		}
	}
	sibling := github.Issue{Owner: "acme", Name: "widgets", Number: 2, Title: "Sibling", State: "open"}
	nilEdges := relationsFingerprint(relations(sibling))

	empty := sibling
	empty.BlockedBy, empty.Blocking = []github.Issue{}, []github.Issue{}
	if got := relationsFingerprint(relations(empty)); got != nilEdges {
		t.Errorf("fingerprint with empty edges = %q, want %q (same as nil edges)", got, nilEdges)
	}

	blocking := sibling
	blocking.Blocking = []github.Issue{{Owner: "acme", Name: "widgets", Number: 3, State: "open"}}
	if got := relationsFingerprint(relations(blocking)); got == nilEdges {
		t.Errorf("fingerprint with a blocking edge = %q, want it to differ from the edge-free one", got)
	}
}

func TestRun_NoCacheBypassesCache(t *testing.T) {
	restore := cache.SetDir(t.TempDir())
	t.Cleanup(restore)

	patternDir := seedPatternDir(t)
	repo := fakeRepo(t, "acme", "widgets")
	gh := &githubtest.Fake{
		GetIssueFn: func(owner, name string, number int) (*github.Issue, error) {
			return &github.Issue{Owner: owner, Name: name, Number: number, Title: "T", Body: "B"}, nil
		},
		CloneRepoFn: func(ref string) (*github.Repo, error) { return repo, nil },
	}
	cl := &fakeClaude{
		fn: func(dir string, ctx Context) (*Result, error) {
			return &Result{Description: "fresh", AcceptanceCriteria: []string{"ac"}}, nil
		},
	}
	r := &Runner{Claude: cl, GitHub: gh}

	opts := baseOpts(patternDir)
	if err := r.Run(&bytes.Buffer{}, opts); err != nil {
		t.Fatalf("first Run: %v", err)
	}
	opts.NoCache = true
	if err := r.Run(&bytes.Buffer{}, opts); err != nil {
		t.Fatalf("second Run: %v", err)
	}
	if cl.calls != 2 {
		t.Errorf("Claude calls = %d, want 2 (NoCache bypasses cache)", cl.calls)
	}
}

func TestRun_UpdateModes(t *testing.T) {
	restore := cache.SetDir(t.TempDir())
	t.Cleanup(restore)

	patternDir := seedPatternDir(t)
	repo := fakeRepo(t, "acme", "widgets")
	gh := &githubtest.Fake{
		GetIssueFn: func(owner, name string, number int) (*github.Issue, error) {
			return &github.Issue{Owner: owner, Name: name, Number: number, Title: "T", Body: "B"}, nil
		},
		CloneRepoFn: func(ref string) (*github.Repo, error) { return repo, nil },
	}
	cl := &fakeClaude{}
	r := &Runner{Claude: cl, GitHub: gh}

	t.Run("UpdateNone leaves issue alone", func(t *testing.T) {
		opts := baseOpts(patternDir)
		opts.NoCache = true
		if err := r.Run(&bytes.Buffer{}, opts); err != nil {
			t.Fatalf("Run: %v", err)
		}
		if gh.Count("EditIssueBody") != 0 || gh.Count("AddIssueComment") != 0 {
			t.Errorf("UpdateNone should not call edit/comment, got edit=%d comment=%d", gh.Count("EditIssueBody"), gh.Count("AddIssueComment"))
		}
	})

	t.Run("UpdateReplace edits body", func(t *testing.T) {
		opts := baseOpts(patternDir)
		opts.NoCache = true
		opts.UpdateMode = UpdateReplace
		if err := r.Run(&bytes.Buffer{}, opts); err != nil {
			t.Fatalf("Run: %v", err)
		}
		if gh.Count("EditIssueBody") != 1 {
			t.Errorf("UpdateReplace should call EditIssueBody once, got %d", gh.Count("EditIssueBody"))
		}
	})

	t.Run("UpdateComment posts comment", func(t *testing.T) {
		opts := baseOpts(patternDir)
		opts.NoCache = true
		opts.UpdateMode = UpdateComment
		if err := r.Run(&bytes.Buffer{}, opts); err != nil {
			t.Fatalf("Run: %v", err)
		}
		if gh.Count("AddIssueComment") != 1 {
			t.Errorf("UpdateComment should call AddIssueComment once, got %d", gh.Count("AddIssueComment"))
		}
	})
}

func TestRun_GetIssueErrorPropagates(t *testing.T) {
	gh := &githubtest.Fake{
		GetIssueFn: func(owner, name string, number int) (*github.Issue, error) {
			return nil, errors.New("gh boom")
		},
	}
	r := &Runner{Claude: &fakeClaude{}, GitHub: gh}
	err := r.Run(&bytes.Buffer{}, baseOpts(t.TempDir()))
	if err == nil || !strings.Contains(err.Error(), "fetching issue") {
		t.Fatalf("expected fetching issue error, got: %v", err)
	}
}

func TestRun_InvalidIssueRefFailsBeforeFetch(t *testing.T) {
	gh := &githubtest.Fake{
		GetIssueFn: func(owner, name string, number int) (*github.Issue, error) {
			t.Fatal("GetIssue must not be called for invalid ref")
			return nil, nil
		},
	}
	r := &Runner{Claude: &fakeClaude{}, GitHub: gh}
	opts := baseOpts(t.TempDir())
	opts.IssueRef = "not a ref"
	err := r.Run(&bytes.Buffer{}, opts)
	if err == nil || !strings.Contains(err.Error(), "parsing issue ref") {
		t.Fatalf("expected parse error, got: %v", err)
	}
}

func TestBuildIssueBodySectionsAndOrder(t *testing.T) {
	r := &Result{
		Description:        "desc",
		Motivation:         "motiv",
		AffectedAreas:      []string{"a", "", "b"},
		AcceptanceCriteria: []string{"AC1"},
		NonGoals:           []string{"NG"},
		References:         []string{"REF"},
	}
	body := BuildIssueBody(r)
	// section order + checklist syntax
	descIdx := strings.Index(body, "## Description")
	motivIdx := strings.Index(body, "## Motivation")
	areasIdx := strings.Index(body, "## Affected Areas")
	acIdx := strings.Index(body, "## Acceptance Criteria")
	ngIdx := strings.Index(body, "## Non-Goals")
	refIdx := strings.Index(body, "## References")
	for _, p := range []int{descIdx, motivIdx, areasIdx, acIdx, ngIdx, refIdx} {
		if p < 0 {
			t.Fatalf("missing section in body:\n%s", body)
		}
	}
	if descIdx >= motivIdx || motivIdx >= areasIdx || areasIdx >= acIdx || acIdx >= ngIdx || ngIdx >= refIdx {
		t.Fatalf("sections out of order:\n%s", body)
	}
	if !strings.Contains(body, "- [ ] AC1") {
		t.Errorf("acceptance criteria should render as checkbox, got:\n%s", body)
	}
	if strings.Contains(body, "- \n") {
		t.Errorf("blank affected-area entry should be skipped:\n%s", body)
	}
	if !strings.Contains(body, "_Elaborated by [planwerk-agent]") {
		t.Errorf("missing footer:\n%s", body)
	}
}

func TestBuildIssueBody_ReviewScoreAndNotes(t *testing.T) {
	score := func(n int) *int { return &n }

	t.Run("near-miss renders score, notes, and target in order", func(t *testing.T) {
		body := BuildIssueBody(&Result{
			Description:    "desc",
			ReviewScore:    score(4),
			UnresolvedGaps: []string{"persistent gap Y"},
			ReviewTarget:   "enumerate the empty-slice path",
		})
		scoreIdx := strings.Index(body, "**Executability score:** 4/10")
		notesIdx := strings.Index(body, "**Reviewer Notes (unresolved):**")
		gapIdx := strings.Index(body, "persistent gap Y")
		targetIdx := strings.Index(body, "What a 10/10 plan would look like: enumerate the empty-slice path")
		for name, idx := range map[string]int{"score": scoreIdx, "notes": notesIdx, "gap": gapIdx, "target": targetIdx} {
			if idx < 0 {
				t.Fatalf("missing %s in body:\n%s", name, body)
			}
		}
		if scoreIdx >= notesIdx || notesIdx >= gapIdx || gapIdx >= targetIdx {
			t.Fatalf("score/notes/gap/target out of order:\n%s", body)
		}
	})

	t.Run("clean pass renders the score line and no notes block", func(t *testing.T) {
		body := BuildIssueBody(&Result{Description: "desc", ReviewScore: score(10)})
		if !strings.Contains(body, "**Executability score:** 10/10") {
			t.Errorf("expected score line, got:\n%s", body)
		}
		if strings.Contains(body, "Reviewer Notes") {
			t.Errorf("clean pass should not render a notes block, got:\n%s", body)
		}
	})

	t.Run("no reviewer pass renders neither", func(t *testing.T) {
		body := BuildIssueBody(&Result{Description: "desc"})
		if strings.Contains(body, "Executability score") || strings.Contains(body, "Reviewer Notes") {
			t.Errorf("non-review run should render no score or notes, got:\n%s", body)
		}
	})
}

func TestBuildIssueBody_UserStories(t *testing.T) {
	t.Run("populated renders the section between Motivation and Affected Areas", func(t *testing.T) {
		body := BuildIssueBody(&Result{
			Description:   "desc",
			Motivation:    "motiv",
			UserStories:   []Story{{Role: "maintainer", Want: "X", SoThat: "Y", Criteria: []string{"crit one"}}},
			AffectedAreas: []string{"a.go"},
		})
		if !strings.Contains(body, "## User Stories") {
			t.Fatalf("missing User Stories header:\n%s", body)
		}
		if !strings.Contains(body, "- As a maintainer, I want X, so that Y") {
			t.Errorf("story not rendered as a role/want/so-that line:\n%s", body)
		}
		if !strings.Contains(body, "  - crit one") {
			t.Errorf("story criterion not nested under the story:\n%s", body)
		}
		motivIdx := strings.Index(body, "## Motivation")
		storiesIdx := strings.Index(body, "## User Stories")
		areasIdx := strings.Index(body, "## Affected Areas")
		if motivIdx >= storiesIdx || storiesIdx >= areasIdx {
			t.Fatalf("User Stories out of order (motiv=%d stories=%d areas=%d):\n%s", motivIdx, storiesIdx, areasIdx, body)
		}
	})

	t.Run("empty omits the section entirely", func(t *testing.T) {
		body := BuildIssueBody(&Result{Description: "desc", Motivation: "motiv"})
		if strings.Contains(body, "## User Stories") {
			t.Errorf("empty UserStories should render no header or filler, got:\n%s", body)
		}
	})

	t.Run("all-blank story is skipped", func(t *testing.T) {
		body := BuildIssueBody(&Result{
			Description: "desc",
			UserStories: []Story{{Role: " ", Want: "", SoThat: "\t"}},
		})
		if strings.Contains(body, "As a") {
			t.Errorf("a story with blank role/want/so-that should be skipped, got:\n%s", body)
		}
		if strings.Contains(body, "## User Stories") {
			t.Errorf("an all-blank story should leave no orphaned header, got:\n%s", body)
		}
	})
}

// TestRun_RefusesAnEmptyElaboration: a session that ended on a question
// structures into a shell with no Description or no Acceptance Criteria. With
// --update-issue it would replace the issue's own text, so nothing is written.
func TestRun_RefusesAnEmptyElaboration(t *testing.T) {
	restore := cache.SetDir(t.TempDir())
	t.Cleanup(restore)

	patternDir := seedPatternDir(t)
	repo := fakeRepo(t, "acme", "widgets")
	gh := &githubtest.Fake{
		GetIssueFn: func(owner, name string, number int) (*github.Issue, error) {
			return &github.Issue{Owner: owner, Name: name, Number: number, Title: "T", Body: "the author's idea"}, nil
		},
		CloneRepoFn: func(ref string) (*github.Repo, error) { return repo, nil },
	}
	cl := &fakeClaude{
		fn: func(dir string, ctx Context) (*Result, error) {
			return &Result{Description: "Should the cache be per-user?"}, nil
		},
	}
	r := &Runner{Claude: cl, GitHub: gh}
	opts := baseOpts(patternDir)
	opts.UpdateMode = UpdateReplace

	err := r.Run(&bytes.Buffer{}, opts)
	if err == nil || !strings.Contains(err.Error(), "nothing was written") {
		t.Fatalf("Run = %v, want the refusal", err)
	}
	if gh.Count("EditIssueBody") != 0 {
		t.Errorf("EditIssueBody called %d times, want 0", gh.Count("EditIssueBody"))
	}
}

func TestRun_FillsTitleFromIssueWhenClaudeOmitsIt(t *testing.T) {
	restore := cache.SetDir(t.TempDir())
	t.Cleanup(restore)

	patternDir := seedPatternDir(t)
	repo := fakeRepo(t, "acme", "widgets")
	gh := &githubtest.Fake{
		GetIssueFn: func(owner, name string, number int) (*github.Issue, error) {
			return &github.Issue{Owner: owner, Name: name, Number: number, Title: "Original Title", Body: "B"}, nil
		},
		CloneRepoFn: func(ref string) (*github.Repo, error) { return repo, nil },
	}
	cl := &fakeClaude{
		fn: func(dir string, ctx Context) (*Result, error) {
			return &Result{Description: "d", AcceptanceCriteria: []string{"ac"}}, nil
		},
	}
	r := &Runner{Claude: cl, GitHub: gh}

	var out bytes.Buffer
	if err := r.Run(&out, baseOpts(patternDir)); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if !strings.Contains(out.String(), "Original Title") {
		t.Errorf("output missing original title, got:\n%s", out.String())
	}
}

func TestRun_LocalUsesCwd(t *testing.T) {
	restore := cache.SetDir(t.TempDir())
	t.Cleanup(restore)

	patternDir := seedPatternDir(t)
	repo := fakeRepo(t, "acme", "widgets")
	gh := &githubtest.Fake{
		GetIssueFn: func(owner, name string, number int) (*github.Issue, error) {
			return &github.Issue{Owner: owner, Name: name, Number: number, Title: "Title", Body: "Body", URL: "u"}, nil
		},
		CloneRepoFn: func(ref string) (*github.Repo, error) { return repo, nil },
	}
	r := &Runner{Claude: &fakeClaude{}, GitHub: gh}

	opts := baseOpts(patternDir)
	opts.Local = true
	opts.NoCache = true

	if err := r.Run(&bytes.Buffer{}, opts); err != nil {
		t.Fatalf("Run error: %v", err)
	}
	if gh.Count("UseLocalRepo") != 1 {
		t.Errorf("UseLocalRepo calls = %d, want 1", gh.Count("UseLocalRepo"))
	}
	if gh.Count("CloneRepo") != 0 {
		t.Errorf("CloneRepo calls = %d, want 0 in local mode", gh.Count("CloneRepo"))
	}
	if _, err := os.Stat(repo.Dir); err != nil {
		t.Fatalf("local checkout must survive the run: %v", err)
	}
}

// TestRun_ReviewLoop_StopsOnUnchangedDraft covers the loop's one remaining way
// to spin without improving: a refinement that hands back the draft it was
// given. Re-reviewing identical text cannot produce a different verdict, so the
// loop must stop after the first such round — spending one reviewer call, not
// three — and publish the gaps it already knows about.
func TestRun_ReviewLoop_StopsOnUnchangedDraft(t *testing.T) {
	restore := cache.SetDir(t.TempDir())
	t.Cleanup(restore)
	patternDir := seedPatternDir(t)
	gh := reviewLoopGitHub(t, fakeRepo(t, "acme", "widgets"))

	// Every call renders the same body, so the refined draft equals the prior one.
	var elabCalls int32
	cl := &fakeClaude{fn: func(dir string, ctx Context) (*Result, error) {
		atomic.AddInt32(&elabCalls, 1)
		return &Result{Title: "Title", Description: "an unmoved draft", AcceptanceCriteria: []string{"ac"}}, nil
	}}
	rv := &fakeReviewer{}
	rv.fn = func(dir string, ctx Context, draft string) (*ReviewResult, error) {
		return &ReviewResult{Score: 4, Gaps: []string{"close gap X"}, ToReachTen: "name the io.EOF path"}, nil
	}
	r := &Runner{Claude: cl, GitHub: gh, Reviewer: rv}

	opts := baseOpts(patternDir)
	opts.Review = true
	var out bytes.Buffer
	if err := r.Run(&out, opts); err != nil {
		t.Fatalf("Run error: %v", err)
	}

	if got := atomic.LoadInt32(&rv.calls); got != 1 {
		t.Errorf("reviewer calls = %d, want 1 (an unchanged draft cannot score differently)", got)
	}
	if got := atomic.LoadInt32(&elabCalls); got != 2 {
		t.Errorf("elaborate calls = %d, want 2 (initial + the one refine that changed nothing)", got)
	}
	body := out.String()
	if !strings.Contains(body, "Reviewer Notes (unresolved):") {
		t.Error("a loop that stopped short must surface its unresolved gaps, not publish silently")
	}
	if !strings.Contains(body, "close gap X") {
		t.Error("the gap the reviewer reported is missing from the published body")
	}
	if !strings.Contains(body, "**Executability score:** 4/10") {
		t.Error("the near-miss score must stay visible on the published body")
	}
}

// TestRun_ReviewLoop_KeepsTheDraftWhenARefinementFails: a refinement that ends
// on a question structures into a shell without Acceptance Criteria, and one
// that errors returns nothing. The loop must publish the draft the reviewer
// scored, with the gaps it still has, and never the shell.
func TestRun_ReviewLoop_KeepsTheDraftWhenARefinementFails(t *testing.T) {
	tests := []struct {
		name   string
		refine func() (*Result, error)
	}{
		{"no acceptance criteria", func() (*Result, error) {
			return &Result{Title: "Title", Description: "Should the cache be per-user?"}, nil
		}},
		{"blank description", func() (*Result, error) {
			return &Result{Title: "Title", Description: " \n", AcceptanceCriteria: []string{"ac"}}, nil
		}},
		{"error", func() (*Result, error) {
			return nil, errors.New("session died")
		}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			restore := cache.SetDir(t.TempDir())
			t.Cleanup(restore)
			patternDir := seedPatternDir(t)
			gh := reviewLoopGitHub(t, fakeRepo(t, "acme", "widgets"))

			cl := &fakeClaude{fn: func(dir string, ctx Context) (*Result, error) {
				if ctx.PriorDraft == "" {
					return &Result{Title: "Title", Description: "the scored draft", AcceptanceCriteria: []string{"ac"}}, nil
				}
				return tt.refine()
			}}
			rv := &fakeReviewer{fn: func(dir string, ctx Context, draft string) (*ReviewResult, error) {
				return &ReviewResult{Score: 4, Gaps: []string{"close gap X"}, ToReachTen: "name the io.EOF path"}, nil
			}}
			r := &Runner{Claude: cl, GitHub: gh, Reviewer: rv}

			opts := baseOpts(patternDir)
			opts.Review = true
			var out bytes.Buffer
			if err := r.Run(&out, opts); err != nil {
				t.Fatalf("Run error: %v", err)
			}
			if got := atomic.LoadInt32(&rv.calls); got != 1 {
				t.Errorf("reviewer calls = %d, want 1 (a failed refinement is not reviewed)", got)
			}
			s := out.String()
			if !strings.Contains(s, "the scored draft") || strings.Contains(s, "per-user") {
				t.Errorf("expected the scored draft and not the failed refinement, got:\n%s", s)
			}
			for _, want := range []string{"**Executability score:** 4/10", "close gap X", "name the io.EOF path"} {
				if !strings.Contains(s, want) {
					t.Errorf("the published draft must carry %q from its last review, got:\n%s", want, s)
				}
			}
		})
	}
}

// continuedBody and continuationComment are a house-format issue whose body
// reached GitHub's cap and continues in one comment (see github.SplitIssueBody).
const (
	continuedBody = "**Category**: feature | **Scope**: Large\n\n## Description\n\nIntro.\n\n" +
		"<!-- planwerk-agent:continued 1/2 -->\n_This body continues in a comment below (part 2 of 2: Acceptance Criteria)._\n\n" +
		"---\n\n_Elaborated by [planwerk-agent](https://github.com/planwerk/planwerk-agent) with Claude_\n"
	continuationComment = "<!-- planwerk-agent:continuation 2/2 -->\n_Issue body, continued (part 2 of 2)._\n\n" +
		"## Acceptance Criteria\n\n- [ ] Criterion from the continuation\n"
)

func TestRun_MergesContinuedSourceBody(t *testing.T) {
	restore := cache.SetDir(t.TempDir())
	t.Cleanup(restore)

	patternDir := seedPatternDir(t)
	repo := fakeRepo(t, "acme", "widgets")
	gh := &githubtest.Fake{
		GetIssueFn: func(owner, name string, number int) (*github.Issue, error) {
			return &github.Issue{Owner: owner, Name: name, Number: number, Title: "T", Body: continuedBody}, nil
		},
		IssueComments: []github.IssueComment{{ID: "c2", Body: continuationComment}},
		CloneRepoFn:   func(ref string) (*github.Repo, error) { return repo, nil },
	}
	var seen string
	cl := &fakeClaude{fn: func(dir string, ctx Context) (*Result, error) {
		seen = ctx.Issue.Body
		return &Result{Description: "d", Motivation: "m", AcceptanceCriteria: []string{"ac"}}, nil
	}}
	r := &Runner{Claude: cl, GitHub: gh}
	opts := baseOpts(patternDir)
	opts.NoCache = true
	if err := r.Run(&bytes.Buffer{}, opts); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if github.IsContinued(seen) {
		t.Error("the elaboration must see the merged body, not the continued marker")
	}
	if !strings.Contains(seen, "Criterion from the continuation") {
		t.Errorf("the continuation's section did not reach the elaboration prompt:\n%s", seen)
	}
}

func TestRun_ContinuedSourceBodyWithMissingPartAborts(t *testing.T) {
	restore := cache.SetDir(t.TempDir())
	t.Cleanup(restore)

	patternDir := seedPatternDir(t)
	gh := &githubtest.Fake{
		GetIssueFn: func(owner, name string, number int) (*github.Issue, error) {
			return &github.Issue{Owner: owner, Name: name, Number: number, Title: "T", Body: continuedBody}, nil
		},
	}
	cl := &fakeClaude{}
	r := &Runner{Claude: cl, GitHub: gh}
	opts := baseOpts(patternDir)
	opts.NoCache = true
	err := r.Run(&bytes.Buffer{}, opts)
	if err == nil || !strings.Contains(err.Error(), "missing") {
		t.Fatalf("a continued body whose part is missing must abort, got %v", err)
	}
	if atomic.LoadInt32(&cl.calls) != 0 {
		t.Error("no elaboration may run against a truncated body")
	}
}

func TestRun_UpdateReplace_ContinuesOversizedBody(t *testing.T) {
	restore := cache.SetDir(t.TempDir())
	t.Cleanup(restore)

	patternDir := seedPatternDir(t)
	repo := fakeRepo(t, "acme", "widgets")
	var (
		editedID, editedBody string
		deletedIDs           []string
	)
	gh := &githubtest.Fake{
		GetIssueFn: func(owner, name string, number int) (*github.Issue, error) {
			return &github.Issue{Owner: owner, Name: name, Number: number, Title: "T", Body: "B"}, nil
		},
		CloneRepoFn: func(ref string) (*github.Repo, error) { return repo, nil },
		// An earlier, longer write left two continuations; a plan comment sits
		// between them and must be left alone.
		IssueComments: []github.IssueComment{
			{ID: "old2", Body: "<!-- planwerk-agent:continuation 2/3 -->\n\nold two"},
			{ID: "plan", Body: "## Implementation Plan (issue #42)\n\nSTATUS: PLAN_READY"},
			{ID: "old3", Body: "<!-- planwerk-agent:continuation 3/3 -->\n\nold three"},
		},
		EditIssueCommentFn:   func(id, body string) error { editedID, editedBody = id, body; return nil },
		DeleteIssueCommentFn: func(id string) error { deletedIDs = append(deletedIDs, id); return nil },
	}
	// ~90 KB of Description: a body and exactly one continuation.
	huge := strings.Repeat("A paragraph of plan prose, repeated until the body is far over GitHub's cap.\n\n", 1150)
	cl := &fakeClaude{fn: func(dir string, ctx Context) (*Result, error) {
		return &Result{Description: huge, Motivation: "m", AcceptanceCriteria: []string{"Do the thing"}}, nil
	}}
	r := &Runner{Claude: cl, GitHub: gh}
	opts := baseOpts(patternDir)
	opts.NoCache = true
	opts.UpdateMode = UpdateReplace
	var out bytes.Buffer
	if err := r.Run(&out, opts); err != nil {
		t.Fatalf("Run: %v", err)
	}

	edits := gh.Edits()
	if len(edits) != 1 {
		t.Fatalf("EditIssueBody called %d times, want 1", len(edits))
	}
	body := edits[0]
	if len(body) > github.MaxIssueBodyLen {
		t.Errorf("the written body is %d bytes, over the %d cap", len(body), github.MaxIssueBodyLen)
	}
	if !github.IsContinued(body) {
		t.Error("an oversized body must be written with the continued marker")
	}
	if !strings.Contains(body, "_Elaborated by [planwerk-agent](") {
		t.Error("the footer must stay on the body")
	}
	if gh.Count("AddIssueComment") != 0 || editedID != "old2" || len(deletedIDs) != 1 || deletedIDs[0] != "old3" {
		t.Errorf("the first existing continuation must be rewritten and the surplus one deleted; added=%d edited=%q deleted=%v",
			gh.Count("AddIssueComment"), editedID, deletedIDs)
	}
	if !strings.Contains(editedBody, "## Acceptance Criteria") || !strings.Contains(editedBody, "- [ ] Do the thing") {
		t.Errorf("the criteria must land in the continuation:\n%s", editedBody[:200])
	}
	merged, err := github.MergeContinuations(body, []github.IssueComment{{ID: "old2", Body: editedBody}})
	if err != nil {
		t.Fatalf("merging what was written: %v", err)
	}
	if !strings.Contains(out.String(), merged) {
		t.Error("the body and its continuation must merge back into the rendered elaboration")
	}
}

func TestRun_UpdateComment_SplitsOversizedBody(t *testing.T) {
	restore := cache.SetDir(t.TempDir())
	t.Cleanup(restore)

	patternDir := seedPatternDir(t)
	repo := fakeRepo(t, "acme", "widgets")
	gh := &githubtest.Fake{
		GetIssueFn: func(owner, name string, number int) (*github.Issue, error) {
			return &github.Issue{Owner: owner, Name: name, Number: number, Title: "T", Body: "B"}, nil
		},
		CloneRepoFn: func(ref string) (*github.Repo, error) { return repo, nil },
	}
	huge := strings.Repeat("A paragraph of plan prose, repeated until the body is far over GitHub's cap.\n\n", 1150)
	cl := &fakeClaude{fn: func(dir string, ctx Context) (*Result, error) {
		return &Result{Description: huge, Motivation: "m", AcceptanceCriteria: []string{"ac"}}, nil
	}}
	r := &Runner{Claude: cl, GitHub: gh}
	opts := baseOpts(patternDir)
	opts.NoCache = true
	opts.UpdateMode = UpdateComment
	if err := r.Run(&bytes.Buffer{}, opts); err != nil {
		t.Fatalf("Run: %v", err)
	}
	comments := gh.Comments()
	if len(comments) != 2 {
		t.Fatalf("an oversized elaboration is posted as %d comment(s), want 2", len(comments))
	}
	for i, c := range comments {
		if len(c) > github.MaxIssueBodyLen {
			t.Errorf("comment %d is %d bytes, over the cap", i+1, len(c))
		}
	}
	if !strings.HasPrefix(comments[1], "<!-- planwerk-agent:continuation 2/2 -->") {
		t.Errorf("the second comment must be marked as the continuation of the first; got %q", comments[1][:60])
	}
}

func TestRun_ReviewLoop_SizeGapRefinesAcceptedDraft(t *testing.T) {
	restore := cache.SetDir(t.TempDir())
	t.Cleanup(restore)

	patternDir := seedPatternDir(t)
	repo := fakeRepo(t, "acme", "widgets")
	gh := reviewLoopGitHub(t, repo)

	long := strings.Repeat("word ", BodyBudget/5+500)
	var gapsSeen []string
	cl := &fakeClaude{fn: func(dir string, ctx Context) (*Result, error) {
		if ctx.PriorDraft == "" {
			return &Result{Description: long, Motivation: "m", AcceptanceCriteria: []string{"ac"}}, nil
		}
		gapsSeen = ctx.ReviewGaps
		return &Result{Description: "Tightened.", Motivation: "m", AcceptanceCriteria: []string{"ac"}}, nil
	}}
	// The reviewer is content with both drafts: only the size keeps the
	// first one in the loop.
	rv := &fakeReviewer{fn: func(dir string, ctx Context, draft string) (*ReviewResult, error) {
		return &ReviewResult{Score: 9}, nil
	}}
	r := &Runner{Claude: cl, GitHub: gh, Reviewer: rv}
	opts := baseOpts(patternDir)
	opts.NoCache = true
	opts.Review = true
	var out bytes.Buffer
	if err := r.Run(&out, opts); err != nil {
		t.Fatalf("Run: %v", err)
	}
	if got := atomic.LoadInt32(&cl.calls); got != 2 {
		t.Errorf("elaborate called %d times, want 2 (draft, then one size refinement)", got)
	}
	if len(gapsSeen) != 1 || !strings.HasPrefix(gapsSeen[0], "Size") || !strings.Contains(gapsSeen[0], fmt.Sprint(BodyBudget)) {
		t.Errorf("the refinement must be handed the size gap alone, got %q", gapsSeen)
	}
	if strings.Contains(out.String(), "Reviewer Notes") {
		t.Error("a refinement that came under budget leaves no unresolved gap")
	}
	if !strings.Contains(out.String(), "Tightened.") {
		t.Error("the tightened draft must be the one rendered")
	}
}

// TestRun_ReviewLoop_SizeGapStaysOutOfTheNotes: a body that never comes under
// the budget runs the loop out. The published notes say the plan scored below
// the bar, so a plan that passed carries none, and one that did not lists the
// reviewer's gaps alone: the size gap names a section only the prompt has.
func TestRun_ReviewLoop_SizeGapStaysOutOfTheNotes(t *testing.T) {
	tests := []struct {
		name      string
		review    ReviewResult
		wantScore string
		wantNotes bool
	}{
		{"passing score", ReviewResult{Score: 9}, "**Executability score:** 9/10", false},
		{"below the bar", ReviewResult{Score: 5, Gaps: []string{"close gap X"}}, "**Executability score:** 5/10", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			restore := cache.SetDir(t.TempDir())
			t.Cleanup(restore)
			patternDir := seedPatternDir(t)
			gh := reviewLoopGitHub(t, fakeRepo(t, "acme", "widgets"))

			long := strings.Repeat("word ", BodyBudget/5+500)
			var elabCalls int32
			cl := &fakeClaude{fn: func(dir string, ctx Context) (*Result, error) {
				n := atomic.AddInt32(&elabCalls, 1)
				return &Result{Title: "Title", Description: fmt.Sprintf("draft revision %d %s", n, long), AcceptanceCriteria: []string{"ac"}}, nil
			}}
			rv := &fakeReviewer{fn: func(dir string, ctx Context, draft string) (*ReviewResult, error) {
				review := tt.review
				return &review, nil
			}}
			r := &Runner{Claude: cl, GitHub: gh, Reviewer: rv}

			opts := baseOpts(patternDir)
			opts.Review = true
			opts.MaxReviewIterations = 2
			var out bytes.Buffer
			if err := r.Run(&out, opts); err != nil {
				t.Fatalf("Run error: %v", err)
			}
			if got := atomic.LoadInt32(&elabCalls); got != 2 {
				t.Errorf("elaborate calls = %d, want 2 (the size gap alone earns a refinement)", got)
			}
			s := out.String()
			if !strings.Contains(s, tt.wantScore) {
				t.Errorf("the published plan must carry %q", tt.wantScore)
			}
			if got := strings.Contains(s, "Reviewer Notes"); got != tt.wantNotes {
				t.Errorf("Reviewer Notes present = %v, want %v", got, tt.wantNotes)
			}
			if tt.wantNotes && !strings.Contains(s, "- close gap X\n") {
				t.Error("the notes must list the reviewer's own gap")
			}
			if strings.Contains(s, "Size section") {
				t.Error("the size gap must not reach the published plan")
			}
		})
	}
}

func TestRun_UpdateComment_RefusesOversizedRunOnContinuedBody(t *testing.T) {
	restore := cache.SetDir(t.TempDir())
	t.Cleanup(restore)

	patternDir := seedPatternDir(t)
	repo := fakeRepo(t, "acme", "widgets")
	newFake := func() *githubtest.Fake {
		return &githubtest.Fake{
			GetIssueFn: func(owner, name string, number int) (*github.Issue, error) {
				return &github.Issue{Owner: owner, Name: name, Number: number, Title: "T", Body: continuedBody}, nil
			},
			IssueComments: []github.IssueComment{{ID: "c2", Body: continuationComment}},
			CloneRepoFn:   func(ref string) (*github.Repo, error) { return repo, nil },
		}
	}
	huge := strings.Repeat("A paragraph of plan prose, repeated until the body is far over GitHub's cap.\n\n", 1150)

	t.Run("an oversized run is refused before anything is posted", func(t *testing.T) {
		gh := newFake()
		cl := &fakeClaude{fn: func(dir string, ctx Context) (*Result, error) {
			return &Result{Description: huge, Motivation: "m", AcceptanceCriteria: []string{"ac"}}, nil
		}}
		r := &Runner{Claude: cl, GitHub: gh}
		opts := baseOpts(patternDir)
		opts.NoCache = true
		opts.UpdateMode = UpdateComment
		err := r.Run(&bytes.Buffer{}, opts)
		if err == nil || !strings.Contains(err.Error(), "continues in comments") || !strings.Contains(err.Error(), "--update-issue") {
			t.Fatalf("a run of continuation comments on a continued body must be refused and point at --update-issue, got %v", err)
		}
		if gh.Count("AddIssueComment") != 0 {
			t.Errorf("no comment may be posted, got %d", gh.Count("AddIssueComment"))
		}
	})

	t.Run("a single comment still lands", func(t *testing.T) {
		gh := newFake()
		cl := &fakeClaude{fn: func(dir string, ctx Context) (*Result, error) {
			return &Result{Description: "d", Motivation: "m", AcceptanceCriteria: []string{"ac"}}, nil
		}}
		r := &Runner{Claude: cl, GitHub: gh}
		opts := baseOpts(patternDir)
		opts.NoCache = true
		opts.UpdateMode = UpdateComment
		if err := r.Run(&bytes.Buffer{}, opts); err != nil {
			t.Fatalf("Run: %v", err)
		}
		if gh.Count("AddIssueComment") != 1 {
			t.Errorf("a comment within the cap is posted once, got %d", gh.Count("AddIssueComment"))
		}
	})
}

// wikiSeam returns a ResolveWiki seam that yields wiki on every call.
func wikiSeam(wiki patterns.ResolvedWiki) resolveWikiFn {
	return func(_, _ string, _ patterns.WikiOptions, _ patterns.RemoteOptions) patterns.ResolvedWiki {
		return wiki
	}
}

// TestRun_MemoryDirectoryLivesForTheElaboration locks the lifetime of the
// project memory directory: the elaboration session can read the page while it
// runs, and the directory is gone when Run returns.
func TestRun_MemoryDirectoryLivesForTheElaboration(t *testing.T) {
	restore := cache.SetDir(t.TempDir())
	t.Cleanup(restore)
	gh := reviewLoopGitHub(t, fakeRepo(t, "acme", "widgets"))

	var mem patterns.MemoryCatalog
	cl := &fakeClaude{fn: func(_ string, ctx Context) (*Result, error) {
		mem = ctx.Memory
		patternstest.AssertMemoryPageReadable(t, ctx.Memory)
		return &Result{Title: "Title", Description: "d", AcceptanceCriteria: []string{"ac"}}, nil
	}}
	r := &Runner{Claude: cl, GitHub: gh, ResolveWiki: wikiSeam(patterns.ResolvedWiki{
		Repo: "acme/widgets", CommitSHA: "wikisha", MemoryPages: []patterns.MemoryPage{patternstest.MemoryPage()},
	})}

	if err := r.Run(&bytes.Buffer{}, baseOpts(seedPatternDir(t))); err != nil {
		t.Fatalf("Run error: %v", err)
	}
	if cl.calls != 1 {
		t.Fatalf("Elaborate calls = %d, want 1", cl.calls)
	}
	if !strings.HasPrefix(filepath.Base(mem.Dir), patterns.MemoryDirPrefix) || len(mem.Pages) != 1 {
		t.Fatalf("Context.Memory = %+v, want a memory directory and the one page", mem)
	}
	if _, err := os.Stat(mem.Dir); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("after Run, stat %s = %v, want not exist", mem.Dir, err)
	}
}

// TestRun_RefinementSharesTheMemoryDirectory locks one memory directory per
// run: the refinement turn that follows a failing review reads the pages from
// the directory the first elaboration was handed.
func TestRun_RefinementSharesTheMemoryDirectory(t *testing.T) {
	restore := cache.SetDir(t.TempDir())
	t.Cleanup(restore)
	gh := reviewLoopGitHub(t, fakeRepo(t, "acme", "widgets"))

	var dirs []string
	cl := &fakeClaude{fn: func(_ string, ctx Context) (*Result, error) {
		dirs = append(dirs, ctx.Memory.Dir)
		patternstest.AssertMemoryPageReadable(t, ctx.Memory)
		return &Result{Title: "Title", Description: fmt.Sprintf("draft %d", len(dirs)), AcceptanceCriteria: []string{"ac"}}, nil
	}}
	rv := &fakeReviewer{}
	rv.fn = func(string, Context, string) (*ReviewResult, error) {
		if atomic.LoadInt32(&rv.calls) == 1 {
			return &ReviewResult{Score: 4, Gaps: []string{"close gap X"}}, nil
		}
		return &ReviewResult{Score: 9}, nil
	}
	r := &Runner{Claude: cl, GitHub: gh, Reviewer: rv, ResolveWiki: wikiSeam(patterns.ResolvedWiki{
		Repo: "acme/widgets", CommitSHA: "wikisha", MemoryPages: []patterns.MemoryPage{patternstest.MemoryPage()},
	})}

	opts := baseOpts(seedPatternDir(t))
	opts.Review = true
	if err := r.Run(&bytes.Buffer{}, opts); err != nil {
		t.Fatalf("Run error: %v", err)
	}
	if len(dirs) != 2 {
		t.Fatalf("Elaborate calls = %d, want 2 (initial + one refine)", len(dirs))
	}
	if dirs[0] == "" || dirs[1] != dirs[0] {
		t.Errorf("refine call got memory directory %q, want the first call's %q", dirs[1], dirs[0])
	}
}

// TestRun_CacheHitWritesNoMemoryDirectory covers the cache-hit path with a
// resolved wiki: the second run returns before the pages are written, so it
// neither calls Claude nor leaves a memory directory.
func TestRun_CacheHitWritesNoMemoryDirectory(t *testing.T) {
	restore := cache.SetDir(t.TempDir())
	t.Cleanup(restore)
	patternDir := seedPatternDir(t)
	gh := reviewLoopGitHub(t, fakeRepo(t, "acme", "widgets"))
	tmp := patternstest.IsolateTempDir(t)

	cl := &fakeClaude{}
	r := &Runner{Claude: cl, GitHub: gh, ResolveWiki: wikiSeam(patterns.ResolvedWiki{
		Repo: "acme/widgets", CommitSHA: "wikisha", MemoryPages: []patterns.MemoryPage{patternstest.MemoryPage()},
	})}

	for i := 1; i <= 2; i++ {
		if err := r.Run(&bytes.Buffer{}, baseOpts(patternDir)); err != nil {
			t.Fatalf("Run %d error: %v", i, err)
		}
	}
	if cl.calls != 1 {
		t.Errorf("Elaborate calls = %d, want 1 (the second run is a cache hit)", cl.calls)
	}
	patternstest.AssertNoMemoryDir(t, tmp)
}

// TestRun_WikiCommitBustsCache locks the cache-key contribution of the wiki
// commit: the memory and the wiki patterns reach the prompt, so a wiki that
// moved between two otherwise identical runs must re-elaborate.
func TestRun_WikiCommitBustsCache(t *testing.T) {
	restore := cache.SetDir(t.TempDir())
	t.Cleanup(restore)
	patternDir := seedPatternDir(t)
	gh := reviewLoopGitHub(t, fakeRepo(t, "acme", "widgets"))

	commit := "wikisha-1"
	cl := &fakeClaude{}
	r := &Runner{Claude: cl, GitHub: gh}
	r.ResolveWiki = func(_, _ string, _ patterns.WikiOptions, _ patterns.RemoteOptions) patterns.ResolvedWiki {
		return patterns.ResolvedWiki{Repo: "acme/widgets", CommitSHA: commit, MemoryPages: []patterns.MemoryPage{patternstest.MemoryPage()}}
	}

	if err := r.Run(&bytes.Buffer{}, baseOpts(patternDir)); err != nil {
		t.Fatalf("first Run error: %v", err)
	}
	commit = "wikisha-2"
	if err := r.Run(&bytes.Buffer{}, baseOpts(patternDir)); err != nil {
		t.Fatalf("second Run error: %v", err)
	}
	if cl.calls != 2 {
		t.Errorf("Elaborate calls = %d, want 2 (a moved wiki misses the cache)", cl.calls)
	}
}

// TestRun_WikiWithoutACommitBypassesTheCache covers a wiki that loaded while
// its commit did not resolve. Its memory reaches the prompt, but the cache key
// would carry no wiki part, so the run neither stores its result under the key
// of a run without a wiki nor is served from that key.
func TestRun_WikiWithoutACommitBypassesTheCache(t *testing.T) {
	restore := cache.SetDir(t.TempDir())
	t.Cleanup(restore)
	patternDir := seedPatternDir(t)
	gh := reviewLoopGitHub(t, fakeRepo(t, "acme", "widgets"))

	cl := &fakeClaude{}
	unpinned := &Runner{Claude: cl, GitHub: gh, ResolveWiki: wikiSeam(patterns.ResolvedWiki{
		Repo: "acme/widgets", Dir: t.TempDir(), MemoryPages: []patterns.MemoryPage{patternstest.MemoryPage()},
	})}
	plain := &Runner{Claude: cl, GitHub: gh, ResolveWiki: wikiSeam(patterns.ResolvedWiki{})}

	steps := []struct {
		runner *Runner
		why    string
	}{
		{unpinned, "the first run elaborates"},
		{plain, "the unpinned run stored nothing under the key of a run without a wiki"},
		{unpinned, "an unpinned run is not served the plan of the run without a wiki"},
	}
	for i, step := range steps {
		if err := step.runner.Run(&bytes.Buffer{}, baseOpts(patternDir)); err != nil {
			t.Fatalf("Run %d error: %v", i+1, err)
		}
		if got := int(atomic.LoadInt32(&cl.calls)); got != i+1 {
			t.Fatalf("Elaborate calls after run %d = %d, want %d: %s", i+1, got, i+1, step.why)
		}
	}
}

// TestElaborateCacheKey_EmptyWikiCommitKeepsTheKey pins the key of a run
// without a wiki to the flag list it had before the wiki commit joined the
// key, so no existing cache entry is orphaned.
func TestElaborateCacheKey_EmptyWikiCommitKeepsTheKey(t *testing.T) {
	issue := &github.Issue{Number: 42, Title: "Title", Body: "Body"}
	want := cache.AuditKey("acme", "widgets", "elaborate@head-sha",
		"issue=42", "body="+issueFingerprint(issue), "review", "patterns=fp")

	if got := elaborateCacheKey("acme", "widgets", 42, issue, nil, "head-sha", true, "fp", "", ""); got != want {
		t.Errorf("key without a wiki commit = %s, want %s", got, want)
	}
	if got := elaborateCacheKey("acme", "widgets", 42, issue, nil, "head-sha", true, "fp", "wikisha", ""); got == want {
		t.Error("a wiki commit must change the key")
	}
}

// TestElaborateCacheKey_EmptyBrainRevisionKeepsTheKey pins the key of a run
// without the search to a flag list without a mirror part, with and without a
// wiki, so a cache entry written by a release without the search is still
// found. The flag of a revision changes the key, and so does another one.
func TestElaborateCacheKey_EmptyBrainFlagKeepsTheKey(t *testing.T) {
	issue := &github.Issue{Number: 42, Title: "Title", Body: "Body"}
	plain := cache.AuditKey("acme", "widgets", "elaborate@head-sha",
		"issue=42", "body="+issueFingerprint(issue), "patterns=fp")
	withWiki := cache.AuditKey("acme", "widgets", "elaborate@head-sha",
		"issue=42", "body="+issueFingerprint(issue), "patterns=fp", "wiki=wikisha")

	if got := elaborateCacheKey("acme", "widgets", 42, issue, nil, "head-sha", false, "fp", "", ""); got != plain {
		t.Errorf("key without a mirror revision = %s, want %s", got, plain)
	}
	if got := elaborateCacheKey("acme", "widgets", 42, issue, nil, "head-sha", false, "fp", "wikisha", ""); got != withWiki {
		t.Errorf("key with a wiki and without a mirror revision = %s, want %s", got, withWiki)
	}
	rev1 := elaborateCacheKey("acme", "widgets", 42, issue, nil, "head-sha", false, "fp", "", brainSurface("rev-1").CacheFlag())
	rev2 := elaborateCacheKey("acme", "widgets", 42, issue, nil, "head-sha", false, "fp", "", brainSurface("rev-2").CacheFlag())
	if rev1 == plain || rev2 == plain || rev1 == rev2 {
		t.Errorf("keys = %s, %s, and %s without a revision, want three different keys", rev1, rev2, plain)
	}
	// The flag is the last part of the key, as it is for the other commands.
	if want := cache.AuditKey("acme", "widgets", "elaborate@head-sha",
		"issue=42", "body="+issueFingerprint(issue), "patterns=fp", "brain=rev-1"); rev1 != want {
		t.Errorf("key with a mirror revision = %s, want %s", rev1, want)
	}
}

// brainSurface returns an enabled search surface whose mirror stands at
// revision.
func brainSurface(revision string) search.Surface {
	return search.Surface{
		Command:  "/usr/local/bin/planwerk-agent brain search acme/widgets",
		SyncedAt: "2026-10-02T09:00:00Z",
		Revision: revision,
	}
}

// TestRun_BrainSurfaceReachesTheElaborationAndTheCacheKey runs the elaboration
// with and without the brain. The surface is resolved only for a run that
// opted in and reaches the elaboration session. The mirror's revision is part
// of the cache key, and a run with the brain off, or without a finished
// mirror, keeps the key an elaboration has without the brain.
func TestRun_BrainSurfaceReachesTheElaborationAndTheCacheKey(t *testing.T) {
	restore := cache.SetDir(t.TempDir())
	t.Cleanup(restore)
	patternDir := seedPatternDir(t)
	gh := reviewLoopGitHub(t, fakeRepo(t, "acme", "widgets"))
	gh.DefaultHead = "sha-elaborate-brain"

	var sessions []search.Surface // the surface of every elaboration session, in order
	cl := &fakeClaude{fn: func(dir string, ctx Context) (*Result, error) {
		sessions = append(sessions, ctx.Brain)
		return &Result{Description: "desc", Motivation: "motiv", AcceptanceCriteria: []string{"ac"}}, nil
	}}
	var surface search.Surface
	resolved := 0
	runner := &Runner{Claude: cl, GitHub: gh, ResolveBrain: func(owner, name string) search.Surface {
		resolved++
		if owner != "acme" || name != "widgets" {
			t.Errorf("ResolveBrain(%q, %q), want acme and widgets", owner, name)
		}
		return surface
	}}

	off := baseOpts(patternDir)
	on := off
	on.Brain = true
	onNoCache := on
	onNoCache.NoCache = true
	plainKey := elaborateCacheKey("acme", "widgets", 42, &github.Issue{Title: "Title", Body: "Body"}, nil, gh.DefaultHead, false,
		patterns.Fingerprint(off.PatternDirs, off.NoRepoPatterns, off.NoLocalPatterns, off.MaxPatterns), "", "")
	plainKeyHolds := func() bool {
		_, ok := cache.GetRaw(plainKey, 0)
		return ok
	}

	rev1, rev2 := brainSurface("rev-1"), brainSurface("rev-2")
	steps := []struct {
		why          string
		opts         Options
		surface      search.Surface // what the seam answers
		wantSessions int
		wantResolved int
		wantPlainKey bool // the key of a run without the brain holds a result
	}{
		{"the first run with the brain starts a session", on, rev1, 1, 1, false},
		{"the same revision is served from the cache", on, rev1, 1, 2, false},
		{"another revision starts a session again", on, rev2, 2, 3, false},
		{"a run with the brain off starts a session and resolves nothing", off, rev2, 3, 3, true},
		{"a run with the brain off is served from its own entry", off, rev2, 3, 3, true},
		{"a run without a finished mirror has the key of a run with the brain off", on, search.Surface{}, 3, 4, true},
		{"without the cache, that run hands its session no search", onNoCache, search.Surface{}, 4, 5, true},
	}
	for _, step := range steps {
		surface = step.surface
		if err := runner.Run(&bytes.Buffer{}, step.opts); err != nil {
			t.Fatalf("%s: Run returned error: %v", step.why, err)
		}
		if len(sessions) != step.wantSessions || resolved != step.wantResolved {
			t.Fatalf("%s: %d sessions and %d resolves, want %d and %d", step.why, len(sessions), resolved, step.wantSessions, step.wantResolved)
		}
		if got := plainKeyHolds(); got != step.wantPlainKey {
			t.Fatalf("%s: the key of a run without the brain holds a result = %v, want %v", step.why, got, step.wantPlainKey)
		}
	}
	if want := []search.Surface{rev1, rev2, {}, {}}; !slices.Equal(sessions, want) {
		t.Errorf("the sessions were handed %+v, want %+v", sessions, want)
	}
}

// TestRun_BrainSurfaceReachesEveryRefinementTurn locks that the elaboration
// and the refinement turns of the reviewer loop share the surface.
func TestRun_BrainSurfaceReachesEveryRefinementTurn(t *testing.T) {
	restore := cache.SetDir(t.TempDir())
	t.Cleanup(restore)
	patternDir := seedPatternDir(t)
	gh := reviewLoopGitHub(t, fakeRepo(t, "acme", "widgets"))

	var sessions []search.Surface
	cl := &fakeClaude{fn: func(dir string, ctx Context) (*Result, error) {
		sessions = append(sessions, ctx.Brain)
		return &Result{Description: fmt.Sprintf("draft %d", len(sessions)), Motivation: "motiv", AcceptanceCriteria: []string{"ac"}}, nil
	}}
	reviews := 0
	rv := &fakeReviewer{fn: func(dir string, ctx Context, draft string) (*ReviewResult, error) {
		reviews++
		if reviews == 1 {
			return &ReviewResult{Score: 5, Gaps: []string{"name the files"}}, nil
		}
		return &ReviewResult{Score: 9}, nil
	}}
	surface := brainSurface("rev-1")
	runner := &Runner{Claude: cl, GitHub: gh, Reviewer: rv, ResolveBrain: func(_, _ string) search.Surface { return surface }}

	opts := baseOpts(patternDir)
	opts.Brain, opts.Review = true, true
	if err := runner.Run(&bytes.Buffer{}, opts); err != nil {
		t.Fatalf("Run returned error: %v", err)
	}
	if want := []search.Surface{surface, surface}; !slices.Equal(sessions, want) {
		t.Errorf("the elaboration and its refinement were handed %+v, want %+v", sessions, want)
	}
}

// TestRun_WikiPatternsReachTheContext locks the wiki tier of the pattern
// load: a pattern file under the resolved wiki's review_patterns/ is part of
// the catalog the elaboration is grounded in.
func TestRun_WikiPatternsReachTheContext(t *testing.T) {
	restore := cache.SetDir(t.TempDir())
	t.Cleanup(restore)
	gh := reviewLoopGitHub(t, fakeRepo(t, "acme", "widgets"))

	wikiPatterns := t.TempDir()
	body := "# Review Pattern: Wiki only rule\n\n**Review-Area**: meta\n\n## Rule\nA wiki pattern reaches the elaborate Context.\n"
	if err := os.WriteFile(filepath.Join(wikiPatterns, "wiki-only.md"), []byte(body), 0o600); err != nil {
		t.Fatalf("writing wiki pattern: %v", err)
	}

	var got []patterns.Pattern
	cl := &fakeClaude{fn: func(_ string, ctx Context) (*Result, error) {
		got = ctx.Patterns
		return &Result{Title: "Title", Description: "d", AcceptanceCriteria: []string{"ac"}}, nil
	}}
	r := &Runner{Claude: cl, GitHub: gh, ResolveWiki: wikiSeam(patterns.ResolvedWiki{
		Repo: "acme/widgets", CommitSHA: "wikisha", PatternsDir: wikiPatterns,
	})}

	opts := baseOpts("")
	opts.PatternDirs = nil
	if err := r.Run(&bytes.Buffer{}, opts); err != nil {
		t.Fatalf("Run error: %v", err)
	}
	if len(got) != 1 || got[0].Name != "Wiki only rule" {
		t.Errorf("Context.Patterns = %+v, want the one wiki pattern", got)
	}
}

// TestRun_DisabledWikiLeavesMemoryZero covers the run without a wiki: the
// zero ResolvedWiki (disabled, uninitialized, or unresolvable) hands the
// session no memory, and the run succeeds.
func TestRun_DisabledWikiLeavesMemoryZero(t *testing.T) {
	restore := cache.SetDir(t.TempDir())
	t.Cleanup(restore)
	gh := reviewLoopGitHub(t, fakeRepo(t, "acme", "widgets"))
	tmp := patternstest.IsolateTempDir(t)

	mem := patterns.MemoryCatalog{Dir: "unset"}
	cl := &fakeClaude{fn: func(_ string, ctx Context) (*Result, error) {
		mem = ctx.Memory
		return &Result{Title: "Title", Description: "d", AcceptanceCriteria: []string{"ac"}}, nil
	}}
	r := &Runner{Claude: cl, GitHub: gh, ResolveWiki: wikiSeam(patterns.ResolvedWiki{})}

	if err := r.Run(&bytes.Buffer{}, baseOpts(seedPatternDir(t))); err != nil {
		t.Fatalf("Run error: %v", err)
	}
	if !reflect.DeepEqual(mem, patterns.MemoryCatalog{}) {
		t.Errorf("Context.Memory = %+v, want the zero MemoryCatalog", mem)
	}
	patternstest.AssertNoMemoryDir(t, tmp)
}

// TestRun_ElaborateErrorRemovesTheMemoryDirectory covers the failing
// elaboration: Run wraps the error and still removes the memory directory.
func TestRun_ElaborateErrorRemovesTheMemoryDirectory(t *testing.T) {
	restore := cache.SetDir(t.TempDir())
	t.Cleanup(restore)
	gh := reviewLoopGitHub(t, fakeRepo(t, "acme", "widgets"))
	tmp := patternstest.IsolateTempDir(t)

	boom := errors.New("claude exploded")
	cl := &fakeClaude{fn: func(_ string, ctx Context) (*Result, error) {
		patternstest.AssertMemoryPageReadable(t, ctx.Memory)
		return nil, boom
	}}
	r := &Runner{Claude: cl, GitHub: gh, ResolveWiki: wikiSeam(patterns.ResolvedWiki{
		Repo: "acme/widgets", CommitSHA: "wikisha", MemoryPages: []patterns.MemoryPage{patternstest.MemoryPage()},
	})}

	err := r.Run(&bytes.Buffer{}, baseOpts(seedPatternDir(t)))
	if !errors.Is(err, boom) || !strings.HasPrefix(err.Error(), "claude elaborate:") {
		t.Fatalf("Run error = %v, want \"claude elaborate:\" wrapping the session error", err)
	}
	patternstest.AssertNoMemoryDir(t, tmp)
}

// TestRun_PassesWikiOptionsToTheSeam locks the wiring of the wiki opt-in: the
// resolver sees the issue's repository and the options the command resolved.
func TestRun_PassesWikiOptionsToTheSeam(t *testing.T) {
	restore := cache.SetDir(t.TempDir())
	t.Cleanup(restore)
	gh := reviewLoopGitHub(t, fakeRepo(t, "acme", "widgets"))

	var gotRepo string
	var gotWiki patterns.WikiOptions
	r := &Runner{Claude: &fakeClaude{}, GitHub: gh}
	r.ResolveWiki = func(owner, name string, wopts patterns.WikiOptions, _ patterns.RemoteOptions) patterns.ResolvedWiki {
		gotRepo, gotWiki = owner+"/"+name, wopts
		return patterns.ResolvedWiki{}
	}

	opts := baseOpts(seedPatternDir(t))
	opts.Wiki = patterns.WikiOptions{Enabled: true, Repo: "acme/handbook", Ref: "v1"}
	if err := r.Run(&bytes.Buffer{}, opts); err != nil {
		t.Fatalf("Run error: %v", err)
	}
	if gotRepo != "acme/widgets" || gotWiki != opts.Wiki {
		t.Errorf("resolver got %s and %+v, want acme/widgets and %+v", gotRepo, gotWiki, opts.Wiki)
	}
}
