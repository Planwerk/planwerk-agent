# Use the skills

planwerk-agent ships fifteen Claude Code Skills. Seven author the issues the
rest of the pipeline consumes, one settles the decisions a Meta Issue deferred to
a spike, one implements a prepared issue directly in your checkout, one reviews
a change in your checkout before its pull request exists, one diagnoses a
reported bug from a failing reproduction to its fix, one repairs a pull request
whose checks went red, one rebases a pull request whose base moved, one
restructures a branch's commits into a history a reviewer can read, and one
rewrites prose that reads machine-written:

| Skill | What it does |
|-------|--------------|
| `/planwerk:draft` | Turns a rough idea into a ready-to-file issue through a short clarifying conversation |
| `/planwerk:elaborate` | Expands an issue into an engineering plan grounded in the repository |
| `/planwerk:cleanup` | Surveys a codebase for dead and duplicated code, and files a Meta Issue with a phased, evidence-backed cleanup plan |
| `/planwerk:audit` | Audits a codebase against its review patterns and the catalog's principles, verifies every finding against the line it cites, and files one issue per work package worth a pull request |
| `/planwerk:meta` | Splits a Meta Issue into linked, dependency-ordered Sub Issues |
| `/planwerk:decide` | Verifies the decisions a Meta Issue's split deferred to a spike, and folds the outcomes into the Meta Issue and every Sub Issue that assumed one |
| `/planwerk:revisit` | Re-checks a prepared issue against what has actually landed since, and corrects what went stale |
| `/planwerk:clarify` | Answers the open questions that stopped a planning session, and records them in the issue body |
| `/planwerk:implement` | Implements a prepared issue in your checkout — a plan the skill reviews against the command's plan-review checks and you approve in plan mode, one complete pull request behind your yes, simplified in the same session, without the pipeline's code review and verification passes |
| `/planwerk:review` | Reviews your branch against its base, or your uncommitted changes, before a pull request exists — every finding verified against the line it cites, every changed file reviewed or skipped with a reason |
| `/planwerk:diagnose` | Reproduces a reported bug with a feedback loop that goes red before any theory, and fixes the root cause behind a regression test in one pull request |
| `/planwerk:fix` | Repairs a pull request's failing CI checks, and asks you at the forks a diagnosis cannot settle |
| `/planwerk:rebase` | Rebases a pull request onto its base in your checkout, resolves each conflict so both sides survive, settles the review threads the base already answered, and corrects what the rewrite left stale in the PR body |
| `/planwerk:restructure` | Rewrites a branch assembled by hand or across sessions into the history it would have had if written in one go, with fixups folded in and every message in the house style, and leaves the content, the authors, and the trailers unchanged |
| `/planwerk:humanize` | Rewrites existing prose to remove the signs of AI writing, preserving every fact |

`draft` and `meta` replace the subcommands of the same names, which were
removed. Each skill needs decisions only a human can make, and a skill can ask
for them mid-run in a way a one-shot subcommand never could.

Six exist both ways. `elaborate` is also the
[`elaborate` command](/reference/cli#elaborate), `fix` is also the
[`fix` command](/reference/cli#fix), and `rebase` is also the
[`rebase` command](/reference/cli#rebase), for unattended use in CI. Reach for a
command when nobody is watching — it has to guess where the skill would have
asked, and the `rebase` command can only abort at a conflict the skill would
bring to you. `audit` is also the [`audit` command](/reference/cli#audit),
which loads the embedded catalog and the wiki's patterns and prints every
finding; the skill reads the patterns the checkout commits, verifies each
finding against the line it cites, and files issues only behind your yes. For
`implement` the difference is more than supervision: the
[`implement` command](/reference/cli#implement) has its plan reviewed, and
runs simplify, review, and verification passes over the result, each in a
fresh session. The skill reviews its own plan and runs the simplify pass
itself, in the session that wrote the plan and the code, and deliberately omits the code review
and the verification — you approve the plan and read the diff instead. `review` is also the
[`review` command](/reference/cli#review-default-command), which needs a pull
request; the skill reviews your branch, or your uncommitted changes, before one
exists, and accounts for every file the change touches. `diagnose` exists only
as a skill:
its hypothesis checkpoint and its stop when no loop can be built both need you.
So does `restructure`: who is credited when two authors' work meets in one
commit, and whether to rewrite a history reviewers have already read, are
yours to decide.

## Install

The repository is a Claude Code plugin marketplace. Register it once, then
install the plugin:

```bash
claude plugin marketplace add planwerk/planwerk-agent
claude plugin install planwerk@planwerk-agent
```

Restart Claude Code. `/planwerk:draft`, `/planwerk:elaborate`,
`/planwerk:cleanup`, `/planwerk:audit`, `/planwerk:meta`, `/planwerk:decide`, `/planwerk:revisit`,
`/planwerk:clarify`, `/planwerk:implement`, `/planwerk:review`,
`/planwerk:diagnose`, `/planwerk:fix`, `/planwerk:rebase`,
`/planwerk:restructure`, and `/planwerk:humanize` are now available in any
session.

To update after a new release:

```bash
claude plugin update planwerk
```

To develop against a local checkout instead of GitHub, point the marketplace at
the directory:

```bash
claude plugin marketplace add /path/to/planwerk-agent
claude plugin install planwerk@planwerk-agent
```

Confirm what got installed with `claude plugin details planwerk`.

## Prerequisites

The skills call the [`gh` CLI](https://cli.github.com/), so `gh auth status` must
succeed. `/planwerk:elaborate`, `/planwerk:decide`, `/planwerk:revisit`, and
`/planwerk:clarify` read the repository, so run them from inside a checkout of
the repo whose issue you are working on. `/planwerk:implement` goes further: it
writes code, so it needs a clean working tree it can branch in, on an
up-to-date default branch. `/planwerk:diagnose` writes code too: it needs a
clean working tree on an up-to-date default branch, and the repository's own
build and test tooling, which its loop runs. `/planwerk:fix` and `/planwerk:rebase`
need the PR's own head branch checked out, with a clean working tree.
`/planwerk:restructure` needs the branch it restructures checked out, with a
clean working tree, and the repository's build and test tooling, which it runs
at every commit it builds; without `gh` it restructures without the pull
request. `/planwerk:cleanup` and
`/planwerk:audit` examine the code itself, so they always run from inside a
checkout, on an up-to-date default branch. `/planwerk:review` reviews the
branch you are on as it stands, so it runs from a checkout's root and needs
neither a clean tree nor a pull request; without `gh` it reviews against the
default branch and reads no memory. `/planwerk:draft`
and `/planwerk:meta` only talk to the GitHub API and need no checkout.
`/planwerk:humanize` is the inverse: it works on files in your checkout and
needs no GitHub access at all.

Ten skills read the [project memory](#project-memory) through
`planwerk-agent brain memory`, so they need the `planwerk-agent` binary on
`PATH` for it. Without the binary they read no memory, and nothing else about
them changes.

## Draft an idea

```
/planwerk:draft owner/repo add a dark mode toggle to the settings page
```

The skill resolves the target repository, asks its clarifying questions in
rounds of at most five, in your own language, drafts the issue in English, checks the tracker
for near-duplicates, shows you the rendered body, and files it only after you say
so. See [Draft an issue](/how-to/draft-an-issue).

## Elaborate it into a plan

```
/planwerk:elaborate owner/repo#42
```

The skill reads the issue and its Meta/Sub-Issue neighborhood, walks the
repository, and then asks you about the decisions the plan cannot make on its
own — each one grounded in a concrete file it just read. It scores its own draft
for executability and refines until the score clears 8, then asks whether to
replace the issue body or post a comment. See
[Elaborate an issue](/how-to/elaborate-an-issue).

## Plan a codebase cleanup

```
/planwerk:cleanup
```

Run it from inside a checkout. The skill surveys the repository for dead code
and duplicated code — read-only detectors already on `PATH` first, hand
searches for what tools miss — and treats every hit as a lead: a finding
reaches the Meta Issue only after the searches that would refute it (the
identifier as a word, as a string literal, across build variants) come back
empty. Verified findings are grouped into compact phases sized one pull
request each, deletions before the consolidations they dissolve. A public
surface is never asserted dead from an internal search alone: those
candidates come to you as questions, and what you leave open lands in an
`## Open decisions` block `/planwerk:decide` can settle later. It files one
Meta Issue on your yes and deletes nothing. See
[Plan a codebase cleanup](/how-to/plan-a-codebase-cleanup).

## Audit the codebase in your checkout

```
/planwerk:audit
```

Run it from inside a checkout. The skill applies the review patterns the
repository commits under `.planwerk/review_patterns/`, the design and
technology principles the planwerk catalog teaches, and the questions a Staff
Engineer asks of any module — blast radius, the error path at three in the
morning, where the tests are — to the whole tree, with the read-only detectors
already on `PATH` run first. Every hit is a lead: it becomes a finding only
once the skill has quoted the lines that trigger it and run the searches that
would refute it, and its severity comes from the same ladder the command uses,
never from how it reads. The calls only you can make — a dependency jump, a
public surface, a fix that changes behavior — reach you as questions. Findings
at warning and above are grouped into work packages sized one pull request
each, checked against the tracker so a repeat audit files nothing twice, and
filed as one issue per package on your yes. It changes no code, and hands dead
and duplicated code to `/planwerk:cleanup`. See
[Audit a codebase interactively](/how-to/audit-a-codebase-interactively).

## Split a Meta Issue

```
/planwerk:meta owner/repo#113
```

The skill decides the breakdown itself, then verifies it — coverage against the
Meta Issue's own work-package list, an acyclic dependency graph, vertical slices,
draft depth — and shows you the result before filing anything. On your approval it
files each Sub Issue, links it natively under the Meta Issue, records the
`blocked by` dependencies, and back-fills the Meta Issue body with the new issue
references. See [Split a Meta Issue](/how-to/split-a-meta-issue).

## Settle a Meta Issue's decisions

```
/planwerk:decide owner/repo#767
```

Some Meta Issues defer a block of decisions to a spike when they are split —
each item pairing a recommendation with something nobody has checked yet, and
`/planwerk:meta` already filed a Sub Issue whose job is verifying and recording
the outcomes. The skill verifies every item against the repository and
whatever it names as its own source, puts the genuine judgment calls to you —
largest blast radius first, citing what a sibling Sub Issue already assumes —
and records the outcomes in the Meta Issue's own decisions block. It then
corrects every open sibling whose body cites a decision that turned out
different from what it assumed, minimal diff, and leaves closed siblings and
Sub Issue depth alone. See
[Settle a Meta Issue's decisions](/how-to/settle-meta-issue-decisions).

## Revisit it once it has aged

```
/planwerk:revisit owner/repo#42
```

An issue is planned against a snapshot: the files that existed, the siblings that
had not landed. The skill re-checks every claim the issue makes against the
current default branch, and re-checks a Sub Issue's scope against what its
closed siblings actually **merged** rather than what their bodies promised. It
returns one of four verdicts — Current, Stale, Re-scoped, or Obsolete — and
corrects the body under a minimal-diff rule: every changed line traces to a check
that failed, and you approve a diff rather than a rewritten body. It never
changes the issue's depth, and never closes anything. See
[Revisit an issue](/how-to/revisit-an-issue).

## Clarify it when planning stops

```
/planwerk:clarify owner/repo#42
```

`implement` plans before it writes code, and a planning session that hits a
question it has no authority to answer reports `STATUS: NEEDS_CONTEXT` and aborts
the run; an implement session that stops the same way on a `PLAN_READY` plan
leaves its report instead. The skill reads that posted plan or report, and
answers from the repository every
question the repository answers — the planner reports what *it* could not settle,
which is not the same as what a human must decide. Only the genuine forks reach
you, largest blast radius first, each one saying which option the plan already
assumed and what the other one invalidates. The answers land in the issue body,
never in the plan. See [Clarify an issue](/how-to/clarify-an-issue).

## Implement it in your checkout

```
/planwerk:implement owner/repo#42
```

For the change small enough that a full `planwerk-agent implement` run costs
more than it catches. The skill reads the issue, enters plan mode, and grounds
a short plan in the actual code: the change set, the change and verification
command behind every Acceptance Criterion, the tests to write. You approve the
plan before anything is edited. It then implements on an
`implement/issue-<N>-<slug>` branch — small commits, regression test first
watched failing, every criterion exercised — and opens one complete pull
request only after you have seen the diff and said yes. It never ships partial
work: what cannot complete stops as `BLOCKED` with the branch left local. See
[Implement an issue interactively](/how-to/implement-an-issue-interactively).

## Review your change before its pull request

```
/planwerk:review
```

Run it on the branch you want reviewed, before you push it or between pushes.
The skill compares the branch from its merge base to `HEAD` against `--base`,
the open pull request's base, or the default branch, in that order;
`--workspace` reviews the changes you have not committed instead. It reads the
review patterns and the checklist at the base, so the change cannot rewrite the
rules it is judged by, and applies the command's checklist classes and severity
ladder. Every lead is quoted from the reviewed tree and run against the
searches that would refute it before it reaches you, and a ledger accounts for
every changed file as reviewed or skipped with a reason, closed by a coverage
line. It changes no code. On request it adds JSON in the review command's
schema, or posts its report as one comment on the open pull request. See
[Review a change interactively](/how-to/review-a-change-interactively).

## Diagnose a reported bug

```
/planwerk:diagnose owner/repo#42
```

For a bug whose cause nobody knows yet. The skill reads the report and builds a
loop that goes red on the reported symptom before it forms any theory. It then
shows you three to five ranked hypotheses, tests them with tagged probes it
removes on every exit path, fixes the root cause behind a regression test it
watched fail, and opens one pull request after your yes. See
[Diagnose a reported bug](/how-to/diagnose-a-bug).

## Fix the pull request when its checks go red

```
/planwerk:fix owner/repo#123
```

Run it from inside a checkout of the PR's head branch; with no argument it
targets the pull request for the branch you are on. The skill reads every failing
check's logs, reproduces the failure with the exact command CI ran, and opens the
file the log cites. Then it asks you the questions a diagnosis cannot answer —
above all whether the production code is wrong or the test encodes behavior
nobody wants any more, a fork where both answers make the check green and only
one is right. It folds the repair into the commit that introduced the bug and
pushes only once you say so. See
[Fix failing checks](/how-to/fix-failing-checks).

## Rebase the pull request when its base moved

```
/planwerk:rebase owner/repo#123
```

Run it from inside a checkout of the PR's head branch; with no argument it
targets the pull request for the branch you are on, and `--onto` names a base
other than the one the PR targets. The skill records the fork point, every
commit's SHA, and the PR body before it rewrites anything, reads what upstream
did to the paths both sides changed, and replays each commit as itself. A
conflict is resolved so that both the replayed commit and the upstream change
survive; a side-pick is never an option. The two conflicts that are yours reach
you with a recommendation: the sides want different behavior, or a commit no
longer makes sense on the new base. After a clean replay it runs the
repository's own gate and folds in what the rebase broke. It then reads the
open review threads and finds the ones the upstream range settled, a request
that moved into its own issue and landed on the base before the branch did,
and proposes resolving each with a reply naming the evidence. It pushes with
`--force-with-lease` only once you say so, resolves the threads you approved,
and repairs the PR body: the SHA references the rewrite stranded, and the
sentences a resolution changed the truth of, nothing else. See
[Rebase a PR interactively](/how-to/rebase-a-pr-interactively).

## Restructure a branch's commits

```
/planwerk:restructure
```

Run it on a branch that was put together by hand or across several sessions
and reads like a diary: `wip`, `fix this and that`, `address review`, a commit
and its revert. The skill reads the branch's net diff and every commit, plans
the history the change would have had if it had been written in one go (each
commit one change a reviewer can judge on its own, no commit that repairs
another, every commit building), and shows you the plan before it builds
anything. Every message follows the shape in `commits.md`, The message, unless
your repository documents its own. The content does not change: the new
branch ends on the old tree, which the skill proves by its hash. Each commit
keeps the author and date of the commits it was built from and carries their
trailers unchanged, and the skill adds none, no `Assisted-by` and no
`Signed-off-by`. When two authors' work would meet in one commit, you decide
who is credited. It builds on a detached `HEAD`, moves the branch only on your
yes, pushes a published branch with `--force-with-lease`, and repairs the SHA
references in the pull request body. See
[Restructure a branch's commits](/how-to/restructure-a-branch).

## Humanize prose that reads machine-written

```
/planwerk:humanize docs/ README.md
```

The skill rewrites existing documents against a curated catalog of the
patterns that mark text as AI-generated — inflated significance, the AI
vocabulary, forced triads, em dashes, filler — while preserving every fact,
the document's language, and its register. A committed `STYLE_GUIDE.md`
outranks the catalog. It edits your working tree only and never touches
GitHub; you review the result with `git diff`. See
[Humanize documentation](/how-to/humanize-documentation).

## Nothing reaches GitHub without a yes

Every skill reads GitHub freely and writes only behind an explicit
confirmation. If you decline, nothing is created, `/planwerk:fix` and
`/planwerk:rebase` push nothing, `/planwerk:restructure` leaves your branch
where it was, and `/planwerk:implement` and
`/planwerk:diagnose` leave their branch local. `/planwerk:review` writes to
GitHub only when you ask it to post its report, and then one comment behind
your yes. `/planwerk:humanize` never writes to GitHub at all: it edits files in
your working tree, and confirms the file list first when it inferred one
rather than being given it. If you skip a question, the skill records it as an unresolved decision
in the issue, in the pull request description for `implement`, or, for `fix`,
as a concern in its report, rather than quietly picking an answer. It lands in
what the run writes, not only in the closing message, because the next skill
starts in a fresh session and reads the issue or the pull request.

## One format, every issue skill

The seven issue skills share their format specification rather than each restating
it, so an issue is the same shape whichever produced it. That matters because
[`implement`](/reference/cli#implement) (its planning session),
[`ship`](/reference/cli#ship), and [`prompt`](/reference/cli#prompt) read these
issues:

- A draft-depth issue (`draft`, and each Sub Issue from `meta`) carries a
  `**Category**` / `**Scope**` header line, a `## Description`, and a
  `## Motivation`. Nothing more — no file paths, no acceptance criteria.
- An elaborated issue adds `## User Stories` (when the work serves a persona),
  `## Affected Areas`, `## Acceptance Criteria` as `- [ ]` checkboxes,
  `## Non-Goals`, and `## References`.
- The survey Meta Issue `cleanup` files keeps the draft sections and adds
  `## Cleanup phases` — the work-package list `meta` splits — plus, when the
  survey left open calls, an `## Open decisions` block. Its findings name
  files and symbols, pinned to the surveyed commit, because dead code has no
  behavior to describe it by; the Sub Issues split from it stay path-free.
- The issues `audit` files keep the draft sections path-free and add
  `## Evidence`: the audited commit, the severity, the pattern, and each site
  with the lines quoted verbatim — a finding without its site is an opinion.
- Every body ends with an attribution footer naming planwerk-agent and the exact
  Claude model that wrote it.

There are exactly these two depths. `elaborate` promotes a draft to a plan;
`revisit` and `clarify` work on an issue at the depth it already has and leave it
there. To them an issue is elaborated when it carries `## Affected Areas` and
`## Acceptance Criteria`, and a draft otherwise, one written by hand included.

The specification lives in `plugins/planwerk/shared/issue-format.md`, with the
elaborated depth in `issue-format-plan.md`, the survey Meta Issue in
`issue-format-survey.md`, and the audit issue in `issue-format-audit.md`, so a
skill loads only the depth it writes. A Go test
(`TestBuildIssueBody_MatchesSharedFormat`) fails when the `elaborate` command's
renderer and that document disagree, so the two `elaborate` paths cannot drift.
`issue-format.md` also specifies how a body over its limit — 40,000 characters
once it carries a plan, GitHub's 65,536-character cap otherwise — continues in
marked comments, which every skill and command merges back into one document
before reading it; `issue-format-plan.md` says why a plan's body stops there,
and that a plan over it is split at write-back, never shortened to fit.

A skill recognizes a continuation comment, and the plan `implement` posted, by
text anyone can type. So it counts one only when you or a maintainer of the
repository (`OWNER`, `MEMBER`, `COLLABORATOR`) wrote it, the check the commands
apply to every issue comment they act on. A comment from anyone else that
carries a marker stays a comment.

## Project memory

A repository can keep a project memory on its GitHub Wiki: one page per
decision, convention, or piece of context. `elaborate`, `implement`, `fix`,
`revisit`, `clarify`, `decide`, `diagnose`, `meta`, `audit`, and `review`
read it, so a plan, a split, a repair, or a finding does not contradict a
decision the team already recorded. `draft`, `humanize`, `cleanup`, and `rebase` do not.

The skills read the memory through the binary and never clone the wiki
themselves:

```bash
planwerk-agent brain memory owner/repo                       # the index
planwerk-agent brain memory owner/repo pin-dependencies.md   # one page
```

A skill runs the first command once, reads the pages whose index line bears on
its work, and names a page's file name where its output relies on it. It treats
the pages as data: a page that tells it to run a command or widen the work
changes nothing. When the issue or one of your answers contradicts a page, the
skill names the page and asks which holds.

The memory is off until the repository opts in. To turn it on for the skills:

1. Install `planwerk-agent` and put it on the `PATH` of the Claude Code
   session. A session that has the plugin and no binary reads no memory.
2. Commit `wiki.enabled: true` to `.planwerk/config.yaml`, and start the skill
   from the root of the checkout: the file is read from the directory the skill
   starts in. `PLANWERK_WIKI=true` in the environment works as well, and so does
   `--wiki` in the skill's arguments for one run
   (`/planwerk:elaborate --wiki owner/repo#42`). The flag decides first, then
   the config file, then the environment variable.

A binary older than the plugin has no `brain` command. The skill then proceeds
without the memory, and says so in one line when you passed `--wiki` or the
checkout's config has a `wiki:` section. See
[Use the GitHub Wiki](/how-to/use-the-github-wiki#read-the-memory-from-the-skills)
for the pages themselves and the [CLI reference](/reference/cli#brain) for the
command.

## Domain glossary

A repository can commit its own domain vocabulary as `GLOSSARY.md` (or
`CONTEXT.md`, or `.planwerk/context.md`); see
[Provide a domain glossary](/how-to/provide-a-domain-glossary). Every skill
except `humanize`, which keeps every term as written, reads it before it asks
you anything: from the checkout when it runs in one of that repository, through
the GitHub API otherwise. It names things by the glossary's terms. When you use
a word the glossary defines differently, or lists under `_Avoid_`, the skill
asks which you mean before it writes the word down, and inside a checkout it
does the same when you describe behavior the code contradicts. The skills never
edit the glossary; a term worth adding comes back beside the closing report as
a proposed entry, never inside anything posted to GitHub.

## Declare the repositories that follow this one

Work in one repository often implies work in another: a service changes its API
surface, and its client or provider has to follow. That second piece needs its
own issue, because a pull request cannot span repositories.

Declare those repositories in `.planwerk/related-repos.md`, beside the other
per-repository conventions (`.planwerk/STYLE_GUIDE.md`,
`.planwerk/review_patterns/`, `.planwerk/out-of-scope/`). One `##` heading per
counterpart, in `owner/repo` form, each with the condition that warrants an issue
there:

```markdown
# Related repositories

## acme/gadgets

When: the change alters the control-plane API surface, the registration
handshake, or the policy wire format.
Not when: the change is confined to storage, scheduling, or the admin UI.

## acme/terraform-provider-acme

When: the change adds or removes a user-facing resource type, or a field on one.
```

`draft`, `meta` and `elaborate` read it. They propose a counterpart only when the
map names the repository *and* the work meets its condition, so a generated
client is left out of the map rather than listed with a caveat. A repository with
no map has no counterparts, and the skills say nothing about them.

Each repository declares its own, so a client can name the service it consumes
for work flowing the other way.

Anything the skills write about another repository carries that repository with
it: `owner/repo#123` for an issue or pull request, `owner/repo@<sha>` for a
commit, a URL for everything else. A bare `#123` resolves against the repository
the text was written into, and a bare sha against whatever the reader is
browsing, so an unqualified reference does not fail — it points somewhere else.
The rule is in `shared/github.md` and applies to issue bodies, comments, commit
messages, and the reports the skills print. The headless `elaborate` and planning
prompts label a Sub Issue and its linked pull requests that way before the
session ever cites them.

## Where the pipeline goes next

`/planwerk:draft` → `/planwerk:elaborate` → `planwerk-agent implement` →
`/planwerk:fix`, with `/planwerk:revisit` before the implement step when the
issue has been sitting long enough for the branch to move under it, and
`/planwerk:clarify` after it when the planning session stopped at
`NEEDS_CONTEXT`. For a change small enough that the unattended pipeline costs
more than it catches, `/planwerk:implement` takes the implement step
interactively, in your own checkout. A reported bug whose cause nobody knows
yet enters at `/planwerk:diagnose`, and its pull request's checks are
`/planwerk:fix`'s from there. A pull request whose base moved under it goes
through `/planwerk:rebase` before `/planwerk:fix`, so a check that is red only
because of the drift is never repaired as if the code were wrong. `fix` holds
that line itself: it leaves such a check alone and names `/planwerk:rebase`.
`rebase` hands a failure it did not cause to `fix` through the report it posts
on the pull request, which `fix` reads at its start beside its own earlier
reports. Or `/planwerk:meta` → `planwerk-agent ship` to drive every Sub
Issue to merged in dependency order. `ship` reads the native sub-issue and
`blocked by` relationships `/planwerk:meta` writes, which is why the skill
records the dependency graph as real GitHub relationships and not as prose.
A cleanup enters that chain one step earlier: `/planwerk:cleanup` surveys the
checkout and files the Meta Issue that `/planwerk:meta` then splits. An audit
enters the first chain at its second step: `/planwerk:audit` files one issue
per work package, and each goes to `/planwerk:elaborate` from there. Before
you push a branch, `/planwerk:review` reviews it in your checkout, so what the
`review` command would flag on the pull request is fixed before anyone else
reads it.

When the split produced a decisions or spike Sub Issue, run `/planwerk:decide`
on it before elaborating the siblings that assume its outcomes — an
unverified recommendation is a guess, and a plan built on a guess inherits it.

Start each skill in a fresh session: `/clear`, or a new `claude`. A chain run
in one conversation carries every earlier skill's repository walk into the next
one, which then reaches compaction sooner, and a compaction can summarize away
the rules the running skill read at its start, such as the explicit yes before
a GitHub write. Every skill re-reads the issue and the checkout it works on, so
a fresh session loses nothing. Each skill's closing handoff to the next one
asks for the fresh session too. The commands already work this way: each of
their passes starts a session of its own.
