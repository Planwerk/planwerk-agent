package reviewprepared

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/planwerk/planwerk-agent/internal/github"
	"github.com/planwerk/planwerk-agent/internal/github/githubtest"
	"github.com/planwerk/planwerk-agent/internal/planwerk"
	"github.com/planwerk/planwerk-agent/internal/report"
)

// fakeClaude is a scripted ClaudeReviewer for full Run tests.
type fakeClaude struct {
	calls atomic.Int32
	fn    func(dir string, ctx AnalysisContext) (*Result, error)
}

func (f *fakeClaude) ReviewPrepared(dir string, ctx AnalysisContext) (*Result, error) {
	f.calls.Add(1)
	if f.fn == nil {
		return &Result{}, nil
	}
	return f.fn(dir, ctx)
}

func TestAssignIDs_SeverityPrefixesAndCounters(t *testing.T) {
	r := &Result{
		Features: []FeatureReview{
			{
				FeatureID: "PX-0001",
				Findings: []Finding{
					{Severity: report.SeverityCritical, Title: "a"},
					{Severity: report.SeverityWarning, Title: "b"},
				},
			},
			{
				FeatureID: "PX-0002",
				Findings: []Finding{
					{Severity: report.SeverityCritical, Title: "c"},
					{Severity: "info", Title: "d"}, // lowercase normalisation
				},
			},
		},
	}
	assignIDs(r)

	got := []string{}
	for _, fr := range r.Features {
		for _, f := range fr.Findings {
			got = append(got, string(f.Severity)+":"+f.ID)
		}
	}
	want := []string{"CRITICAL:C-001", "WARNING:W-001", "CRITICAL:C-002", "INFO:I-001"}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Errorf("ids = %v, want %v", got, want)
	}
}

func TestFilterBySeverity_DropsBelowThreshold(t *testing.T) {
	r := &Result{
		Features: []FeatureReview{{
			Findings: []Finding{
				{Severity: report.SeverityInfo, Title: "info"},
				{Severity: report.SeverityWarning, Title: "warn"},
				{Severity: report.SeverityCritical, Title: "crit"},
			},
		}},
	}
	filterBySeverity(r, report.SeverityWarning)
	titles := []string{}
	for _, f := range r.Features[0].Findings {
		titles = append(titles, f.Title)
	}
	if strings.Join(titles, ",") != "warn,crit" {
		t.Errorf("after warning filter got %v, want [warn crit]", titles)
	}
}

func TestBuildCacheKey_DifferentiatesFilters(t *testing.T) {
	a := buildCacheKey("o", "r", "abc", Options{})
	b := buildCacheKey("o", "r", "abc", Options{FeatureID: "PX-0001"})
	c := buildCacheKey("o", "r", "abc", Options{FilePath: "/tmp/PX-0001-foo.json"})
	d := buildCacheKey("o", "r", "abc", Options{FeatureID: "PX-0001", FilePath: "/tmp/PX-0001-foo.json"})
	all := map[string]bool{a: true, b: true, c: true, d: true}
	if len(all) != 4 {
		t.Errorf("expected 4 distinct cache keys for distinct filter combos, got %v", all)
	}
}

func TestEnsureTrailingNewline(t *testing.T) {
	if got := string(ensureTrailingNewline([]byte(""))); got != "" {
		t.Errorf("empty input should stay empty, got %q", got)
	}
	if got := string(ensureTrailingNewline([]byte("x"))); got != "x\n" {
		t.Errorf("missing newline should be appended, got %q", got)
	}
	if got := string(ensureTrailingNewline([]byte("x\n"))); got != "x\n" {
		t.Errorf("existing newline should be preserved once, got %q", got)
	}
}

func TestIndentJSON_PrettyPrintsCompactInput(t *testing.T) {
	in := json.RawMessage(`{"feature_id":"PX-0001","title":"Foo"}`)
	out, err := indentJSON(in)
	if err != nil {
		t.Fatalf("indentJSON: %v", err)
	}
	want := "{\n  \"feature_id\": \"PX-0001\",\n  \"title\": \"Foo\"\n}"
	if string(out) != want {
		t.Errorf("indented JSON = %q, want %q", string(out), want)
	}
}

func TestOpenPR_SkipsWhenNoImprovements(t *testing.T) {
	r := &Runner{GitHub: &githubtest.Fake{}}
	url, err := r.openPR(&github.Repo{Owner: "o", Name: "n", Dir: t.TempDir()},
		&Result{Features: []FeatureReview{{FeatureID: "PX-0001", FeatureFile: "f.json"}}},
		Options{CreatePR: true})
	if err != nil {
		t.Fatalf("openPR: %v", err)
	}
	if url != "" {
		t.Errorf("expected empty URL when no improvements present, got %q", url)
	}
}

// TestOpenPR_SkipsAFeatureWithoutAnInputFile: the file an improved spec is
// committed to is the input spec's. A feature that matched no input spec has
// none, and a name that leaves the features directory is never a file name.
func TestOpenPR_SkipsAFeatureWithoutAnInputFile(t *testing.T) {
	for _, file := range []string{"", "../outside.json", "nested/PX-0001.json"} {
		gh := &githubtest.Fake{}
		r := &Runner{GitHub: gh}
		res := &Result{Features: []FeatureReview{{
			FeatureID:    "PX-0001",
			FeatureFile:  file,
			ImprovedJSON: json.RawMessage(`{"feature_id":"PX-0001","status":"prepared"}`),
		}}}
		url, err := r.openPR(&github.Repo{Owner: "o", Name: "n", Dir: t.TempDir()}, res, Options{CreatePR: true})
		if err != nil {
			t.Fatalf("file %q: openPR: %v", file, err)
		}
		if url != "" || len(gh.ImprovementPRs()) != 0 {
			t.Errorf("file %q: an improved spec without an input file was committed", file)
		}
	}
}

func TestOpenPR_PassesFormattedFiles(t *testing.T) {
	gh := &githubtest.Fake{}
	r := &Runner{GitHub: gh}
	improved := json.RawMessage(`{"feature_id":"PX-0001","status":"prepared"}`)
	res := &Result{
		Features: []FeatureReview{{
			FeatureID:    "PX-0001",
			FeatureFile:  "PX-0001-foo.json",
			Title:        "Foo",
			ImprovedJSON: improved,
		}},
	}

	url, err := r.openPR(&github.Repo{Owner: "o", Name: "n", Dir: t.TempDir()}, res, Options{CreatePR: true})
	if err != nil {
		t.Fatalf("openPR: %v", err)
	}
	if url == "" {
		t.Fatalf("expected URL from fake gh client")
	}
	prs := gh.ImprovementPRs()
	if len(prs) != 1 || len(prs[0].Files) != 1 {
		t.Fatalf("expected 1 file passed to gh client, got %+v", prs)
	}
	got := prs[0].Files[0]
	if got.RelativePath != ".planwerk/features/PX-0001-foo.json" {
		t.Errorf("unexpected path %q", got.RelativePath)
	}
	if !bytes.Contains(got.Content, []byte("\"feature_id\": \"PX-0001\"")) {
		t.Errorf("expected pretty-printed JSON, got %q", string(got.Content))
	}
	if got.Content[len(got.Content)-1] != '\n' {
		t.Errorf("expected trailing newline in file content")
	}
}

// The rewrite may leave an INFO finding out, so the pull request lists the
// findings without claiming that each one was addressed.
func TestBuildPRBody_DoesNotClaimEveryFindingIsAddressed(t *testing.T) {
	body := buildPRBody(&Result{Features: []FeatureReview{{
		FeatureID:    "PX-0001",
		Title:        "Foo",
		ImprovedJSON: json.RawMessage(`{"feature_id":"PX-0001"}`),
		Findings: []Finding{
			{ID: "W-001", Severity: report.SeverityWarning, Category: "stories", Title: "Vague criterion"},
			{ID: "I-001", Severity: report.SeverityInfo, Category: "other", Title: "Missing summary"},
		},
	}}})
	for _, want := range []string{
		"Findings on this spec:\n\n",
		"- **WARNING** [W-001/stories] Vague criterion\n",
		"- **INFO** [I-001/other] Missing summary\n",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("body missing %q, got:\n%s", want, body)
		}
	}
	if strings.Contains(strings.ToLower(body), "addressed") {
		t.Errorf("body must not claim that the findings were addressed, got:\n%s", body)
	}
}

func TestRun_LocalWithCreatePR(t *testing.T) {
	dir := t.TempDir()
	writeFeature(t, dir, "PX-0001-prepared.json", planwerk.Feature{FeatureID: "PX-0001", Status: "prepared", Title: "Foo"})

	gh := &githubtest.Fake{Dir: dir}
	cl := &fakeClaude{fn: func(_ string, ctx AnalysisContext) (*Result, error) {
		if !ctx.IncludeImproved {
			t.Error("IncludeImproved must be set when --create-pr is on")
		}
		return &Result{Features: []FeatureReview{{
			FeatureID:    "PX-0001",
			FeatureFile:  "PX-0001-prepared.json",
			Title:        "Foo",
			ImprovedJSON: json.RawMessage(`{"feature_id":"PX-0001","status":"prepared"}`),
		}}}, nil
	}}
	r := &Runner{Claude: cl, GitHub: gh}

	opts := Options{
		RepoRef:         "o/n",
		NoLocalPatterns: true,
		NoRepoPatterns:  true,
		Format:          "markdown",
		Version:         "test",
		Local:           true,
		CreatePR:        true,
	}
	var out bytes.Buffer
	if err := r.Run(&out, opts); err != nil {
		t.Fatalf("Run returned error: %v", err)
	}
	if gh.Count("UseLocalRepo") != 1 {
		t.Errorf("UseLocalRepo calls = %d, want 1", gh.Count("UseLocalRepo"))
	}
	if gh.Count("CloneRepo") != 0 {
		t.Errorf("CloneRepo calls = %d, want 0 in local mode", gh.Count("CloneRepo"))
	}
	if len(gh.ImprovementPRs()) == 0 {
		t.Error("expected a PR to be opened when an improved feature is present")
	}
	// The local working tree must survive: every Cleanup is a no-op when Local.
	if _, err := os.Stat(dir); err != nil {
		t.Fatalf("local checkout must survive --local --create-pr: %v", err)
	}
}

// TestRun_CreatePRSkipsARewriteOfAnotherFeature: an improved JSON that is not a
// rewrite of its own feature (here, another feature's id) is never committed
// over the author's file.
func TestRun_CreatePRSkipsARewriteOfAnotherFeature(t *testing.T) {
	dir := t.TempDir()
	writeFeature(t, dir, "PX-0001-prepared.json", planwerk.Feature{FeatureID: "PX-0001", Status: "prepared", Title: "Foo"})

	gh := &githubtest.Fake{Dir: dir}
	cl := &fakeClaude{fn: func(_ string, _ AnalysisContext) (*Result, error) {
		return &Result{Features: []FeatureReview{{
			FeatureID:    "PX-0001",
			FeatureFile:  "PX-0001-prepared.json",
			Title:        "Foo",
			ImprovedJSON: json.RawMessage(`{"feature_id":"PX-9999","status":"prepared"}`),
		}}}, nil
	}}
	r := &Runner{Claude: cl, GitHub: gh}

	opts := Options{RepoRef: "o/n", NoLocalPatterns: true, NoRepoPatterns: true, Format: "markdown", Version: "test", Local: true, CreatePR: true}
	if err := r.Run(&bytes.Buffer{}, opts); err != nil {
		t.Fatalf("Run returned error: %v", err)
	}
	if n := len(gh.ImprovementPRs()); n != 0 {
		t.Errorf("opened %d PR(s), want none for a rewrite of another feature", n)
	}
}

// TestRun_CreatePRCleansUpTheCloneOnFailure is the regression test for the
// leaked temp clone: cleanup used to be deferred only when --create-pr was
// OFF, so on the --create-pr path nothing was registered and any failure
// between the clone and openPR left the working tree behind. defer runs at
// function exit, which is after openPR has committed and pushed, so one
// unconditional defer covers both paths.
func TestRun_CreatePRCleansUpTheCloneOnFailure(t *testing.T) {
	clone := t.TempDir()
	writeFeature(t, clone, "PX-0001-prepared.json", planwerk.Feature{FeatureID: "PX-0001", Status: "prepared", Title: "Foo"})

	gh := &githubtest.Fake{Dir: clone} // CloneRepo returns a non-Local repo
	cl := &fakeClaude{fn: func(string, AnalysisContext) (*Result, error) {
		return nil, errors.New("claude unavailable")
	}}
	r := &Runner{Claude: cl, GitHub: gh}

	var out bytes.Buffer
	err := r.Run(&out, Options{
		RepoRef:         "o/n",
		NoLocalPatterns: true,
		NoRepoPatterns:  true,
		Format:          "markdown",
		NoCache:         true,
		CreatePR:        true,
	})
	if err == nil {
		t.Fatal("expected the run to fail")
	}
	if _, statErr := os.Stat(clone); !os.IsNotExist(statErr) {
		t.Errorf("temp clone %s survived a failed --create-pr run: %v", clone, statErr)
	}
}

// TestRun_PassesPatternCatalogToClaude locks that a review-prepared run writes
// the loaded patterns to a catalog the session can read, and removes it when
// Run returns.
func TestRun_PassesPatternCatalogToClaude(t *testing.T) {
	patternDir := t.TempDir()
	body := "# Review Pattern: Sample wiring check\n\n**Review-Area**: meta\n\n## Rule\nWired patterns must reach the review-prepared context.\n"
	if err := os.WriteFile(filepath.Join(patternDir, "sample.md"), []byte(body), 0o600); err != nil {
		t.Fatalf("write pattern: %v", err)
	}
	dir := t.TempDir()
	writeFeature(t, dir, "PX-0001-prepared.json", planwerk.Feature{FeatureID: "PX-0001", Status: "prepared", Title: "Foo"})

	gh := &githubtest.Fake{Dir: dir}
	var catalogDir string
	cl := &fakeClaude{fn: func(_ string, ctx AnalysisContext) (*Result, error) {
		if len(ctx.Patterns) != 1 {
			t.Errorf("ctx.Patterns len = %d, want 1 (wiring broken)", len(ctx.Patterns))
		}
		catalogDir = ctx.Catalog.Dir
		if catalogDir == "" {
			t.Error("ctx.Catalog.Dir is empty, want the catalog Run wrote")
		} else if _, err := os.Stat(filepath.Join(catalogDir, "sample-wiring-check.md")); err != nil {
			t.Errorf("stat sample-wiring-check.md in the catalog during the session: %v, want the file on disk", err)
		}
		return &Result{}, nil
	}}
	r := &Runner{Claude: cl, GitHub: gh}

	opts := Options{
		RepoRef:         "o/n",
		PatternDirs:     []string{patternDir},
		NoLocalPatterns: true,
		NoRepoPatterns:  true,
		Format:          "markdown",
		Version:         "test",
		Local:           true,
		NoCache:         true,
	}
	if err := r.Run(&bytes.Buffer{}, opts); err != nil {
		t.Fatalf("Run returned error: %v", err)
	}
	if n := cl.calls.Load(); n != 1 {
		t.Fatalf("ReviewPrepared calls = %d, want 1", n)
	}
	if catalogDir == "" {
		t.Fatal("ctx.Catalog.Dir is empty, want the catalog Run wrote")
	}
	if _, statErr := os.Stat(catalogDir); !os.IsNotExist(statErr) {
		t.Errorf("catalog %s survived the run: %v, want it removed when Run returns", catalogDir, statErr)
	}
}
