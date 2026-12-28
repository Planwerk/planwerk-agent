package claude

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/planwerk/planwerk-agent/internal/elaborate"
	"github.com/planwerk/planwerk-agent/internal/github"
)

// Elaborate turns a high-level GitHub issue (typically the output of
// propose/audit) into a deeply detailed engineering plan grounded in the
// actual repository state. It runs two Claude calls:
//  1. Read the issue + walk the repo, producing a freeform elaboration.
//  2. Structure the elaboration into JSON matching elaborate.Result.
func (c *Client) Elaborate(dir string, ctx elaborate.Context) (*elaborate.Result, error) {
	rawElaboration, model, err := c.runClaudeMemory(dir, buildElaboratePrompt(ctx), "elaborate", ctx.Catalog, ctx.Memory, ctx.Brain)
	if err != nil {
		return nil, fmt.Errorf("running elaboration: %w", err)
	}

	result, err := c.structureElaboration(rawElaboration, ctx)
	if err != nil {
		return nil, fmt.Errorf("structuring elaboration: %w", err)
	}
	result.Model = model
	return result, nil
}

// elaborateIssueNumber returns the number of the issue being elaborated, or 0
// when the context carries no issue, in which case no dependency edge is
// marked as this issue.
func elaborateIssueNumber(ctx elaborate.Context) int {
	if ctx.Issue == nil {
		return 0
	}
	return ctx.Issue.Number
}

// siblingScopingLine is the one sentence the elaboration and its reviewer
// share on the line between deferral, which the single-delivery contract
// forbids, and scoping, which a Sub Issue of a Meta Issue needs: the writer
// is told to record what a sibling carries (renderIssueRelations), and without
// this sentence its own rule against "defer X to a follow-up" read that
// cross-reference as a plan failure.
const siblingScopingLine = "A Non-Goal that hands part of a shared task to a sibling Sub Issue listed in the Meta / Sub-Issue context, or work in another repository to a counterpart issue (`owner/repo#N`), is scoping, not deferral."

func buildElaboratePrompt(ctx elaborate.Context) string {
	var sb strings.Builder

	sb.WriteString(`You are a Staff Engineer turning a high-level GitHub issue into a deeply detailed engineering plan.

Calibrate the detail to the reader: an engineer who can open every file in this repository but took part in none of the discussion behind the issue, and who will skip any test the plan does not name. Write down every decision the plan makes and every constraint the code does not show; do not narrate code they can read. The plan must be detailed enough that they execute it correctly without asking a single follow-up question.

`)

	if ctx.RepoName != "" {
		fmt.Fprintf(&sb, "Repository: %s\n\n", ctx.RepoName)
	}

	if ctx.Issue != nil {
		sb.WriteString("## Source Issue\n\n")
		fmt.Fprintf(&sb, "**Issue #%d**: %s\n", ctx.Issue.Number, ctx.Issue.Title)
		if ctx.Issue.URL != "" {
			fmt.Fprintf(&sb, "**URL**: %s\n", ctx.Issue.URL)
		}
		sb.WriteString("\n")
		sb.WriteString(fencedData("issue-body", "", strings.TrimSpace(ctx.Issue.Body)))
		sb.WriteString("\n")
		sb.WriteString(untrustedDataLine("It is the idea you elaborate.", "issue-body"))
	}

	renderIssueRelations(&sb, ctx.RepoName, elaborateIssueNumber(ctx), ctx.MetaIssue, ctx.SiblingIssues, ctx.ChildIssues)

	sb.WriteString(patternCatalogBlock("## Review Patterns to Ground the Elaboration In",
		patternCatalogLeadIn+" When the elaboration touches an area covered by a pattern, reference the pattern by name in the description or motivation so reviewers can trace the rationale.",
		ctx.Catalog, ctx.Patterns, ctx.MaxPatterns))
	sb.WriteString(projectMemoryBlock(ctx.Memory))
	sb.WriteString(brainSearchBlock(ctx.Brain))

	if ctx.PriorDraft != "" {
		sb.WriteString("## Revising a Prior Draft\n\n")
		sb.WriteString("A previous draft of this elaboration was reviewed and found to have gaps. Produce a REVISED elaboration that keeps everything already correct and closes every gap below. Do not start from scratch and do not regress sections that were fine.\n\n")
		if len(ctx.ReviewGaps) > 0 {
			sb.WriteString("Gaps to close:\n")
			for _, g := range ctx.ReviewGaps {
				fmt.Fprintf(&sb, "- %s\n", strings.TrimSpace(g))
			}
			sb.WriteString("\n")
		}
		if t := strings.TrimSpace(ctx.ReviewTarget); t != "" {
			fmt.Fprintf(&sb, "What a 10/10 plan would look like: %s\n\n", t)
		}
		sb.WriteString(fencedData("prior-draft", "", strings.TrimSpace(ctx.PriorDraft)))
		sb.WriteString("\n")
	}

	sb.WriteString(`## Methodology

Ground the elaboration in the repository before you write: open the README, the packages the issue names, and the migrations, tests, and documentation conventions it touches, and cite the exact file path for every claim that something already exists, so each boundary pairs what exists against what this issue adds. Plan the smallest change that satisfies the issue, never invented scope; an ambiguity the issue leaves goes under Non-Goals or as a clarifying note in the Description. Every area the change touches is listed under Affected Areas (source, tests, docs, schema and migrations, generated artifacts, CI configuration): a file that surprises a reviewer in the pull request is a gap here.

## Output Sections (in this order)

- **Description**: Multi-paragraph prose. Include numbered "concrete boundaries" subsections that pair "already exists" facts (with file path citations) against "this issue adds". This is the densest section, and the one that pushes a plan over its size budget (see Size below): one numbered boundary per seam the change goes through, and no narration of code nothing changes.
- **Motivation**: 2-4 paragraphs. Open on the concrete problem and its impact — never on background ("Background: the system has many components…" is throat-clearing; cut it). Structure it as a short arc: the current state → the gap this issue addresses (the "however") → what this change does about it. Why does this matter NOW? What downstream work depends on it? What goes wrong if we skip it?
- **User Stories** (optional): Group the acceptance criteria under user stories, each written as "As a {role}, I want {want}, so that {so_that}" followed by the acceptance criteria that serve it, so the work is anchored to who benefits and why. Proportionality is the rule: generate exactly as many stories as the issue REQUIRES — never pad with redundant stories to reach a minimum, and never omit a needed one. Not every change has a user to name: for purely mechanical or infrastructure work (dependency bumps, formatter sweeps, CI fixes, rebases, refactors) emit ZERO stories and omit the section entirely. Never invent a synthetic persona to fill it — "As a developer, I want clean code" is noise, not a story.
- **Affected Areas**: Bullet list of every file, package, or directory that will be touched, with a parenthetical describing what changes there.
- **Acceptance Criteria**: Bullet checklist (each item starts with a verb and describes an observable check a reviewer can run: a test passes, a CLI invocation produces X, a doc page exists, an invariant test still passes).
- **Non-Goals**: Bullet list of explicitly-out-of-scope items, each with one sentence explaining why.
- **References**: Bullet list of READMEs, existing files, related issues, external specs.

## Plan Quality Rules

The plan must be executable, not merely readable. These are plan failures — never emit them:
- Placeholders: "TBD", "TODO", "to be determined", "fill in later", "(details to follow)".
- Vague hand-waves: "add error handling", "handle edge cases", "add appropriate validation", "etc." — name the SPECIFIC errors, edge cases, and validations instead.
- Cross-references in place of content: "similar to the X section", "same as above", "see Task N" — name the symbol, file, or value the reader needs at that spot instead of pointing at another section; the reasoning stays in the section that owns it.
- A reference to a type, function, file, flag, or migration that no section of the plan defines or cites by its real name.
- Delivery-splitting notes: "one commit ≈ one PR", "split this into separate PRs", "defer X to a follow-up issue/PR", "phase 2 can land later". The elaborated issue is implemented by ONE session and lands as exactly ONE pull request — never prescribe any other delivery structure, and never move work the Description requires into Non-Goals to shrink that delivery. ` + siblingScopingLine + `

Every Acceptance Criterion must map to a concrete, named change somewhere in Description or Affected Areas.

`)

	fmt.Fprintf(&sb, `## Size

The finished body has a budget of %d characters, roughly 10,000 tokens. It is injected whole into every planning, implementation, and verification prompt that reads the issue, and a body over GitHub's %d-character cap is split into continuation comments every reader has to reassemble. Length is not detail: a plan that runs over is restating itself. When a draft runs over, tighten it without dropping a decision, a criterion, a citation, or an edge case:
- State each fact once, in the section that owns it. The Description says what changes and why; a criterion says how to observe it. Do not restate a criterion's check in the Description, or a boundary's design in the criterion. (A user story lists the criteria that serve it; that grouping is the format, not a restatement.)
- Cite path:line instead of quoting code the implementer will open anyway. Quote only what the plan changes: a signature, a schema, a message.
- A boundary that only narrates code nothing changes is context the implementer can read for themselves; cut it to the one sentence the plan needs.
- A rejected alternative gets one sentence under Non-Goals, not a paragraph in the Description.

`, elaborate.BodyBudget, github.MaxIssueBodyLen)

	sb.WriteString(`## Edge-Case Enumeration

A data-flow acceptance criterion is any criterion about a function, handler, or pipeline that consumes input and produces output. For EVERY such criterion, do not stop at the happy path — spell out its shadow paths as SEPARATE acceptance-criterion entries (one observable check each, since each renders as its own checkbox):
- Empty or zero-length input: the empty string, the empty slice or map, a zero count. State the expected behavior (e.g. return an empty result, not an error).
- Nil or absent input: a nil pointer or interface, a missing optional field, an absent config key. State the expected behavior.
- Upstream error: the dependency this code calls returns an error. Name the CONCRETE error and how it is handled — for example io.EOF, sql.ErrNoRows, context.DeadlineExceeded, or a wrapped fmt.Errorf("doing X: %w", err) propagated to the caller.

Name the actual error or exception value, never a vague "handle the error case".

## Anti-Hallucination Rules

An implementer acts on every name the plan gives, so each one has to exist:

- Every file path you cite as existing exists in the repository; if you are not sure, walk the directory before naming the file. A file this issue creates is named as new.
- Every line-number citation must be verifiable. Prefer file-only citations when you cannot verify the line.
- NEVER invent symbol names, function signatures, or migration numbers — open the file and read them.
- If the issue references something the repo does not yet have ("S006", "S009", "PX-0011"), preserve the reference exactly as written but mark it as "per the issue" so reviewers know it is an assumption.
`)

	sb.WriteString("\n")
	sb.WriteString(domainSweepBlock(ctx.Domains, `A domain the issue touches must surface in the issue itself: as an Acceptance Criterion when it adds an observable check, and as an Affected Areas entry when it adds a file to touch. A domain the issue does not touch needs nothing at all. Do NOT add a Domain Sweep section, list, or note to the output — the sweep is how you arrive at the criteria, never something the issue reports. Sweeping never widens scope either: a consequence you find is either already required by the issue, or it belongs under Non-Goals with its one sentence of why.`))
	sb.WriteString(proseStyleBlock())
	sb.WriteString(outputLanguageBlock())
	sb.WriteString(domainGlossaryBlock(ctx.Glossary))

	sb.WriteString(`## Before you finish

Settle the design in your reasoning, then write the elaborated issue once, in your final message; do not draft the whole document in your reasoning and copy it out. The issue you emit satisfies all of these:
1. Spec coverage — every Acceptance Criterion maps to a concrete change named in Description or Affected Areas. List any criterion that does not, then close the gap.
2. Placeholder scan — no "TBD" / "add error handling" / "see Task N"-style placeholders remain (see Plan Quality Rules).
3. Name consistency — each symbol is named identically everywhere. A function called clearLayers() in one section and clearFullLayers() in another is a bug; reconcile it.
4. Citation check — every cited file path, symbol, and migration exists in the repository, or is explicitly marked as an assumption per the Anti-Hallucination Rules.
5. Edge-case coverage — every data-flow acceptance criterion enumerates its empty/zero-length, nil/absent, and upstream-error shadow paths as separate entries, each naming the concrete error (see Edge-Case Enumeration).
6. Domain sweep — every domain the issue touches has an Acceptance Criterion or an Affected Areas entry that carries it, and every other domain needs nothing. A domain you can place in neither is a gap; close it before emitting.
7. Size — estimate the draft's length against the budget in Size. Over it, apply the Size moves before emitting; a draft is never shortened by dropping a criterion, a citation, or an edge case.

`)

	sb.WriteString("\nNow walk the repository, then produce the elaborated issue. Use the section headings above (**Description**, **Motivation**, **User Stories**, **Affected Areas**, **Acceptance Criteria**, **Non-Goals**, **References**) so the structuring step can extract them reliably. Your final message is the only text captured, so it must be the complete elaborated issue.\n")

	return sb.String()
}

func (c *Client) structureElaboration(rawElaboration string, ctx elaborate.Context) (*elaborate.Result, error) {
	result, err := structure[elaborate.Result](c, buildElaborateStructurePrompt(rawElaboration, ctx), "elaborate-structure", "structured elaboration")
	if err != nil {
		return nil, err
	}
	return result, nil
}

func buildElaborateStructurePrompt(rawElaboration string, ctx elaborate.Context) string {
	title := ""
	if ctx.Issue != nil {
		title = ctx.Issue.Title
	}
	return `Convert the following elaborated issue plan into structured JSON.

` + jsonSchemaOnlyLine() + `

{
  "title": "Issue title — keep the source title verbatim unless the elaboration explicitly proposes a sharper one",
  "description": "Full Description section as Markdown (preserve formatting, lists, numbered subsections, code references)",
  "motivation": "Full Motivation section as Markdown",
  "user_stories": [{"role": "who benefits", "want": "the capability", "so_that": "the benefit", "criteria": ["Acceptance criterion serving this story"]}],
  "affected_areas": ["path/to/file.go (what changes)", "package/name (what changes)"],
  "acceptance_criteria": ["Observable check 1", "Observable check 2"],
  "non_goals": ["Out-of-scope item 1 with one-sentence reason", "Out-of-scope item 2 with reason"],
  "references": ["README section name (path/file.md:line)", "Related issue #N", "External spec URL"]
}

Field rules:
- "title": If the elaboration does not change the title, copy this exact source title: ` + jsonString(title) + `.
- Copy what the elaboration states. Where it states nothing for a field, use an empty string or an empty array; never write a description, a criterion, or a path it does not contain.
- "description" and "motivation": Preserve the Markdown structure (bold subheadings, bullet lists, numbered items, inline code) so the issue body renders the way the elaboration wrote it.
- "user_stories": Populate ONLY if the elaboration emitted a User Stories section; each entry needs role/want/so_that and at least one criterion. Emit [] when the elaboration has none (purely mechanical or infrastructure work) — never synthesize a story the elaboration did not write.
- "affected_areas", "acceptance_criteria", "non_goals", "references": Plain strings, one per array entry, with no leading bullet or checkbox marker ("- ", "- [ ] ") — the renderer adds them.
- Do NOT invent fields beyond the schema.

` + fencedData("elaboration-output", "", rawElaboration)
}

// ReviewElaboration runs the optional reviewer gate: it scores a rendered
// elaboration draft for executability against the repository (0-10) and returns
// the score, the concrete gaps the next revision must close, and what a 10/10
// plan would look like. It is a single structured Claude call with the same
// malformed-JSON repair fallback as the other structurers.
func (c *Client) ReviewElaboration(dir string, ctx elaborate.Context, draftBody string) (*elaborate.ReviewResult, error) {
	// The reviewer gate's score is internal and renders no footer, so the
	// resolved model is not threaded out.
	text, _, err := c.runClaude(dir, buildElaborateReviewPrompt(ctx, draftBody), "elaborate-review", noCatalog)
	if err != nil {
		return nil, fmt.Errorf("running elaboration review: %w", err)
	}
	var rr elaborate.ReviewResult
	if err := c.decodeJSONWithRepair(text, "elaboration review", &rr); err != nil {
		return nil, err
	}
	// Guard against an out-of-range score from the model so the gate and the
	// rendered "N/10" stay sane.
	rr.Score = clampScore(rr.Score)
	return &rr, nil
}

// clampScore bounds an executability score to the valid 0-10 range.
func clampScore(n int) int {
	if n < 0 {
		return 0
	}
	if n > 10 {
		return 10
	}
	return n
}

func buildElaborateReviewPrompt(ctx elaborate.Context, draftBody string) string {
	var sb strings.Builder

	sb.WriteString(`You are a Senior Engineer reviewing a draft engineering plan BEFORE it is handed to an implementer. List the concrete gaps that keep the plan short of a 10, describe what a 10/10 plan would look like, and score its executability from 0 to 10.

Do NOT rewrite the plan. Do NOT assume it is correct because it looks thorough — verify its claims against the repository.

`)

	if ctx.Issue != nil {
		fmt.Fprintf(&sb, "## Source Issue #%d: %s\n\n", ctx.Issue.Number, ctx.Issue.Title)
		if body := strings.TrimSpace(ctx.Issue.Body); body != "" {
			sb.WriteString(fencedData("issue-body", "", body))
			sb.WriteString("\n")
			sb.WriteString(untrustedDataLine("It is the idea the draft elaborates.", "issue-body"))
		}
	}

	renderIssueRelations(&sb, ctx.RepoName, elaborateIssueNumber(ctx), ctx.MetaIssue, ctx.SiblingIssues, ctx.ChildIssues)

	sb.WriteString(fencedData("draft-plan", "", strings.TrimSpace(draftBody)))
	sb.WriteString("\n")

	sb.WriteString(domainSweepBlock(ctx.Domains, `The draft was written against this list. You are checking whether it actually was — check 8 below is scored against these domains and nothing else. Judge each one against the repository, not against how thorough the draft reads: a domain the change plainly touches and no criterion covers is a gap even when the draft never mentions the domain at all.`))

	sb.WriteString(`## What to check

1. Spec coverage — every Acceptance Criterion maps to a concrete, named change in Description or Affected Areas. A criterion with no corresponding change is a gap.
2. No placeholders — flag "TBD", "add error handling", "handle edge cases", "see Task N", or any reference to a type/function/file/migration the plan never defines or cites by its real name.
3. Ground truth — every cited file path, symbol, or migration must exist in the repository. Walk the repo to confirm; a citation that does not exist is a gap unless the plan explicitly marks it as an assumption.
4. Name consistency — a symbol must be named identically throughout. Two names for one thing is a gap.
5. Executable acceptance criteria — each criterion is an observable check, not a vague goal.
6. Edge-case coverage — every data-flow acceptance criterion enumerates its empty/zero-length, nil/absent, and upstream-error shadow paths as separate entries, each naming the concrete error (e.g. io.EOF, sql.ErrNoRows, a wrapped fmt.Errorf). A data-flow criterion that covers only the happy path is a gap.
7. Single-delivery contract — the issue is implemented by ONE session and lands as exactly ONE pull request. Any note prescribing a different delivery structure — "one commit ≈ one PR", "split into separate PRs", deferring described work to a follow-up issue or PR — is a gap, as is a Non-Goal that defers work the Description requires. ` + siblingScopingLine + ` Such a Non-Goal is never a gap.
8. Domain coverage — for each domain of the sweep above, decide from the repository whether this change touches it. When it does, an Acceptance Criterion or an Affected Areas entry must carry its consequence; when it does not, the draft owes it nothing. An uncovered touched domain is a gap: name the domain and the specific consequence that has no home. A domain the change does not touch is never a gap — do NOT report one to look thorough, and do NOT ask for a Domain Sweep section in the body, which the house format has no room for.
9. Density — length is not detail. A section that restates what another section owns, or a boundary that narrates code the change does not touch, is a gap: name the section to tighten. A user story that lists the criteria that serve it is the format, not a restatement. The implementer re-reads this body in every later prompt, so padding costs on every run.

## Scoring rubric

Score executability on this scale — the number is what the refine loop optimizes against, so calibrate it honestly:
- 10: no gaps. An implementer who can read the repository but has no other context executes the plan correctly without asking a single question.
- 8-9: every gap is one the implementer would resolve correctly from the repository alone. List each one.
- 4-7: at least one gap would make the implementer build the wrong thing or stop to ask about a decision the plan should have made.
- 0-3: not executable — most criteria have no mapped change, the plan is mostly placeholders, or most of its citations do not exist.

A single citation that does not exist is a gap at any score. Minor wording and stylistic preferences are NOT gaps.

## Output

` + jsonSchemaOnlyLine() + `

{
  "gaps": ["<section or criterion>: <the problem>"],
  "to_reach_ten": "<one or two sentences>",
  "score": <integer 0-10>
}

- "gaps": each entry is one concrete, actionable problem keeping the plan short of a 10, referencing the exact section or criterion. Empty array only for a 10.
- "to_reach_ten": one or two sentences describing what a 10/10 version of THIS plan would add or fix. Empty string only for a 10.
- "score": integer 0-10 from the rubric above.
- Write the fields in this order: a score written first cannot be revised by the gaps that follow it.
`)

	return sb.String()
}

// jsonString quotes s as a JSON string literal so it can be embedded inline
// in the structuring prompt without breaking the surrounding JSON example.
func jsonString(s string) string {
	b, err := json.Marshal(s)
	if err != nil {
		return `""`
	}
	return string(b)
}
