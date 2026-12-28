package address

import (
	"bytes"
	"fmt"
	"github.com/planwerk/planwerk-agent/internal/github"
	"github.com/planwerk/planwerk-agent/internal/github/githubtest"
	"github.com/planwerk/planwerk-agent/internal/gitref/gitreftest"
	"io"
	"strings"
	"testing"
)

// barePromptRunner returns a Runner whose GitHub fake clones into a throwaway
// dir so PrintBarePrompt can run detect.Technologies + patterns.LoadFiltered
// without hitting the network.
func barePromptRunner(t *testing.T) *Runner {
	t.Helper()
	gh := &githubtest.Fake{PR: github.PR{HeadBranch: "feat/x"}, Dir: t.TempDir()}
	return newRunner(gh, &fakeClaude{})
}

func TestPrintBarePrompt_WritesPromptForRef(t *testing.T) {
	r := barePromptRunner(t)
	build := func(ctx BareContext) string {
		return "BARE repo=" + ctx.RepoFullName + " pr=" + itoa(ctx.PRNumber)
	}
	var buf bytes.Buffer
	if err := r.PrintBarePrompt(&buf, Options{PRRef: "https://github.com/owner/repo/pull/42"}, build); err != nil {
		t.Fatalf("PrintBarePrompt returned %v, want nil", err)
	}
	out := buf.String()
	if !strings.HasPrefix(out, "BARE repo=owner/repo pr=42") {
		t.Errorf("expected rendered bare prompt with parsed ref, got: %q", out)
	}
	if !strings.HasSuffix(out, "\n") {
		t.Errorf("output should end with a newline, got: %q", out)
	}
}

func TestPrintBarePrompt_RejectsBadRef(t *testing.T) {
	r := barePromptRunner(t)
	err := r.PrintBarePrompt(io.Discard, Options{PRRef: "not-a-ref"}, func(BareContext) string { return "" })
	if err == nil || !strings.Contains(err.Error(), "parsing PR ref") {
		t.Fatalf("expected parsing error, got %v", err)
	}
}

func TestPrintBarePrompt_RequiresBuilder(t *testing.T) {
	r := barePromptRunner(t)
	err := r.PrintBarePrompt(io.Discard, Options{PRRef: "owner/repo#1"}, nil)
	if err == nil || !strings.Contains(err.Error(), "prompt builder") {
		t.Fatalf("expected builder-required error, got %v", err)
	}
}

func TestPrintBarePrompt_ReadsTheTrailerBan(t *testing.T) {
	gh := &githubtest.Fake{
		PR:  github.PR{HeadBranch: "feat/x", BaseBranch: "main"},
		Dir: checkoutWithBase(t, trailerBanAgents),
	}
	r := newRunner(gh, &fakeClaude{})
	var got BareContext
	build := func(ctx BareContext) string {
		got = ctx
		return "ok"
	}
	if err := r.PrintBarePrompt(io.Discard, Options{PRRef: "o/r#1"}, build); err != nil {
		t.Fatalf("PrintBarePrompt returned %v, want nil", err)
	}
	if got.AITrailersForbiddenBy != trailerBanFile {
		t.Errorf("BareContext.AITrailersForbiddenBy = %q, want AGENTS.md", got.AITrailersForbiddenBy)
	}
}

// TestPrintBarePrompt_ReadsRepoPatternsFromTheBase: the pasted session treats
// the catalog as binding, so it lists the pattern the base branch holds and not
// the one the pull request's head adds (decision 97).
func TestPrintBarePrompt_ReadsRepoPatternsFromTheBase(t *testing.T) {
	const pattern = "# Review Pattern: %s\n\n**Review-Area**: security\n**Detection-Hint**: x\n**Severity**: WARNING\n**Category**: review\n\n## Rule\nx\n"
	dir := gitreftest.Repo(t, map[string]string{
		".planwerk/review_patterns/auth.md": fmt.Sprintf(pattern, "Base Pattern"),
	})
	gitreftest.Remote(t, dir)
	gitreftest.Write(t, dir, ".planwerk/review_patterns/head.md", fmt.Sprintf(pattern, "Head Pattern"))
	gh := &githubtest.Fake{PR: github.PR{HeadBranch: "feat/x", HeadSHA: "h", BaseBranch: "main"}, Dir: dir}

	var got BareContext
	build := func(ctx BareContext) string {
		got = ctx
		return "ok"
	}
	opts := Options{PRRef: "o/r#1", NoLocalPatterns: true}
	if err := newRunner(gh, &fakeClaude{}).PrintBarePrompt(io.Discard, opts, build); err != nil {
		t.Fatalf("PrintBarePrompt returned %v, want nil", err)
	}
	if len(got.PatternCatalog) != 1 || got.PatternCatalog[0].Name != "Base Pattern" ||
		got.PatternCatalog[0].LocalPath != ".planwerk/review_patterns/auth.md" || !got.HasRepoLocalRefs {
		t.Errorf("catalog = %+v (repo-local %t), want only the base's pattern by its repository path", got.PatternCatalog, got.HasRepoLocalRefs)
	}
	if got.BaseBranch != "main" {
		t.Errorf("BareContext.BaseBranch = %q, want main", got.BaseBranch)
	}
}
