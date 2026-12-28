# Review methodology

The review prompt uses techniques inspired by [gstack](https://github.com/garrytan/gstack) to maximize review quality.

## Staff Engineer Persona

Claude is instructed to review as a Staff Engineer, applying specific cognitive patterns:

- *"What happens at 10x scale?"* — Load, data volume, concurrent users
- *"What's the blast radius?"* — If this code fails, what else breaks?
- *"What happens at 3am?"* — Error paths, oncall clarity, log quality
- *"Would a new team member understand this?"* — Code clarity and intent
- *"Where are the tests?"* — Does every new behavior have a test?
- *"Would I find this in the docs?"* — Is this feature discoverable from documentation?

## Scope Drift Detection

Before reviewing code quality, the tool checks for:

- **Scope Creep**: Files changed that are unrelated to the PR title/description
- **Missing Requirements**: Requirements from the PR description not addressed in the diff

## The Diff Every Pass Reads

Before a diff-scoped session starts (the review, the adversarial pass, the
domain specialists, the feature-compliance check, the simplify finder, and the
implementation verifier), the tool writes the diff to a file with
`git diff --no-ext-diff --no-textconv --no-color`. A diff driver, a text
conversion, or a color setting configured on the machine therefore cannot
change what the reviewer sees, and a large diff is not cut down to the preview
a long command output gets. The prompt names the file and its line count, and
the session reads every line of it a page at a time. It takes a finding's line
from the hunk header or the source file, because the line numbers it reads are
the diff file's own. When the file cannot be written, the session runs
`git diff` itself as before. The `implement` self-review reads the same file,
which from its second round on is `git diff <pre-fix commit>`. The coverage map
lists the changed files itself, and the audit has no diff.

`--diff-exclusions` leaves three kinds of changed file out of that diff:

- lock files, by name (`go.sum`, `package-lock.json`, `yarn.lock`,
  `pnpm-lock.yaml`, `Cargo.lock`, `poetry.lock`, and their kin), which a
  reviewer judges through the manifest beside them;
- the changed files under a `vendor/` or `node_modules/` directory, one entry
  per directory;
- files whose leading comment says `Code generated … DO NOT EDIT.`, which a
  reviewer judges through the generator input. A hand edit to such a file is
  therefore not reviewed.

A test is never left out unless it lies under a vendored directory, where it
is third-party code like the rest of that directory. A vendor directory under a
test directory, such as `testdata/vendor/`, is a fixture and stays. A change
made only of files these rules match is diffed in full. The prompt lists every
file it left out, in a fence it names as data because the pull request's author
picks the paths, and the report lists them
([Excluded Files](/reference/output-format#excluded-files)), so an opted-in run
never loses a file silently.

The flag is off by default because the pull request under review decides which
of its files a rule matches: a file under any `vendor/` directory, or one that
opens with the generated-code comment, leaves the diff by its own path or its
own first line, so a default-on rule would let an author hide a change from
every pass. See [design decision 137](/explanation/design-decisions).

## Three-Pass Review Checklist

Claude works through a structured checklist in three passes:

| Pass | Focus | Categories |
|------|-------|------------|
| **Pass 1 — Critical** | Always checked | SQL & Data Safety, Race Conditions, Error Handling, Security, Input Validation, LLM Output Trust, Crypto |
| **Pass 2 — Semantic** | Requires tracing beyond the diff | Enum Completeness, Conditional Side Effects, Type Coercion, Test Coverage for New Code, Documentation Completeness |
| **Pass 3 — Informational** | Checked if time permits | Magic Numbers, Dead Code, Test Quality, Performance, API Contract, View/Frontend, Time Window |

The checklist above is the embedded default. A repository can replace it with
`.planwerk/checklist.md` and append its own items with Markdown files under
`.planwerk/checklist.d/`. Both are read from the pull request's base branch,
and the review reports a change to either as `Review Configuration Changed`.
See [Customize the review checklist](/how-to/customize-the-review-checklist).

## Suppressions

To reduce false positives, the following are explicitly suppressed:

- TODO/FIXME comments with issue tracker references
- Missing tests for trivial getters/setters (does not suppress missing tests for functions with logic)
- Import ordering or formatting differences
- Variable naming matching existing project conventions
- Missing documentation on private functions (does not suppress missing docs for public APIs)
- Minor style preferences
- Code that was not changed in the diff (only added or modified lines are reviewed)

A review pattern can also name the cases its own checks do not cover, in a
`## Not a finding` section beside them (see the
[pattern format](/reference/review-patterns#pattern-format)). Those entries are
part of the pattern's body, so every pass that carries the pattern reads them,
the adversarial pass and the domain specialists included. The list above
reaches only the review and the audit. Like the list, each entry names a kind
of case, never a level of confidence.

## Test & Documentation Verification

After the checklist passes, the review explicitly verifies:

- **Test Completeness**: Every new or significantly modified function should have corresponding tests matching the project's testing conventions. The tool actively searches for all test categories: unit tests (`_test.go`, `test_*.py`, `*.spec.ts`), integration tests (`tests/integration/`), and E2E tests (`e2e/`, `chainsaw/`, `.chainsaw/`, `chainsaw-test.yaml`, kuttl). If the project uses multiple test types, new code must include matching tests for each category. Missing E2E tests are flagged separately from missing unit tests.
- **Documentation Completeness**: New public APIs, CLI flags, configuration options, and user-facing behavior changes must be reflected in documentation (README, CHANGELOG, doc comments).
- **New File Detection**: Newly added source files are flagged as candidates for documentation if they are not test files or internal configuration. Test file detection covers language-based conventions as well as infrastructure test patterns (Chainsaw, E2E directories).

## Anti-Sycophancy Rules

Claude is instructed to be direct and decisive — no hedging with phrases like "you might want to consider" or "this could potentially cause". Every finding takes a clear position.

## Actionability Classification

Each finding is classified by actionability:

| Classification | Meaning | Examples |
|----------------|---------|----------|
| **auto-fix** | A senior engineer would apply without discussion | Dead code, magic numbers, missing error wrapping |
| **needs-discussion** | Requires team input before fixing | Security decisions, API changes, behavioral changes |
| **architectural** | Needs a broader design conversation | Wrong abstraction, missing layer, significant refactor |

The actionability values and their downstream `FixClass` mapping are documented
in the [output format reference](/reference/output-format#actionability-levels).

## Adaptive Specialist Gating

With `--specialists`, the review fans out into eight domain reviewers that run
concurrently and merge their findings. To avoid spending a full fan-out on a
small change, each specialist is *gated*: it runs only when the PR diff touches
files relevant to its domain.

| Specialist | Runs when the diff touches |
|------------|----------------------------|
| `security` | always (a missed vulnerability is too costly to gate) |
| `data-migration` | always (a destructive migration is too costly to gate) |
| `testing` | any source-code file |
| `performance` | any source-code file |
| `maintainability` | any source-code file |
| `api-contract` | a routing / request-handler file (`api/`, `routes/`, `handlers/`, `controllers/`, or a `*handler*` / `*route*` / `*controller*` file) |
| `ui` | a UI file: markup, a stylesheet, a component (`.html`, `.css`, `.scss`, `.jsx`, `.tsx`, `.vue`, `.svelte`, `.astro`, …), or a view template (`.erb`, `.hbs`, `.twig`, `.blade.php`, …); plain `.js` and `.ts` files do not count |
| `diagram` | a diagram file: the source of a diagram tool (`.mmd`, `.puml`, `.drawio`, `.excalidraw`, `.dot`, `.d2`, …), an image draw.io or Excalidraw embeds its source in (`.drawio.svg`, …), or an `.svg`, `.html` or `.htm` file whose path contains "diagram"; a diagram inside a Markdown fence does not count |

A file counts as source code unless it is documentation, configuration, data,
or media (`.md`, `.yaml`, `.json`, `.png`, …). Gated-out specialists are
skipped, and the report lists them as gated out beside the ones that ran, so a
5-line docs-only PR runs only the two always-on specialists instead of all eight.
When the changed-file set cannot be determined, the gate fails open and every
specialist runs.
`--dry-run` shows the gate's choice for a pull request before any session
runs: each specialist with whether it runs and, for a skipped one, the kind of
file the diff did not touch.

The same fan-out runs inside `implement`'s self-review, on the first round of
its review-and-fix loop (see [Shared with `implement`'s self-review](#shared-with-the-implement-self-review)).
Both the adversarial finder and each specialist are also grounded in the
project's review-pattern catalog, so a pass inspecting a fresh diff applies the
same patterns a later review of that diff would. A specialist gets the part of
the catalog its domain reads on rather than all of it: each declares its review
areas (security → `security`, testing → `testing`, maintainability → `quality`,
`architecture`, `documentation`, and so on), and the prompt renders only those
patterns. The rest are patterns the prompt already tells the pass not to act on,
since it reviews ONLY its domain — and they are still applied in full by the
primary review and adversarial passes, which carry the whole catalog. A
specialist that declares no areas, or whose areas match no loaded pattern, falls
back to the full catalog. Under `review --scope-patterns`, the primary review
carries in full only the patterns that apply to every file or that its changed
files match, and an index of the rest it can open (see
[How a Session Receives the Catalog](/reference/review-patterns#how-a-session-receives-the-catalog)).

## Partitioned Review

One review session reads the whole pull request
([design decision 1](/explanation/design-decisions)), and on a change of
dozens of files that session reads some files closely and skims the rest, as
the [changed-file record](#changed-file-coverage) shows. `--partition-files N`
(config `review.partition-files`), off by default, splits a pull request whose
diff keeps more than N changed files into partitions and gives each one a
primary-review session of its own.

The split is computed in Go before any session runs, from the paths and the
line counts alone. The changed files the diff keeps (after
`--diff-exclusions`), without the `.planwerk/` planning artifacts the review
ignores, are sorted by directory, then path, and cut into runs that stay inside
one directory. The paths are the ones git prints unquoted, so a session's diff
holds a file whose name git would quote. The runs are packed in order into
partitions of at most N files and at most a line budget: the pull request's
added plus deleted lines spread evenly over ceil(files / N) partitions. A file
larger than the budget gets a partition of its own, and when git could not
count the lines only the file cap applies. The same files always give the same
partitions.

The partition sessions run at most four at a time, beside the secondary passes.
Each reads a diff of its own files, a renamed file paired with its old path as
in the whole diff, and its prompt lists its partition (in the Changed Files
section when there is one) and the files the other sessions review. It reviews
its partition in full, reads another session's file where one of its own
depends on it (a caller, a changed signature, a test), and reports a defect it
finds there too. Partition 1 also reports the findings that belong to no
partition: those about the pull request as a whole that carry no file (a
missing requirement, commit coherence, a TODO), and those on a file no
partition holds, such as a stale document the change did not touch. The other
partitions report findings on the listed files.

Each partition's findings are [anchored](#line-anchoring) like a pass of their
own. Then the partitions fold together under the one `review` label, so two
partitions that report the same defect merge into one finding without the
confidence boost two passes earn. The recommendation is the strongest verdict
any partition gave (do not merge, then merge after fixes, then a verdict it
cannot read, then merge). On a tie the first partition that returned findings
gives it, so a clean partition's `merge because the review found no issues`
never ends a report that lists another's findings. The summaries are joined in
partition order. The file-less dedup runs even without a secondary pass, and
the snippet gate, the claim check and the changed-file record run once on the
merged set. The record joins every session's account, and its 200-file cap
applies per session. The adversarial pass, the specialists, the coverage map
and the compliance check review the whole pull request, as without the flag. A
failed partition fails the review, since a report that lost one would claim
coverage it does not have, and the partitions that had not started are skipped.

Each partition costs one review prompt, pattern catalog included, and
`--max-findings` caps each session rather than the run. The report records the
plan ([Partitioned Reviews](/reference/output-format#partitioned-reviews)). The
flag stays off by default until the [quality eval](/how-to/run-the-quality-eval)
measures it on multi-file cases: every case of its corpus changes one file, so
partitioning never triggers there
([design decision 142](/explanation/design-decisions)).

## Line Anchoring

Every pass reports a line for each finding, and the model miscounts: it names
a line a few rows off, or the old-side number of a changed hunk. Before the
passes are merged, each finding is anchored on the code it quotes. Its
`code_snippet` is compared line by line with the finding's file as it stands at
the reviewed head. Whitespace, `//` comment markers, and one leading `+` from a
quote copied out of `git diff` are ignored, and blank lines are skipped on both
sides. A leading `-` is kept as the line's own content, as in a YAML or
Markdown list item, so a deleted line never matches a copy of it that survives
at the head. A quote of a replaced hunk is matched by its added lines.

A quote line of at least 16 normalized characters is distinctive.

- A model range that lies inside a match is kept (`anchored`).
- So is a model range that touches no match but holds one of the quote's
  distinctive lines, as the whole line or within it, which covers a quote with
  an elided, trimmed, or reconstructed line (`anchored`). A whole-line copy of
  the quote elsewhere in the file does not move it.
- Otherwise the finding moves to the only match, or, when the quote matches in
  several places, to the one nearest the model's line (`reanchored`).
- A quote that its own file does not hold, not even one distinctive line
  within a longer line, and that appears at exactly one place across the other
  changed files moves the finding there, file and lines (`relocated`). Those
  are the changed files the review reads: a file `--diff-exclusions` leaves out
  is never searched, so no finding moves into it. Every finding is first
  searched in its own file, and no finding is relocated while a file it would
  be searched in, its own or another changed file, was left unread for its
  size or the 32 MiB read budget: that file may hold the quote.
- A quote with no distinctive line, such as `return nil` or an
  `if err != nil { return err }` block, confirms a line, and moves a finding
  only to the one place in its own file that holds it: never to the nearest of
  several places, and never to another file.
- A quote found nowhere, or found several times with no line to choose by,
  keeps the model's line and is stamped `unanchored`. `--inline` posts no
  comment for it and a [SARIF](/reference/output-format#sarif) result for it
  has no region; it stays in the summary. Its line still keeps an outdated
  thread it overlaps open under `--resolve-outdated`
  ([Resolving outdated threads](/reference/output-format#resolving-outdated-threads)).

Only the head content is searched, so a quote of deleted code, with its `-`
markers, anchors nothing and every inline comment lands on the right side of
the diff. A deleted line quoted without its `-` reads as head code and may
still land on a copy of it the change left. Anchoring runs before the merge
because the merge matches findings within ±3 lines. When the merge folds an
`unanchored` finding into one that another pass placed, the folded finding
takes the placed lines. Anchoring moves no finding between report sections.
Each finding it examined carries `line_check`, and the run's counts, taken per
pass before the merge, land in `gates.anchor`
([Demotion-Gate Records](/reference/output-format#demotion-gate-records)).

## Cross-Pass Merge and Dedup

When a secondary pass contributes findings (`--thorough`, `--specialists`, or a
feature-compliance pass), or the partitions of a partitioned review do, the
pipeline folds them into the primary review. Two
independently worded passes almost never produce byte-identical titles, so the
merge matches *fuzzily*: two findings fold together when they share the same
file, their line ranges overlap within ±3 lines, and their titles share at least
half their tokens. A folded pair keeps the higher severity, unions its
provenance, and — the first time a finding is confirmed by two or more distinct
passes — has its confidence boosted one step.

A secondary pass that fails does not fail the review. The merge goes on without
it, the report names it with its error, and the result is not cached
([Pass Status](/reference/output-format#pass-status)).

Findings with no file cannot be anchored by the fuzzy matcher, so a single cheap
structure-tier call groups the file-less duplicates by index; the pipeline folds
each group in Go with the same merge semantics. The dedup call is non-fatal: if
it fails, the findings ship unmerged.

The line anchor and the merge, dedup, snippet-gate, and claim-verification
stages live in the shared `internal/hygiene` package, so `implement`'s
self-review runs the exact same hygiene the reporting path does — see [Shared with `implement`'s self-review](#shared-with-the-implement-self-review).

## Claim Verification

The snippet gate demotes a finding whose quoted code cannot be found in the
changed files, but it verifies the *quote*, not the *claim* — a finding passes
by quoting one real line even when its conclusion is wrong. After the snippet
gate, a claim-verification pass re-checks every BLOCKING and CRITICAL finding
against the checkout in one batched, read-only call. For each finding the
verifier writes its evidence and its reason first and its verdict last:
confirmed, refuted, or unverifiable when the checkout cannot settle the claim.
It refutes *only* with concrete quoted counter-evidence or a named search that
came back empty. A refuted finding is demoted to `uncertain` confidence with the
refutation attached as a `**Claim check**` note, which routes it into the
Unverified / Low-Confidence section rather than dropping it. The pass is
fail-open: a failed call publishes the findings unchanged.

Both gates record what they did, not only what they rejected. Each stamps every
finding it examined with its own per-finding outcome, and each writes run-level
counts — findings examined, verdicts returned, and demotions — onto the result,
where they ride the cached result and the machine-readable data block. This is
what makes the claim verifier's `refuted / sent` ratio answerable from history: a
verifier that refutes nothing across many runs is agreeing rather than verifying,
and telling the two apart needs the number, which now accumulates from real runs
instead of dying in a log line. See
[Demotion-Gate Records](/reference/output-format#demotion-gate-records) for the
recorded shape.

The ratio from real runs cannot say whether a refuted finding was wrong,
because a real finding carries no label. `planwerk-eval -verifier-bench`
measures that on AACR-Bench's expert-labeled review comments: it compares the
refute rate on comments experts rejected with the rate on comments they
confirmed. See
[Measure the claim verifier](/how-to/run-the-quality-eval#measure-the-claim-verifier).

## Redacted Secrets

A finding quotes the code it is about word for word, so a finding about a
committed secret would repeat the secret in the report, in the comment
`--post-review` posts, and in the cache. After the checks above, which need the
original quote, the pipeline replaces each secret it recognizes in the findings
and the summary with a marker such as `[REDACTED:github-token]`, and logs how
many it replaced. The patterns are the ones it applies to the pull request's
title, body, and commit log before a session reads them. They cover common
token formats and assignments to names like `password` or `api_key`; a secret
in another form still gets through, and a long function name assigned to such a
variable can be replaced by mistake.

An auto-fix finding whose suggested fix holds a marker is posted as a plain code
block rather than as a GitHub suggestion, since GitHub would commit the marker.

## Changed-File Coverage

The review prompt lists the files the pull request changes, right under its
scope: one line per file with its path, how it changed (added, modified,
deleted, renamed or copied from another path, type-changed) and its added and
removed line counts. The list leaves out the files `--diff-exclusions` left out
of the diff and the `.planwerk/` planning artifacts, but keeps
`.planwerk/checklist.md`, the `.planwerk/checklist.d/` files appended to it
(see [Customize the review checklist](/how-to/customize-the-review-checklist))
and `.planwerk/review_patterns/`, since a change to those is a finding. The
prompt asks for every listed file to get its own pass over its diff, a test, a
document, a deleted file and the smaller half of a pair (an interface beside
its implementation) included, and for an account of each in `files_reviewed`:
reviewed, or skipped with a reason.

After the gates, the pipeline compares the account with the list and records
how many files were listed, how many the session reported reading, and which
it skipped or left out. The report names those in a Files Not Reviewed section
before the Summary ([Changed-File Coverage](/reference/output-format#changed-file-coverage)).
The record never moves a finding, because a session can call a file reviewed
it never opened: it shows the reader where the findings cannot come from, not
proof of where they do. A pull request with more than 200 listed files gets no
list and no record, unless it is [partitioned](#partitioned-review) so that no
session lists more than 200. The list is handed to the session rather than left
for it to work out, because the check needs the session to answer for exactly
the files the pipeline counts ([design decision 138](/explanation/design-decisions)).

## Shared with the `implement` self-review

Everything above — the specialist fan-out, the line anchor, the cross-pass merge
and dedup, the snippet gate, and claim verification — is behavior the `review`
command and the `implement` command's self-review both run, out of the shared
`internal/hygiene` package. The changed-file check is the exception: it runs in
the `review` command only, since `implement`'s finders are handed no list of
changed files. The distinction is what each command does with the result. `review`
*reports*: it renders every finding, routing the ones that did not survive
hygiene into an Unverified section a human can weigh, and under `--inline` posts
none of those as a comment on the diff. `implement` *acts*: a
second session edits the branch to resolve findings, unattended, with no human to
catch a hallucinated one before it becomes a commit.

That difference is why the acting path treats hygiene as a gate. A finding must
survive the same stages — merge, dedup, snippet gate, claim verification — before
`implement`'s editing session may act on it. The line anchor runs first but
withholds nothing: it only corrects the line the editing session is handed.
Findings that do not survive are reported (on stdout and on the issue) but
never applied: the restriction is enforced by the harness, not requested in the
editing session's prompt. Among
the survivors, INFO is optional: the editing session applies an INFO finding only
when the fix stays in the code the finding cites and changes no behavior. That
one rule is asked in the prompt rather than enforced by the harness. Each posted
round report counts what the session was handed by severity and labels every
entry it resolved or skipped with one, so how often it applies an INFO finding
can be read off the issue ([design decision 124](/explanation/design-decisions)). A
specialist that fails on the first round is named, with its error, under
`### Passes that failed` in that round's report. To bound
the cost, `implement` runs the fan-out on the first round of its review loop only;
later rounds re-check the applied fixes with the cheaper adversarial finder alone,
and at a narrower scope: the first round reviews the whole branch diff, while
every round after it reviews only what the previous round's fixes changed
(`git diff <pre-fix commit>`). The branch has already been reviewed in full by
then, so the question a later round answers is whether the fixes hold — not the
one the first round already asked.
See [Review-and-Fix Pass](/how-to/implement-an-issue) for the operator's view and
[design decision 72](/explanation/design-decisions) for the rationale.

## Applied to an audit

The `audit` command runs the line anchor, the snippet gate and claim
verification on its findings too, in the same order and before the cache
write, so a cache hit serves the gated findings. An audit has no diff, so each
stage works from the checkout as it stands:

- Each quote is anchored to its line in the finding's own file. There is no
  relocation to another file, because an audit has no bounded set of files to
  search.
- The snippet gate's ground truth is the whole checkout: the files the
  findings cite first, then every readable text file outside `.git`, `vendor`
  and `node_modules`, up to the 32 MiB budget. The cited files go first so
  neither the budget nor a skipped directory leaves one out. Only regular
  files of at most 4 MiB are read: a symlink is never followed, so a committed
  link out of the checkout, or to a device such as `/dev/zero`, neither feeds
  nor stalls the gate. A quote found nowhere in it is demoted.
- A finding that cites no line, quotes nothing and names a path the checkout
  lacks is the missing-file finding the audit prompt allows. The missing path
  is its evidence, so it passes. Any other finding that quotes nothing is
  demoted, as in a review.
- Claim verification is unchanged: every BLOCKING and CRITICAL finding goes
  to the verifier in one read-only session.
- Secrets are redacted last, as in a review
  ([Redacted Secrets](#redacted-secrets)).

The `/planwerk:audit` skill verifies its own findings instead
([design decision 121](/explanation/design-decisions)), and
[design decision 140](/explanation/design-decisions) records why the command
gates its findings.

## Before the pull request

The [`/planwerk:review` skill](/how-to/review-a-change-interactively) applies
this methodology in the author's checkout before a pull request exists: the
persona questions, the checklist classes, the test and documentation checks,
the suppressions, and the severity ladder. In place of the line anchor, the
snippet gate and claim verification it checks every lead by hand, quoting the
triggering lines from the reviewed tree and running the searches that would
refute it. It reads the review patterns, and the checklist with its
`.planwerk/checklist.d/` fragments, at the base, as the command does, and
accounts for every changed file as reviewed or skipped with a reason, as the
command's [changed-file coverage](#changed-file-coverage) does. A Go
test fails when its ladder, its suppressions, or its checklist classes stop
matching the review prompt's blocks.
