package skills

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"testing"
)

// pluginRoot is the Claude Code plugin this repository ships as a marketplace:
// the interactive audit/clarify/cleanup/decide/diagnose/draft/elaborate/fix/
// humanize/implement/meta/rebase/restructure/review/revisit skills. Three replaced the
// subcommands of the same names; audit, elaborate, fix, implement, rebase, and
// review stand beside theirs, which still run unattended.
const pluginRoot = "../../plugins/planwerk"

// marketplaceManifest is the repo-root marketplace catalog Claude Code reads
// when a user runs `claude plugin marketplace add planwerk/planwerk-agent`.
const marketplaceManifest = "../../.claude-plugin/marketplace.json"

// wantSkills is the skill set the plugin ships, in the sorted order the
// discovered set is compared against. Adding or removing one is a deliberate
// act, so it is pinned here rather than discovered.
var wantSkills = []string{"audit", "clarify", "cleanup", "decide", "diagnose", "draft", "elaborate", "fix", "humanize", "implement", "meta", "rebase", "restructure", "review", "revisit"}

// skillDirRef matches a `${CLAUDE_SKILL_DIR}/<path>` reference in a SKILL.md
// body. Claude Code expands the variable to the skill's own directory, so every
// captured path must resolve to a file that exists in the shipped plugin.
var skillDirRef = regexp.MustCompile(`\$\{CLAUDE_SKILL_DIR\}/([^\s` + "`" + `)]+)`)

// maxDescriptionLen bounds a skill description. Claude Code injects every
// shipped skill's description into the system prompt to route on, so every
// description is paid for on every turn of every session — whether or not a
// skill is invoked. The limit is Anthropic's documented one.
const maxDescriptionLen = 1024

// descriptionTrigger matches the "use when / use before / use after" clause a
// description needs. A description that says only what a skill does gives the
// model nothing to route on, and the skill is never chosen.
var descriptionTrigger = regexp.MustCompile(`(?i)\buse (this )?when\b|\buse (before|after|during)\b`)

// descriptionSequencing matches a step sequence in a description (", then …").
// A description must say what the skill does and when to reach for it, never how
// it proceeds: the description sits in the system prompt while the body does
// not, so a workflow summary invites the model to follow the summary instead of
// reading the skill — and a two-step gloss of a seven-phase skill drops the
// gates. This catches the one tell we shipped ("…, then file it"); it is a
// narrow heuristic, not a parser, and the doctrine in
// docs/explanation/prompt-design.md is the real rule.
var descriptionSequencing = regexp.MustCompile(`,\s+then\s`)

// TestPluginSkillsParse guards the shipped plugin the same way the golden tests
// guard the prompt builders: the skills must be discoverable, identify
// themselves, and their shared-reference paths must resolve. A renamed file
// under plugins/planwerk/shared/ otherwise breaks every skill silently, at the
// user's first invocation rather than in CI.
func TestPluginSkillsParse(t *testing.T) {
	var got []string
	for _, name := range wantSkills {
		dir := filepath.Join(pluginRoot, "skills", name)
		path := filepath.Join(dir, "SKILL.md")

		skill, ok := parseSkill(path, name)
		if !ok {
			t.Errorf("skill %q: %s has no parsable YAML frontmatter", name, path)
			continue
		}
		got = append(got, skill.Name)

		if skill.Name != name {
			t.Errorf("skill %q: frontmatter name is %q; it must match the directory name so `/planwerk:%s` resolves", name, skill.Name, name)
		}
		if skill.Description == "" {
			t.Errorf("skill %q: frontmatter carries no description; Claude Code selects a skill by its description", name)
		}
		assertDescriptionRoutes(t, name, skill.Description)

		assertSkillDirRefsResolve(t, name, dir, path)
	}

	sort.Strings(got)
	if strings.Join(got, ",") != strings.Join(wantSkills, ",") {
		t.Errorf("shipped skills = %v, want %v", got, wantSkills)
	}
}

// assertDescriptionRoutes checks the three properties a description needs to do
// its one job: fit the system-prompt budget it is charged against, carry a
// trigger the model can route on, and describe the skill rather than summarize
// its workflow.
func assertDescriptionRoutes(t *testing.T, name, description string) {
	t.Helper()
	if n := len(description); n > maxDescriptionLen {
		t.Errorf("skill %q: description is %d characters, over the %d limit; it is injected into the system prompt of every session", name, n, maxDescriptionLen)
	}
	if !descriptionTrigger.MatchString(description) {
		t.Errorf("skill %q: description carries no \"Use when …\" trigger, so nothing tells the model when to reach for it", name)
	}
	if m := descriptionSequencing.FindString(description); m != "" {
		t.Errorf("skill %q: description sequences steps (%q); say what the skill does and when to use it, never how it proceeds — the body carries the workflow", name, strings.TrimSpace(m))
	}
}

// assertSkillDirRefsResolve checks that every ${CLAUDE_SKILL_DIR}-relative path
// a SKILL.md points at exists on disk. The plugin is copied wholesale into the
// user's plugin cache, so a path that resolves here resolves there too.
func assertSkillDirRefsResolve(t *testing.T, name, dir, path string) {
	t.Helper()
	body, err := os.ReadFile(filepath.Clean(path))
	if err != nil {
		t.Errorf("skill %q: reading %s: %v", name, path, err)
		return
	}
	refs := skillDirRef.FindAllStringSubmatch(string(body), -1)
	if len(refs) == 0 {
		t.Errorf("skill %q: references no shared documents; the house format and interaction doctrine are shared, not restated per skill", name)
		return
	}
	for _, m := range refs {
		target := filepath.Join(dir, m[1])
		if _, err := os.Stat(target); err != nil {
			t.Errorf("skill %q: references %s, which does not resolve to a file (%v)", name, m[0], err)
		}
	}
}

// TestMarketplaceManifest checks the catalog entry points at the plugin
// directory that actually exists, since a wrong `source` fails only at install
// time on a user's machine.
func TestMarketplaceManifest(t *testing.T) {
	raw, err := os.ReadFile(filepath.Clean(marketplaceManifest))
	if err != nil {
		t.Fatalf("reading %s: %v", marketplaceManifest, err)
	}
	var mkt struct {
		Name    string `json:"name"`
		Plugins []struct {
			Name   string `json:"name"`
			Source string `json:"source"`
		} `json:"plugins"`
	}
	if err := json.Unmarshal(raw, &mkt); err != nil {
		t.Fatalf("parsing %s: %v", marketplaceManifest, err)
	}
	if mkt.Name == "" {
		t.Error("marketplace manifest has no name")
	}
	if len(mkt.Plugins) == 0 {
		t.Fatal("marketplace manifest lists no plugins")
	}
	for _, p := range mkt.Plugins {
		manifest := filepath.Join("../..", filepath.Clean(p.Source), ".claude-plugin", "plugin.json")
		if _, err := os.Stat(manifest); err != nil {
			t.Errorf("plugin %q: source %q has no .claude-plugin/plugin.json (%v)", p.Name, p.Source, err)
		}
	}
}

// TestSharedDocsAreReferenced fails when a document under shared/ is loaded by
// no skill. The shared set is split so each skill reads only the part it uses,
// and the failure mode of a split is a file nobody loads: its rules stay current
// in review while no session ever sees them. TestPluginSkillsParse checks the
// other direction — that every reference resolves to a file.
func TestSharedDocsAreReferenced(t *testing.T) {
	docs, err := filepath.Glob(filepath.Join(pluginRoot, "shared", "*.md"))
	if err != nil {
		t.Fatalf("globbing the shared documents: %v", err)
	}
	if len(docs) == 0 {
		t.Fatal("no shared documents found; the skills share their doctrine through them")
	}

	loaded := map[string]bool{}
	for _, name := range wantSkills {
		path := filepath.Join(pluginRoot, "skills", name, "SKILL.md")
		body, err := os.ReadFile(filepath.Clean(path))
		if err != nil {
			t.Fatalf("reading skill %q: %v", name, err)
		}
		for _, m := range skillDirRef.FindAllStringSubmatch(string(body), -1) {
			loaded[filepath.Base(m[1])] = true
		}
	}

	for _, doc := range docs {
		if base := filepath.Base(doc); !loaded[base] {
			t.Errorf("shared/%s is loaded by no skill: either a skill should read it, or it should not exist", base)
		}
	}
}

// memorySkills are the skills that read the project memory through
// `planwerk-agent brain memory`, per shared/memory.md. The other skills never
// need it: draft describes an idea without planning it, humanize edits form
// only, cleanup surveys code, rebase reconciles two changes that already
// exist without designing a new one, and restructure retells a change that
// already exists without altering it. audit reads it because a recorded
// decision can refute a finding, as it does for the audit command; review reads
// it because the review command's session does, and a recorded decision refutes
// a finding.
var memorySkills = []string{"audit", "clarify", "decide", "diagnose", "elaborate", "fix", "implement", "meta", "review", "revisit"}

// brainMemoryRule is the allowed-tools entry that lets a skill whose
// allowed-tools name each Bash command it may run call
// `planwerk-agent brain memory` and nothing else of the binary. Without it the
// skill's memory read stops at a permission prompt.
const brainMemoryRule = "Bash(planwerk-agent brain memory:*)"

// TestPluginSkillsReadTheProjectMemory pins which skills read the project
// memory: the ten that plan, judge, or change code load shared/memory.md, the
// five others do not, and each of the ten may run the command that document
// gives it, through a bare Bash entry or through brainMemoryRule.
func TestPluginSkillsReadTheProjectMemory(t *testing.T) {
	isMemorySkill := map[string]bool{}
	for _, name := range memorySkills {
		isMemorySkill[name] = true
	}
	const memoryDoc = "${CLAUDE_SKILL_DIR}/../../shared/memory.md"

	for _, name := range wantSkills {
		body := readSkill(t, name)
		if got := strings.Contains(body, memoryDoc); got != isMemorySkill[name] {
			t.Errorf("skill %q: references shared/memory.md = %v, want %v", name, got, isMemorySkill[name])
		}
	}

	for _, name := range memorySkills {
		fm, ok := extractFrontmatter(readSkill(t, name))
		if !ok {
			t.Errorf("skill %q: no frontmatter to read allowed-tools from", name)
			continue
		}
		tools := frontmatterLine(fm, "allowed-tools:")
		// A bare Bash entry allows every command. "Bash(gh" and the like are
		// other fields, so only an unrestricted list matches.
		if slices.Contains(strings.Fields(tools), "Bash") {
			continue
		}
		if !strings.Contains(tools, brainMemoryRule) {
			t.Errorf("skill %q: allowed-tools lacks %s, so its memory read stops at a permission prompt; got %q", name, brainMemoryRule, tools)
		}
	}
}

// freshSessionSkills are the skills whose closing handoff names a /planwerk:
// skill: another or, for review, itself again. For fix that is the stop at a
// check the moved base turned red, which it hands to /planwerk:rebase, for
// elaborate the implement skill it names beside the command, and for
// restructure the fix, review, or rebase skill the restructured branch needs.
// The other three hand off to a command or to nobody: revisit and clarify to
// `planwerk-agent implement`, which starts its own sessions, and humanize ends
// without a next skill.
var freshSessionSkills = []string{"audit", "cleanup", "decide", "diagnose", "draft", "elaborate", "fix", "implement", "meta", "rebase", "restructure", "review"}

// freshSessionHandoff is the phrase each of those handoffs carries. A chain of
// skills run in one conversation reaches compaction sooner, and a compaction can
// summarize away the rules the running skill read at its start.
const freshSessionHandoff = "in a fresh session (`/clear` or a new `claude`)"

// TestPluginSkillsHandOffInAFreshSession pins the phrase in every
// skill-to-skill handoff, so the twelve copies cannot drift apart. The body is
// matched with its whitespace collapsed, since the phrase may break across a
// wrapped line.
func TestPluginSkillsHandOffInAFreshSession(t *testing.T) {
	for _, name := range freshSessionSkills {
		body := strings.Join(strings.Fields(readSkill(t, name)), " ")
		if !strings.Contains(body, freshSessionHandoff) {
			t.Errorf("skill %q: its handoff to the next skill lacks %q", name, freshSessionHandoff)
		}
	}
}

// bodyRewritingSkills are the skills that replace the body of an issue that may
// already carry an implementation plan.
var bodyRewritingSkills = []string{"clarify", "decide", "elaborate", "revisit"}

// TestBodyRewritingSkillsHandOffByThePlanComment pins the rule that keeps a
// plan written against the old body from being implemented: each of these
// skills takes its closing command from the one section of github.md that
// tells a plan comment a run re-checks from one it reuses verbatim, and that
// section names both commands.
func TestBodyRewritingSkillsHandOffByThePlanComment(t *testing.T) {
	const section = "`github.md`, The implementation plan comment"
	for _, name := range bodyRewritingSkills {
		body := strings.Join(strings.Fields(readSkill(t, name)), " ")
		if !strings.Contains(body, section) {
			t.Errorf("skill %q: its handoff does not take the command from %s", name, section)
		}
	}

	raw, err := os.ReadFile(filepath.Join(pluginRoot, "shared", "github.md"))
	if err != nil {
		t.Fatalf("reading github.md: %v", err)
	}
	doc := string(raw)
	for _, want := range []string{
		"### The implementation plan comment",
		"| none, or one with the `planned-for` line | `planwerk-agent implement <issue-ref>` |",
		"| one without the line | `planwerk-agent implement <issue-ref> --no-plan-reuse` |",
	} {
		if !strings.Contains(doc, want) {
			t.Errorf("github.md lacks %q", want)
		}
	}
}

// gitCommitLine matches a `git commit` invocation in a skill body, up to the
// end of its line.
var gitCommitLine = regexp.MustCompile("git commit[^\n]*")

// TestRestructureCarriesTrailersAndAuthors pins the promise /planwerk:restructure
// makes about attribution: a rebuilt commit keeps the author of the commits it
// was built from and carries their trailers, and the run adds none of its own.
// A `-s` or a `--trailer` on its commit line would sign every rebuilt commit
// as the person who ran the skill, and commits.md's rule that every commit
// ends in Assisted-by and Signed-off-by would do the same unless it names the
// exception.
func TestRestructureCarriesTrailersAndAuthors(t *testing.T) {
	body := readSkill(t, "restructure")

	commits := gitCommitLine.FindAllString(body, -1)
	if len(commits) == 0 {
		t.Fatal("skill \"restructure\": no git commit line found; the rebuild commits each new commit")
	}
	for _, line := range commits {
		for _, flag := range []string{" -s", "--signoff", "--trailer", "--no-verify"} {
			if strings.Contains(line, flag) {
				t.Errorf("skill \"restructure\": %q passes %s; a rebuilt commit carries its sources' trailers and no new one", line, strings.TrimSpace(flag))
			}
		}
		if !strings.Contains(line, "--author=") || !strings.Contains(line, "--date=") {
			t.Errorf("skill \"restructure\": %q does not set --author and --date; the committer would become the author", line)
		}
	}

	for _, want := range []string{
		"%(trailers:only)",                  // the sources' trailers are read from git, not retyped
		"'<before>^{tree}' 'HEAD^{tree}'",   // the content is proven unchanged
		"refs/heads/<branch> HEAD <before>", // the branch moves only from the tip it was found at
		"--force-with-lease=",
	} {
		if !strings.Contains(body, want) {
			t.Errorf("skill \"restructure\" lacks %q", want)
		}
	}

	raw, err := os.ReadFile(filepath.Join(pluginRoot, "shared", "commits.md"))
	if err != nil {
		t.Fatalf("reading commits.md: %v", err)
	}
	if doc := strings.Join(strings.Fields(string(raw)), " "); !strings.Contains(doc, "so is a commit `/planwerk:restructure` builds") {
		t.Error("commits.md does not exempt the commits /planwerk:restructure builds from its trailer rule, which contradicts the skill")
	}
}

// TestHumanizeKeepsTheRewriteApart pins how /planwerk:humanize protects edits
// the author has not committed. The check runs before the rewrite, because
// afterwards git cannot tell the two apart. The rewrite goes through the file
// tools, because Claude Code's rewind does not track a file only Bash changed.
// The report names rewind together with what it discards.
func TestHumanizeKeepsTheRewriteApart(t *testing.T) {
	phases := map[string]string{}
	for _, part := range strings.Split(readSkill(t, "humanize"), "\n## ")[1:] {
		title, text, _ := strings.Cut(part, "\n")
		name, _, _ := strings.Cut(title, " — ")
		phases[name] = strings.Join(strings.Fields(text), " ")
	}

	for phase, wants := range map[string][]string{
		"Phase 1": {
			"git status --short -- <files>",
			"untracked (`??`)",
			"**Commit first** (recommended)",
			"**Rewrite anyway**",
			"Never commit, stash, or discard",
		},
		"Phase 3": {"with Edit or Write, never through Bash"},
		"Phase 4": {
			"`/rewind`",
			"**Restore code**",
			"discards any edit made to those files after the rewrite",
		},
	} {
		for _, want := range wants {
			if !strings.Contains(phases[phase], want) {
				t.Errorf("skill \"humanize\": %s lacks %q", phase, want)
			}
		}
	}
}

// readSkill returns the SKILL.md of the named plugin skill.
func readSkill(t *testing.T, name string) string {
	t.Helper()
	path := filepath.Join(pluginRoot, "skills", name, "SKILL.md")
	body, err := os.ReadFile(filepath.Clean(path))
	if err != nil {
		t.Fatalf("reading skill %q: %v", name, err)
	}
	return string(body)
}

// frontmatterLine returns the line of fm that starts with key, "" when fm has
// none.
func frontmatterLine(fm, key string) string {
	for _, line := range strings.Split(fm, "\n") {
		if strings.HasPrefix(line, key) {
			return line
		}
	}
	return ""
}
