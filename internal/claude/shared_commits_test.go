package claude

import (
	"strings"
	"testing"

	"github.com/planwerk/planwerk-agent/internal/fix"
)

// sharedCommitsDoc is the commit doctrine the `fix` skill reads. The skill and
// the fix prompts drive the same git operations from two sources — a SKILL.md
// the Claude Code plugin ships, and the Go builders in this package — so the two
// are free to drift. They may not. A commit whose trailers are ordered wrongly,
// or a force-push that is not leased, is the same defect whichever session made
// it. This is the elaborate/issue-format.md arrangement applied to commits:
// duplication bounded mechanically rather than by discipline.
const sharedCommitsDoc = "../../plugins/planwerk/shared/commits.md"

// sharedCommitsFoldDoc carries the half of that doctrine the repairing skills
// read: folding a change into the commit that caused it, publishing the fold,
// and repairing the SHA references it stranded. It is a separate document
// because only `fix` needs it, but it is the same doctrine, so it is pinned the
// same way.
const sharedCommitsFoldDoc = "../../plugins/planwerk/shared/commits-fold.md"

// TestSharedCommitsDocMatchesTrailerBlock fails when the shared commit doctrine
// and commitTrailerBlock stop agreeing on the trailer convention. Each marker
// is a distinct rule, so a failure names the rule that went missing rather than
// reporting that two blobs differ.
func TestSharedCommitsDocMatchesTrailerBlock(t *testing.T) {
	doc := readSharedDoc(t, sharedCommitsDoc)
	block := commitTrailerBlock("")

	for _, tc := range []struct {
		rule   string
		marker string
	}{
		{"the Assisted-by trailer names Claude", "Assisted-by: Claude"},
		{"the model id is appended when known", "claude-opus-5-6"},
		{"git commit -s supplies the sign-off", "Signed-off-by"},
		{"the sign-off comes from `-s`", "`-s`"},
		{"--trailer is rejected because it lands after the sign-off", "--trailer"},
		{"Co-authored-by is banned", "Co-authored-by"},
	} {
		if !strings.Contains(doc, tc.marker) {
			t.Errorf("%s: %s does not mention %q", tc.rule, sharedCommitsDoc, tc.marker)
		}
		if !strings.Contains(block, tc.marker) {
			t.Errorf("%s: commitTrailerBlock(\"\") does not mention %q", tc.rule, tc.marker)
		}
	}

	// A repository that forbids AI trailers wins over the convention, in the
	// skills as in the prompts (decision 150).
	const ban = "forbids attributing commits to an AI"
	if !strings.Contains(doc, ban) {
		t.Errorf("the repository's ban on AI trailers wins: %s does not mention %q", sharedCommitsDoc, ban)
	}
	if banned := commitTrailerBlock(goldenAITrailersForbiddenBy); !strings.Contains(banned, ban) {
		t.Errorf("the repository's ban on AI trailers wins: commitTrailerBlock(%q) does not mention %q", goldenAITrailersForbiddenBy, ban)
	}
}

// TestSharedCommitsDocMatchesMessageShape fails when the skills and the
// implement sessions stop agreeing on the shape of a commit message. The
// skills read it from commits.md, The message; the implement prompt carries it
// in its "Commits tell the story" pattern. /planwerk:restructure rewrites a
// branch's messages into this shape, so a drift would leave a restructured
// branch and an implemented one telling their changes two ways.
func TestSharedCommitsDocMatchesMessageShape(t *testing.T) {
	doc := readSharedDoc(t, sharedCommitsDoc)
	prompt := implementThinkingPatterns()

	for _, tc := range []struct {
		rule   string
		marker string
	}{
		{"the subject is in the imperative", "imperative"},
		{"every line stays within 72 characters", "72 characters or fewer"},
	} {
		if !strings.Contains(prose(doc), prose(tc.marker)) {
			t.Errorf("%s: %s does not mention %q", tc.rule, sharedCommitsDoc, tc.marker)
		}
		if !strings.Contains(prose(prompt), prose(tc.marker)) {
			t.Errorf("%s: implementThinkingPatterns() does not mention %q", tc.rule, tc.marker)
		}
	}
	if !strings.Contains(doc, "## The message") {
		t.Errorf("%s has no \"## The message\" section, which the skills cite by name", sharedCommitsDoc)
	}
}

// TestSharedCommitsDocMatchesFoldDiscipline fails when the shared doctrine and
// the bare fix prompt stop agreeing on how a fix is folded into the commit that
// caused it and published. The bare prompt is the one a human pastes into a
// manual session, which is the closest thing the Go side has to the skill.
func TestSharedCommitsDocMatchesFoldDiscipline(t *testing.T) {
	doc := readSharedDoc(t, sharedCommitsFoldDoc)
	prompt := BuildBareFixPrompt(fix.BareContext{RepoFullName: "o/r", PRNumber: 1, Fixup: true})

	for _, tc := range []struct {
		rule   string
		marker string
	}{
		{"a change is recorded as a fixup of its target commit", "git commit --fixup="},
		{"the fold runs without opening an editor", "GIT_SEQUENCE_EDITOR=true"},
		{"the rebase is bounded by the merge-base", "git merge-base origin/"},
		{"the fold is published with a named lease", "git push --force-with-lease=<head-branch>:<old-head> origin HEAD:<head-branch>"},
		{"a bare lease is forbidden", "a bare --force-with-lease"},
		{"a rejected push is not retried", "never fetch and push again"},
		{"plain --force is forbidden", "plain --force"},
		{"the target commit is found by blame or pickaxe", "git log -S<symbol>"},
		{"a published fold repairs the SHA references it invalidated", "gh pr edit"},
		{"a surviving SHA is told from a replaced one by reachability", "git merge-base --is-ancestor"},
		{"an unresolvable fold conflict aborts and is reported", "git rebase --abort"},
	} {
		if !strings.Contains(flow(doc), flow(tc.marker)) {
			t.Errorf("%s: %s does not mention %q", tc.rule, sharedCommitsFoldDoc, tc.marker)
		}
		if !strings.Contains(flow(prompt), flow(tc.marker)) {
			t.Errorf("%s: BuildBareFixPrompt does not mention %q", tc.rule, tc.marker)
		}
	}
}

// prose normalizes away the two things the shared markdown and the Go prompt
// disagree on for reasons that carry no meaning: the backticks markdown puts
// around a flag, and whether a hard rule is shouted. A git incantation is the
// same incantation either way.
func prose(s string) string {
	return strings.ToLower(strings.ReplaceAll(s, "`", ""))
}

// TestSharedCommitsDocMatchesTheSuppressionException fails when the skills and
// the unattended sessions stop agreeing on the one suppression a repair may
// add: the kind the file already uses. A flat ban on one side pushes a session
// into a contortion in a file whose convention is that very comment, and an
// exception on one side only lets a skill and a command repair the same
// finding in two ways.
func TestSharedCommitsDocMatchesTheSuppressionException(t *testing.T) {
	const marker = "already idiomatic in"
	for name, text := range map[string]string{
		sharedCommitsDoc:        readSharedDoc(t, sharedCommitsDoc),
		"noWeakeningRules()":    noWeakeningRules(noWeakeningImplement),
		"fixThinkingPatterns()": fixThinkingPatterns(),
	} {
		if !strings.Contains(prose(text), marker) {
			t.Errorf("%s forbids a lint suppression without the exception for one the file already uses (%q)", name, marker)
		}
	}
}
