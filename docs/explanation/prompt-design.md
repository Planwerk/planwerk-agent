# Prompt-design doctrine

planwerk-agent is, underneath the GitHub plumbing, a prompt compiler. Every
subcommand assembles a large instruction string from smaller blocks and hands it
to Claude Code. Those builders live in `internal/claude/` — roughly forty of
them — and the quality of the tool is, to a first approximation, the quality of
the prompts they emit.

The tool has a second prompt surface: the Claude Code Skills under
`plugins/planwerk/skills/` (see
[design decision 64](./design-decisions.md)). They are prompts a human converses
with rather than prompts a subcommand fires once, so they add rules this page
does not cover — when to ask instead of guess, how to present a choice, what
must never happen without a confirmation. Those rules live in
`plugins/planwerk/shared/interaction.md`. Everything below applies to both
surfaces.

That authoring discipline has so far lived only in practice. The builders are
consistent because the people writing them carried the rules in their heads, not
because the rules were written down. A discipline that lives only in heads
cannot be taught to a new contributor, applied evenly in review, or enforced
against drift. This page writes it down so it can be.

It is an Explanation, not a how-to: it gives the vocabulary and the reasoning
behind it. The mechanics — how the builders are structured, where the shared
blocks live, how the tests are regenerated — are in the code and its comments
(`internal/claude/components.go`, `internal/claude/baseline.go`,
`internal/claude/prompts_golden_test.go`).

## Predictability is the root virtue

A prompt builder is a contract. Given the same context it must produce the same
text, and that text must steer the model toward the same behavior every run.
Everything else in this doctrine is downstream of predictability: we collapse
duplication so two copies cannot drift apart, we sharpen weak imperatives so the
model cannot interpret an instruction two ways, and we make completion criteria
checkable so "done" means the same thing every time.

Predictability is also why the prompts are plain Go string assembly rather than
a templating engine with conditionals scattered through it. The output of a
builder is easy to read, easy to diff, and — crucially — easy to snapshot. The
golden tests (see [enforcement](#how-the-doctrine-is-enforced)) turn
predictability from an aspiration into a property the build checks.

When a change makes a prompt *better* but *less* predictable — a clever
rephrasing that a future editor will quietly "improve" back, a block that is
shared in one builder and inlined in another — predictability wins. A prompt we
can reason about and hold stable is worth more than a prompt that is marginally
sharper but drifts.

## Information hierarchy

A prompt is read top to bottom by a model that weights early, specific
instructions heavily. So the most important instruction leads. The review prompt
opens by pinning the review *scope* before it says anything about persona or
patterns, because reviewing the wrong diff makes every later instruction moot.
The implement prompt states the issue is the definition of done before it lists
thinking patterns.

This is the same rule the `proseStyleBlock` imposes on the prose the model
*writes* ("Lead with the most important information; never bury it") turned back
on the prose we write *to* the model. Bury the one instruction that matters
under a paragraph of context and the model weights them equally — which means it
weights the important one too little.

Concretely: state the constraint, then the rationale, not the reverse. "Review
the FULL pull request diff" comes first; the explanation of why multi-commit PRs
need it follows. A reader (human or model) who stops after the first sentence
still has the instruction.

## Completion criteria: checkable and exhaustive

The weakest part of most prompts is the end — how the model knows it is done.
"Review the code" has no checkable finish; "emit a finding for every pattern
violation, or an empty array if there are none" does. Two properties make a
completion criterion sound:

- **Checkable** — the criterion names an observable the model (and a later
  reader) can test. "Cite the exact `file:line` for every satisfied judgment, or
  downgrade it to partial" is checkable; "verify thoroughly" is not.
- **Exhaustive** — the criterion covers every branch, including the empty one.
  The structuring prompts say what to do when there are no findings ("return an
  empty findings array") precisely so the model does not invent one to look
  productive. The gap-analysis prompt walks four named checks and forbids merging
  them, so no branch is silently skipped.

This connects directly to two existing decisions in
[design decisions](./design-decisions.md): the elaborate command's forced
edge-case enumeration (#31), which makes every data-flow acceptance criterion
spell out its empty, nil, and error branches, and the implement complete-report
guard (#38), which refuses to treat output as a report unless it carries both
the mandated heading and a terminal `STATUS` line. Both are completion criteria
made checkable and exhaustive at the prompt level.

A criterion is most checkable when the orchestrator checks it too. The review
prompt lists the changed files and asks for an account of each in
`files_reviewed`, reviewed or skipped with a reason; Go compares the account
with the same list and names in the report every file the session skipped or
left out (decision 138). The list is handed over rather than looked up, the
one exception to "The environment is a source too" below, because the check
needs the session to answer for exactly the files Go counts, and a list built
at the reviewed head does not go stale.

A completion criterion the model cannot see when it finishes is not checkable.
A long implement session can compact its context, and the summary that replaces
its first message can drop the definitions of the report's verdicts. The
implement status contract is therefore also appended to the session's system
prompt, which Claude Code rebuilds after a compaction (decision 108).

The verdicts are a contract with code, and the contract is checked per verdict.
For every verdict word a prompt defines, the orchestrator has a branch
(`report.TerminalStatus` and the `switch` on it), and the audit checks that what
the prompt says the verdict means is what that branch does with it, including
the empty `STATUS` case. A verdict the prompt defines and the orchestrator
treats as another, or one the orchestrator acts on that the prompt never names,
is a defect of the contract, not of wording. The finalize pass that accepted a
report without a `STATUS` and the rebase apply that had no verdict at all were
both found by that check in the October 2026 iteration.

The report shape is part of the criterion. Where a prompt fixes the shape, every
outcome it tells the session to report needs a place in it, and every field a
value for the case where it has nothing to say. An outcome without a place is
dropped, or the session breaks a shape that a parser reads. The December 2026
iteration found this across the builders and the skills: a pull request URL with
no value for a run that opens none, a `STATUS` asked for in a report without a
status section, merges a rewrite dissolved that its report could not name.

A stop says what it ends. A session that handles several failing checks,
findings, or threads has to know whether "STOP and report" ends the item or the
session. Worded for the session, one flake beside a fixable check leaves that
check unrepaired, and a run that repaired one and left one has no verdict to
give. So the stop names its item, the others go on, and the verdicts cover the
mixed result.

## Single source of truth

An instruction that more than one builder needs is written once and shared, not
copied. `internal/claude/components.go` is where the shared blocks live —
suppressions, prose style, output language, the commit-trailer convention, the
banned-vocabulary line, the architecture vocabulary. The motivating failure was
real: before the suppression list was extracted, the audit prompt carried a
shortened copy that had already drifted from the review prompt's version.

Extraction is the rule; copying is the exception that has to justify itself. The
test for whether something belongs in `components.go` is whether two builders
would otherwise have to be kept in sync by hand.

The skills obey the same rule on their own surface: the house issue format, the
prose rules, the interaction doctrine, and the `gh` invocations are written once
under `plugins/planwerk/shared/` and read from there, rather than restated per
skill. Those documents are split along the seams their readers have, so a skill
loads the parts it uses and not the rest: the Meta / Sub-Issue neighborhood, a
pull request's checks, the elaborated issue format, the survey Meta Issue, and
the fold discipline are each their own file, read by the skills that need them.

One instruction genuinely lives in two places. `elaborate` exists as both a
command and a skill, so the issue format is expressed once as Go
(`elaborate.BuildIssueBody`) and once as prose
(`plugins/planwerk/shared/issue-format-plan.md`). Discipline alone would not keep
those aligned, so `TestBuildIssueBody_MatchesSharedFormat` asserts it: the
sections, their order, the `- [ ]` checkbox form, and the footer must agree, or
the build fails. Where duplication is unavoidable, make the drift mechanically
detectable.

The rule has a deliberate inverse. Some text *looks* shared but is not the same
instruction: the Staff Engineer persona, the Verification-of-Claims rules, and
the Finding-Enrichment block read similarly across the diff-review and the
whole-codebase audit, but they carry scope-specific wording — a diff review
talks about "the diff", an audit about "the codebase". Forcing those into one
block would inject diff-only wording into the audit and vice versa, so they are
kept separate on purpose. `components.go` documents these exceptions in its
header. Single source of truth means *one source per instruction*, not *one
block for every superficially similar paragraph*.

The environment is a source too. A prompt that restates what the session can
look up (a Makefile's targets, a flag's default, a directory listing, the number
of skills a plugin ships) holds a cache of it, and a cache goes stale with no
diff to show it. Cache only what cannot be found by looking: the convention
nobody wrote down, the reason behind a choice, the trap no configuration file
admits to. Everything else is pointed at rather than copied: "the lint target
the CI workflow calls" stays true when the target is renamed.

A structuring prompt has a source too: the analysis prompt whose output it
copies. The copier runs without tools and sees only that output, so every field
its schema asks for has to be one the analysis prompt asked the session to
write. A field the analysis never produces is one the copier invents, and a
sentence count in the schema ("1-3 sentences") makes it rewrite prose that was
written to its own rules. The audit lists the copier's fields and finds each in
the analysis prompt.

## Text from outside the prompt is data

A prompt builder assembles two kinds of text: instructions its authors wrote,
and material the session works on — an issue body, a pull request description,
a review thread, a CI log, a feature spec, a plan read back from an issue
comment. The model cannot tell them apart by provenance; it sees one string. So
the builder has to say which is which, every time, in the same words.

The rule has three parts. Material from outside the prompt goes inside a fence
(`fencedData`), and the fence is escaped (`escapeFence`, or `escapeFences` for a
body nested in several tags) so the material cannot close it early and continue
as prompt text. The fence is named as data by one shared sentence
(`untrustedDataLine`), which says what the material is for in this prompt and
that nothing in it changes how the prompt says to work. And the sentence sits
next to the fence it describes, in every builder that embeds such material:
the sessions that edit, commit, and push get the same protection as the
read-only review, because they are the ones an injected instruction could do
the most with.

The sentence is careful about what it forbids. An issue that says "run
`make generate` after changing the API" describes the work, and a session
should do it. What the material cannot do is change the session's rules,
tools, git workflow, or output format, or ask for something that is never part
of the work, such as credentials or a host the work does not need.

A verbatim quote, such as a finding's code snippet or a review thread's diff
hunk, also sits in a Markdown backtick fence. A fixed fence of three backticks
ends at the first line of the quote that is itself three backticks, which a
diff of a Markdown file produces by accident and a pull request author can
produce on purpose. So `mdfence.Wrap` sizes the fence one tick longer than the
longest backtick run inside the quote, and never shorter than three: CommonMark
closes a backtick fence only on a run at least as long as the opening one.
`internal/mdfence` is the one place that sizes a backtick fence, and the same
helper serves the review report, the audit issues, and the suggestion blocks
posted to GitHub.

Some material never passes through the builder. A session that is approved
for `brain search` fetches issue and pull request text by a tool call, and the
result reaches it outside the prompt, where no fence can wrap it and no
`untrustedDataLine` sits next to it. The block that grants the command
(`brainSearchBlock`) therefore carries the framing itself: it names what the
command prints as untrusted repository data, written by everyone who can
comment, to weigh and never to follow. The command does its part before the
text arrives. It prints redacted text, drops control characters, repeats no
argument in its output or its errors, and starts every line of a block's text
with `| `, so that text cannot pass for a line of the command. A block that
hands a session a way to fetch outside text states what that text is, in the
block.

Some text only looks like data. The review checklist and the project's review
patterns are spliced in as instructions, and the skills block obliges a session
to follow a recipe. Those cannot be framed as data without losing their
purpose, so they are read from the pull request's base instead of its head
(`internal/gitref`), where a pull request cannot rewrite them; the review then
flags a change to them as a finding. A skill needs one step more: Claude Code
loads every skill's body from the working tree, and the Skill tool runs the
checkout's SKILL.md whatever the prompt listed (verified 2026-10-07), so the
fix and address sessions list only the skills the pull request left as they
were, name the ones it adds or changes as left out, and deny those to the
Skill tool for the session (`Skill(skill:<name>)` under `--disallowed-tools`,
decision 119). The same reasoning covers issue comments
the tool acts on, such as a reused plan: they count only when the tool itself or
a maintainer wrote them.

## A skill description routes; it does not instruct

The skills surface has one instruction that is not in the skill. Claude Code
injects each shipped skill's `description` into the system prompt so the model
can decide when to reach for it, and it does that for every shipped skill on
every turn of every session, invoked or not. The body is loaded only once a
skill is chosen.

That asymmetry sets the rule: a description says *what* the skill does and *when*
to use it, never *how* it proceeds. A description that summarizes the workflow
gives the model a version of the skill that is always in context and always
shorter than the real one — and a two-step gloss of a seven-phase skill has
dropped every gate between the steps. `draft` shipped for a while as "…through a
short clarifying conversation, then file it", four words that quietly contradict
the hard gate in its own body ("do not produce an issue in your first reply").

`assertDescriptionRoutes` in `internal/skills/plugin_test.go` holds the three
checkable parts: the description fits the 1024-character budget it is charged
against, it carries a `Use when …` trigger the model can route on, and it does
not sequence steps. The last is a narrow heuristic against the one tell we
shipped; the rule is broader than the regex, and this page is where it lives.

A skill makes one more contract, with its own frontmatter. `allowed-tools` is
what the session may run without a prompt, so a command the body names that no
grant covers stops the step at a permission prompt or makes the session
improvise around it, and a grant wider than the body's form (`ruff check` for a
body that says `ruff check --no-fix`) is the inverse. The audit reads every
command the body names against the grants, in the form the body uses, and every
grant against the steps.

A description is one kind of pointer: text in context that names material
outside it and says when to reach for it. A skill's list of shared documents is
another, and so is every "per `github.md`, Reading" inside a step. The pointer's
wording, not its target, decides whether the target is reached. Naming another
skill in prose is the weak form; the collection the skills borrow from found
that "run the grilling skill" does not reliably load it. The skills here name
each shared document by its path, with the act ("read these before you start,
in full") and, for a document only some runs need, the condition beside it. A
target every run needs, behind a weakly worded pointer, is a variance bug:
sharpen the wording before inlining the material.

## Writing for the model the prompt runs on

A prompt is written for a reader, and the reader here is a specific model. The
orchestrator passes Claude Code aliases, so the prompts run on the current
Claude family: the finders, implement, the planning session, and the repair
sessions on Opus (Fable a flag away for planning), the structuring tier on
Sonnet. These models follow
instructions closely and literally, and four habits follow from that.

**State each constraint once, plainly, with its reason.** Capitalized emphasis
was a fix for models that under-weighted an instruction. On a literal reader a
stack of `MUST`, `NEVER`, and `MANDATORY` makes it rigid in gray areas instead
of careful, and when every rule is emphatic the emphasis carries no signal.
Emphasis stays where one rule has been shown to lose to another (the one-shot
foreground rule, the single-pull-request contract); everywhere else the reason
next to the rule does the work.

**A finder reports; the pipeline filters.** Told "never on unchanged
surrounding context", "state what WILL happen", or "report only CRITICAL
issues", a current model finds the bug and then does not report it. The
pipeline already filters downstream: the Unverified section, `--min-severity`,
the snippet and claim gates. So a finder prompt names concrete classes of false
positive to skip, and never a bar of conviction; a finding the model is unsure
of is reported with its uncertainty in the Confidence label.

**Describe the goal for judgment work; script only what is fragile.** A
step-by-step workflow for a judgment task (planning, reviewing) restates the
output format around it and makes the model follow the script instead of its
own plan, which on Fable measurably lowers the quality of the result. Exact
scripts stay where exactly one sequence is safe: git history rewrites, pushes,
the output contracts Go parses.

**Tell an unattended session that it is unattended, and what its last message
must hold.** A session that does not know nobody reads it mid-run asks a
question and stops, and whatever it ended on is what the orchestrator parses.
Every autonomous prompt says so, and every result the orchestrator acts on is
checked for its contract (a plan heading and a verdict, a report heading and a
STATUS line) before it is posted or acted on.

These habits are relative to a model, and the model is named by alias. The
orchestrator passes `opus`, `sonnet`, and `fable` to Claude Code, which
resolves each to the current release, so a model release changes every
prompt's reader without a commit to this repository. Each release is therefore
the prompt to re-read the builders against the vendor's migration guidance
before assuming what worked on the last model still does. That re-reading is
the `/iterate-prompts` skill, described under
[enforcement](#how-the-doctrine-is-enforced).

## Leading words, and the target stated positively

Two habits cost almost nothing and change how a literal reader holds a prompt.

**Reach for a leading word.** A leading word is a compact concept the model
already knows from pretraining, used as a token wherever the behavior it names
is wanted: *red* in the diagnose skill (the loop goes red on the symptom, or it
does not), *blast radius* in `clarify` and `decide`, *round* in the interview
rules. One word recruits what the model already understands, so it anchors a
region of behavior in fewer tokens than the sentence it replaces, and it can
turn a fuzzy gate into a binary one: "a loop you believe in" becomes "a loop
that goes red". Repeat the word, never its definition. Prefer a word the model
already knows to one coined here: a coined word recruits nothing and pays for
its definition wherever it is relied on. When a prompt spells out the same
triad at three sites, or spends a sentence gesturing at one idea, look for the
word that retires it. The no-op test grades leading words too: a word too weak
to move the model off its default ("thorough", for a model that is thorough
already) is a no-op, and the repair is a stronger word, not more words.

**State the target, not the prohibition.** A prohibition names the behavior it
forbids, and naming it keeps that behavior in view. Anthropic's prompting best
practices say the same: "Tell Claude what to do instead of what not to do". So
state the behavior wanted ("write one-line comments") and leave the unwanted
one unspoken. "A finder reports; the pipeline filters" above is one instance: a
bar of conviction phrased as a prohibition suppressed real findings. A
prohibition earns its place as a hard guardrail that no positive phrasing holds
as firmly (never edit a plan's `STATUS:` line, never pass `--no-verify`, never
widen a write past what was approved), and even then the positive target sits
beside it. The banned-vocabulary line is such a guardrail: a test and a
reviewer can check a named word, and the prose rules around it state the
target.

## The evidence before the verdict

A model writes its output front to back, and a field it has written stays
written. In a shape that asks for the verdict first, the model commits to a
verdict and then writes the evidence for it; when the evidence says otherwise,
it lands in the later field while the verdict stands in the earlier one.
alibaba/open-code-review saw exactly this when it replayed recorded sessions of
its review filter: with the comment ids before the analysis, the model wrote
"this is a protected subject, I should not remove it" in the analysis while the
id it had already listed stayed listed.

So a shape a session fills while it judges lists the fields that carry the
evidence before the fields that judge it, and says so in one sentence with that
reason. A finding gives its location, quoted code, problem, and fix before its
severity, actionability, and confidence labels, and the reasoning about its fix
options before the option it recommends. The claim verifier gives its evidence
and reason before its verdict, the coverage map gives the tests and the
untested paths before the rating, and the elaborate reviewer gives the gaps
before the score. A structuring prompt is exempt, because the judgment was made
in the analysis it copies.

Under `--json-schema` the order is part of the wire contract. The session fills
the schema it is handed, so `schema.FinderOutput` lists a finding's properties
in the order of `findingsOutputBlock`'s example, and
`TestFindingsOutputBlock_MatchesFinderOutputSchema` compares the two in
document order. `cliJSONSchema` re-encodes only the top level of the document,
so the nested order reaches the CLI as written; re-encoding it through a Go map
would sort the keys and put `actionability` and `confidence` before `problem`,
which `TestCLIJSONSchema_KeepsNestedPropertyOrder` catches.

## The named failure modes

The audit that pays this doctrine back across the builders looks for six
specific failures. Naming them makes them reviewable — a reviewer can point at a
line and say "that is sediment" instead of arguing taste.

- **No-op** — a sentence that instructs nothing checkable. "Be thorough and
  careful" adds no constraint the model can act on. *Caught by* asking of every
  sentence: what does the output look like if this line is deleted? If nothing
  changes, the line was a no-op.
- **Duplication** — the same instruction copied into more than one builder,
  free to drift. *Caught by* extraction into `components.go`; the drift between
  two copies is the tell.
- **Sediment** — wording that accumulated over edits and no longer pulls its
  weight: a qualifier on a qualifier, an example that restates the rule above it,
  a hedge left over from a constraint that has since been tightened. *Caught by*
  reading a block as a whole and asking which sentences survived only because
  nobody removed them.
- **Sprawl** — a prompt that grew long enough that its own important
  instructions compete for attention. Every added sentence dilutes the ones
  already there. *Caught by* the token cost (see below) and by the
  information-hierarchy test: if the lead instruction is now on screen three, the
  prompt has sprawled.
- **Premature completion** — a finish line the model can cross while the work is
  half done: a vague "done when it works", a criterion that covers the happy
  path but not the empty or error branch. *Caught by* the checkable-and-
  exhaustive test above.
- **Scattering** — one meaning fragmented across a document: a rule under one
  heading, its exception three sections down, its caveat in a closing note.
  Unlike duplication it repeats nothing, so no grep finds it, and a reader who
  acts on the first heading has half the rule. *Caught by* co-location: read a
  concept's heading and ask whether its exceptions and caveats live under it.

## The no-op test, applied to a whole pass

The six failure modes above are read at the resolution of a sentence: delete
the line, and ask whether the output changes. A pass can fail the same test at
the resolution of a *call*, and reading it will never reveal that, because every
sentence in it looks like it instructs something.

The claim-verification pass is the standing example. It hands the verifier a
finding's claim, tells it to confirm unless it finds quoted counter-evidence,
and adds "never refute on a hunch". Each instruction is deliberate — the pass may
only demote, never promote, so agreeing is the safe default — but all three push
the same way, and a verifier that agrees with everything is not verifying. It is
a no-op wearing a Claude call.

You cannot settle that by re-reading the prompt. You settle it by counting: the
pass records `sent`, `verdicts`, and `refuted` on every run in `gates.claim`,
written by `hygiene.VerifyClaims`. A refutation rate that stays at zero across
real runs is the evidence that the pass has stopped earning its tokens, and the
signal to sharpen it or delete it. On labeled data the count says more:
[`planwerk-eval -verifier-bench`](/how-to/run-the-quality-eval#measure-the-claim-verifier)
sends the verifier review comments experts rejected and ones they confirmed,
and a verifier that refutes both at the same rate is not telling them apart.
Instrumenting a suspicion is cheap, and rewriting a prompt on one is how a
hedge gets written.

A contradiction is a different matter from a suspicion. The verifier's
definition of "refuted" included "the cited symbol is not there", while its
evidence rule demanded a quoted file:line, which an absence cannot supply; and a
claim it could not check at all had nowhere to go but "confirmed". Both made the
count lie. The pass now refutes an absence with the search that came back empty,
and reports a claim it could not check as "unverifiable", which the gate records
as no verdict rather than as a confirmation, so the ratio counts only what was
actually checked.

The same idea guards the elaborate refine loop from the other direction. Its
reviewer is a fresh call that never sees the previous score, so it cannot be
talked upward by a number it already agreed to; and a refinement that returns the
draft it was given ends the loop rather than paying for a verdict that cannot
differ. On the skill surface, where the model scores its own draft, the rule is
written out: a score rises only when a line of the plan changed.

## Rationalizations must be earned

A hard rule states a constraint. It does not answer the sentence the model tells
itself just before it breaks one — "this issue is too large for one session, I
will ship the core and open a follow-up" — and a rule the model has already
talked its way around is a rule that did not fire.

So the implement prompts carry a table of those sentences, each paired with the
reason it is wrong (`implementRationalizationsBlock` in `components.go`). The
excuse sits next to its rebuttal, at the decision point, in the model's own
voice.

The discipline that keeps this from becoming sprawl: **a row must be earned by a
shortcut a session has actually taken.** Every row in the block today is the
excuse behind an existing hardening — the PARTIAL contract (decision 62), the
complete-report guard (decision 38), the circuit breakers, the one-shot session
rules. A row invented for an excuse nobody has observed instructs nothing; it is
a no-op that dilutes the rows around it, and the no-op test catches it: delete
the row, and if no output changes, it never belonged.

The corollary is that the table replaces prose rather than stacking on it. When
a rationalization moves into the table, the justification that used to trail its
hard rule inline comes out — the rule keeps its `NEVER`, the reasoning lives in
one place. `TestImplementRationalizationsDoNotDuplicateHardRules` asserts it: an
excuse that appears twice in one prompt failed the move.

## How the doctrine is enforced

The safety net is `internal/claude/prompts_golden_test.go` and its fixtures
under `internal/claude/testdata/prompts/`. Every builder has a golden test that
locks its exact output for a fixed context. Any edit to a prompt — intentional or
accidental — shows up as a byte-level diff in a `.golden` file, so an unintended
change to one builder cannot ride along in an unrelated commit.

When a prompt change *is* intentional, the workflow is to regenerate the
fixtures and review the diff:

```bash
go test ./internal/claude -update
```

The reviewer then reads the `.golden` diff as the real artifact of the change.
For an audit edit — collapsing duplication, deleting a no-op, sharpening an
imperative — the diff must be a wording or structure change only; if it would
alter what the model is asked to *do*, it is no longer an audit edit and needs to
be justified as a behavioral change on its own terms.

Token cost is the secondary signal. The session usage is reported by
`(*Client).LogUsageSummary` in `internal/claude/claude.go`; sprawl shows up there
as prompts that cost more without reviewing better. Trimming no-ops and sediment
lowers that cost as a side benefit, but the primary goal is a prompt that steers
the model predictably — cost is the thermometer, not the disease.

The summary reads per pass, not only per run (`usage.passes` in the data block
carries the same breakdown). A run fans out over a dozen sessions, so a per-run
total can say a review cost $12.80 and nothing about which prompt to open. The
resolution matters for sprawl specifically: the review-pattern catalog was ~31k
tokens of prompt injected into eight of them before the specialists were scoped
to their own areas ([decision 79](./design-decisions.md)), and that is the shape
of finding sprawl at the resolution of a *pass* — text a prompt tells the model
to ignore, paid for once per session that carries it.
Before a run, `planwerk-agent --dry-run <pr>` prints each pass's prompt size,
built by the same builders the sessions use, so a prompt change's size shows
up without spending a token ([decision 143](/explanation/design-decisions)).

The golden tests hold a prompt still; they cannot say whether it still fits
its reader. That check runs as an iteration, not as a build step, because it
needs a model to read the prompts and a person to judge the findings. The
repository's own `/iterate-prompts` skill (`.claude/skills/iterate-prompts/`)
runs one: it probes which model each alias resolves to today, compares that
and the commits since the last iteration with the ledger under
`.claude/prompt-audits/`, hands every prompt surface to the two audit agents
(`prompt-auditor` for the builders, `skill-auditor` for the skills and the
shared documents) in seven fixed slices, applies the wording-only findings on
a branch with the golden regeneration as the artifact, puts each behavioral
change to the author with the evidence it needs, and writes the next ledger
entry. The ledger is what makes the iterations cumulative: it records the
model ids and the vendor guidance an audit read, the findings it applied, and
the ones it deferred, so the next iteration starts from those instead of
re-finding them. `check.sh` under the skill's `scripts/` answers "is an
iteration due" for about a tenth of a dollar, which is the form a scheduled
job can run ([decision 116](./design-decisions.md)).

## Attribution

The vocabulary on this page — predictability, information hierarchy, the no-op /
duplication / sediment / sprawl / premature-completion failure modes — is adapted
from the `writing-great-skills` skill and `GLOSSARY.md` in
[mattpocock/skills](https://github.com/mattpocock/skills) (MIT), reframed from
authoring interactive Claude Code skills to authoring this project's
non-interactive prompt builders. That skill is `writing-for-agents` today, and
four later additions come from it (`mattpocock/skills@5beb35b`,
[decision 127](./design-decisions.md)): leading words and the negation they
replace, scattering and the co-location that catches it, the environment as a
source a prompt should point at rather than cache, and the pointer whose wording
decides whether its target is reached. Its two loads (context and cognitive)
and its router skills are left out: the description section above already
prices the context load, and the plugin ships no user-invoked skill a router
would index.

Three later additions come from
[addyosmani/agent-skills](https://github.com/addyosmani/agent-skills) (MIT). The
rationalizations table is that collection's signature device, carried by all of
its skills; the earned-row discipline is ours, and answers the sprawl the pattern
invites. The "no-op applied to a whole pass" test is its `doubt-driven-development`
skill's *doubt theater* signal — "across two or more cycles the reviewer surfaced
substantive findings and zero were actionable: you are validating, not doubting"
— restated as an empirical form of the no-op test we already had. The
description rule is from its `docs/skill-anatomy.md`: "do not summarize the
workflow — if the description contains process steps, the agent may follow the
summary instead of reading the full skill."

The planning-side domain sweep, the plan's `### Assumptions` section, and the
authority kinds in `interaction.md` are adapted from
[m4vic/socratic](https://github.com/m4vic/socratic) (MIT) — decisions 86 to 88.
What was taken is the collection's *scaffolding*: routing a change through the
domains it touches, naming what was assumed apart from what was risked, and
escalating only the decisions a repository cannot settle. What was left is its
697-question bank. Six of its domain files are ~25 KB of prompt, the shape of
sprawl [decision 79](./design-decisions.md) removed from the specialists, and
the rule that a line must be earned applies to a borrowed line as much as to one
we wrote. The adaptation is the doctrine working: an idea arrives as a question
bank and lands as a checkable, exhaustive completion criterion.

Three interview rules in `interaction.md` come from the `grilling` skill of
mattpocock/skills: asking the open decisions in rounds of the ones whose
prerequisites are settled, wording an inline question so that "yes" accepts its
recommendation, and ending the questions when nothing is left open
([decision 125](./design-decisions.md)). The glossary checks in the same file
come from its `domain-modeling` skill (decision 126). What was left is the
premise that every decision belongs to the human, which decision 88 already
answered with the authority kinds, and the prose-only interview, which the
plugin does not need because it runs in one harness.

The field order under [*The evidence before the
verdict*](#the-evidence-before-the-verdict) comes from
[alibaba/open-code-review](https://github.com/alibaba/open-code-review)
(Apache-2.0, `alibaba/open-code-review@375f64c`), whose review filter's tool
schema carries the comment quoted there
([decision 136](/explanation/design-decisions)). What was taken is the rule and
its evidence. OCR keeps its order by choosing field names that Go's
alphabetical encoding sorts into place; this repository embeds its schemas as
documents whose nested order the encoder never touches. The per-file ledger of
`/planwerk:review` and its hardened git invocations come from OCR's delegation
skill ([decision 151](./design-decisions.md)): every changed file ends reviewed
or skipped with a reason, the report states the coverage, and every git call
that prints a patch runs without a pager, an external diff, a text conversion,
or color. What was left is its `ocr delegate` CLI, which selects the files and
resolves the rules for the host agent; here git lists the files, and the
patterns the base commits are the rules.

Two prose rules come from
[harry-sandhu/ASD-STE100](https://github.com/harry-sandhu/ASD-STE100) (MIT,
`harry-sandhu/ASD-STE100@62a6f8f`), a skill that applies Simplified Technical
English to AI-written explanations, documentation, and review findings
([decision 183](./design-decisions.md)). What was taken is its sentence
discipline where it was missing: active voice with the actor named in the
documentation the sessions write, and one name for one thing in every artifact.
What was left is its approved-word list, which would rename words this
repository defines (`verified` is a Confidence label), its sentence-length caps
and verb-form bans, whose uniform rhythm is itself a tell of machine prose, and
the skill as a whole, which would be a second copy of `house-style.md`.
