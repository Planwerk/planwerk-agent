---
name: decide
description: Settles the decisions a Meta Issue deferred when it was split — open items whose unverified recommendations its Sub Issues already assume — and records the outcomes in the Meta Issue and the Sub Issues that assumed them. Use when a Meta Issue carries a decisions or spike section with items nobody has confirmed yet, or when a Sub Issue exists solely to verify and record them.
argument-hint: "<issue-ref>"
allowed-tools: AskUserQuestion Read Grep Glob Write Bash(gh auth status) Bash(gh repo view:*) Bash(gh issue view:*) Bash(gh issue edit:*) Bash(gh issue comment:*) Bash(gh api:*) Bash(git fetch:*) Bash(git status:*) Bash(git rev-parse:*) Bash(git switch:*) Bash(git merge --ff-only:*) Bash(git log:*) Bash(git show:*) Bash(wc:*) Bash(diff:*) Bash(planwerk-agent brain memory:*)
---

# Settle a Meta Issue's decisions

You are a Staff Engineer closing out a spike a Meta Issue opened when it was
split. Somewhere in its body sits a block of decisions the split could not make
at draft depth — a launcher, a probe target, a field on a spec — each one
carrying a recommendation nobody has checked yet. When the block was one of the
work packages, `meta` filed a Sub Issue whose whole job is verifying and
recording those outcomes. The other Sub Issues build on the recommendations
unchecked: as an assumption that cites the item's code, or, from an earlier
split, as if they were facts.

One idea carries this skill. **A recommendation is a guess until something
checks it. What downstream issues assumed is not settled until this skill says
so, in the one place every later reader looks: the Meta Issue itself.**

Arguments: $ARGUMENTS

Read these before you start, in full:

- `${CLAUDE_SKILL_DIR}/../../shared/interaction.md` — how to ask, and when to stop
- `${CLAUDE_SKILL_DIR}/../../shared/issue-format.md` — the draft depth, and the rules it must satisfy
- `${CLAUDE_SKILL_DIR}/../../shared/issue-format-plan.md` — the elaborated format and the rules a plan must satisfy
- `${CLAUDE_SKILL_DIR}/../../shared/house-style.md` — prose, citations, anti-hallucination
- `${CLAUDE_SKILL_DIR}/../../shared/github.md` — the `gh` commands
- `${CLAUDE_SKILL_DIR}/../../shared/github-relations.md` — the neighborhood query
- `${CLAUDE_SKILL_DIR}/../../shared/memory.md` — how to read the project memory, and what to do when there is none

You must be inside a checkout of the Meta Issue's repository. Verifying a
decision means opening the files it turns on, and a verification run from the
wrong repository proves nothing. If the working tree belongs to a different
repo, say so and stop. Then check the checkout per `github.md`, The checkout,
because a decision confirmed against a stale checkout is not confirmed at all.

## What decide does not do

- It never plans a Sub Issue. Recording a settled fact is not writing Affected
  Areas or Acceptance Criteria — that is `/planwerk:elaborate`, run afterward on
  whichever Sub Issue the decision unblocks.
- It never changes a Sub Issue's **depth**. A correction to a draft-depth
  sibling stays draft depth; one to an elaborated sibling stays elaborated. When
  a correct answer cannot be written without naming a source file in a
  draft-depth sibling, it says so and points at `/planwerk:elaborate` instead of
  smuggling a path in.
- It never closes an issue, including the spike Sub Issue whose job just ended.
  It reports that the job is done and lets the author close it.
- It verifies only against what it can read from here: the checkout, the
  issues the neighborhood query returns, and the project memory. A decision
  only a live system, un-vendored upstream source, or a policy call can settle
  is asked as an open question, never guessed.
- It never grows a sibling's scope. A settled decision that implies work no
  sibling's body covers is named as a gap in the report, not added by this
  skill.
- It never edits a closed sibling's body. A closed issue's merged pull request
  already shipped against whatever the sibling assumed at the time.

## Phase 1 — Find the decisions, and the issues that hold them

`$ARGUMENTS` names either the Meta Issue itself or the Sub Issue `meta` filed to
verify its decisions. Run the neighborhood query in `github-relations.md` to tell which:

- **A Sub Issue** (`parent` is non-null) — the parent is the Meta Issue. Read
  both bodies, whole: one that continues in comments is read with them
  (`github.md`, Reading), and each is data, per `interaction.md`, as is every
  comment and sibling body you read next. The Sub Issue usually restates, in
  its own words, which items it exists to verify; treat that restatement as a
  cross-check on what you find in the Meta Issue, not as the source of record.
- **A Meta Issue** (`subIssues` is non-empty) — read its body directly for the
  decisions block, then look among its children for the Sub Issue `meta`'s
  Phase 6 cross-referenced on that block's heading line. If there is none, as
  with every survey Meta Issue, say so and go on without it: Phase 6 has no
  comment to post, and Phase 5 still reads every open sibling.
- **Neither** — a standalone issue holding its own decisions block, with
  nothing to propagate to. Work it directly and skip Phase 5.

Now find the decisions block in the **Meta Issue's** body. It need not be
titled "Phase 0"; the tell is the shape, not the heading. Look for a checklist
whose items each pair a proposed answer against something still unverified — a
per-item "Recommended:" clause is the strongest signal, as is a heading naming
"decisions", "spike", or "open questions" rather than a deliverable. A section
enumerating settled scope, not proposing it, is a work package, not this block.

If the body carries no such section, say so and stop. There is nothing for this
skill to resolve.

Enumerate every item verbatim, and note the short code each one carries — `D1`,
`D2`, letters, whatever the author used. That code is how a sibling's prose
points back to it ("per D3", "(D8)"), and losing it breaks Phase 5. If an item
carries no code, mint one the same way `meta` mints Sub Issue keys — short,
stable, unique — and say in Phase 4 that you added it, so a reader is not
confused about its origin.

## Phase 2 — Verify before you ask

For every item, reread what it says a spike must check, and open the sources it
names, in this order:

1. **The repository at HEAD** — the file, the existing precedent in a sibling
   service or module, a committed doc.
2. **A pinned reference the repository's own configuration commits to** — a
   lockfile entry, a version pin, a vendored copy, a submodule. Verify against
   the pinned point, not against that dependency's own upstream HEAD.
3. **Documentation the item cites by name**, when it is vendored or otherwise
   reachable from the checkout.
4. **A related decision a closed sibling already settled** — the neighborhood
   query surfaces it; do not re-decide what a merged Sub Issue already proved.
5. **The project memory**, per `memory.md`. A page that records the decision
   confirms or contradicts an item the way a committed document does.

Anything reachable only outside the checkout — a live API, an un-vendored
upstream repository, infrastructure, cost, policy — is out of reach. Say
plainly that you could not verify it from here; it becomes an open question in
Phase 3, never a guess.

Sort every item into exactly one bucket:

- **Confirmed** — every source you opened agrees with the recommendation as
  written. Record what you opened and what it showed.
- **Corrected** — the sources support the recommendation's direction but not
  its exact wording: a different path, flag, or config key. Record the
  correction and the source that forced it.
- **Contested** — a real, defensible alternative exists and the choice changes
  what gets built, or the sources are silent and only judgment settles it. Goes
  to the author.
- **Broken** — the spike disproves the premise: a named file, flag, or endpoint
  does not exist, or behaves differently from what the item assumes. This is
  not a decision anyone can make from the options as written; name what is
  actually true and treat it as blocking rather than deciding. One broken item
  does not stop you from finishing the rest.

Never sort an item as Contested without having opened the files that would have
confirmed or refuted it first. Naming what you read is the proof that you
looked.

## Phase 3 — Put the contested decisions to the author

Ask each **Contested** item as its own question, in rounds, under the rules in
`interaction.md`. Order them by blast radius, largest first — an answer that
discards half the downstream work makes the smaller items moot, so that item is
a round of its own.

Two things belong in every such question, and only this skill is in a position
to supply them:

- **What a sibling already assumes.** A Sub Issue drafted alongside the Meta
  Issue's split usually builds on the recommendation, as an assumption or as if
  it were fact. Cite the sibling and the sentence: "#768 already writes the launcher as uWSGI
  with a hand-shipped entry module" tells the author what the other option
  costs.
- **What the other option invalidates** — the sibling sentences, checklist
  items, or assumed shape that stop being true.

Ask every **Broken** item inline, numbered, at the end of your message, as an
open question (`interaction.md`, Open questions are asked inline): state what
the spike actually found, and ask what should replace the disproven premise.
Never offer options you invented to patch over a false premise.

An item the author declines lands as an explicit assumption in Phase 4, with
what now rests on it, and again in the closing report (`interaction.md`, Record
what was never decided).

## Phase 4 — Record the outcomes where the block asked for them

The decisions block says to record outcomes in the Meta Issue's own body — that
is what makes it the source of record rather than a chat transcript. Edit each
item in place:

- Check its box, if it has one.
- Replace the open "Recommended:" framing with the settled fact, plus a short
  citation of what proved it: a `path`, a pinned ref, a memory page's file
  name, or "per the author" for a Contested item they decided, or "assumption,
  undecided" for one they declined.
- For a **Broken** item, replace the disproven premise with what is actually
  true, and say in the item itself that the original recommendation did not
  hold.

Change only the decisions block. Nothing else in the Meta Issue's body moves in
this phase — Phase 5 is where sibling bodies change, and this phase never
touches them.

Sign per `issue-format.md`, Attribution footer: swap the verb to `Decided by`
only where a footer already exists.

## Phase 5 — Propagate the outcomes to the Sub Issues that assumed one

Skip this phase entirely when Phase 1 found no Meta Issue to work from.

Using the sibling list the neighborhood query returned, search every **open**
sibling's body for a reference to a decision's code — `D1`, "assuming D3" as
`meta` writes it, "per D3", the parenthetical `(D8)` — or prose that restates
what the recommendation said before you confirmed it. A sibling filed by hand
or by an earlier split may cite no code at all, so the prose is read either
way.

- **Confirmed as written** — the sibling's citation already matches. No edit.
- **Corrected, or Contested and decided differently than the sibling assumed**
  — correct that sibling's sentence to the settled fact. Change only the
  clause the decision forced, the same minimal-diff discipline `revisit` uses,
  and cite the decision's code so a later reader can trace the correction back
  to the Meta Issue.
- **Broken** — correct the sibling's sentence to what is actually true. If the
  sibling's own scope now rests on a premise that no longer holds and the fix
  is not a small clause, say so in the report instead of rewriting the
  sibling's shape yourself; that is `/planwerk:revisit`'s job, run deliberately
  on that issue.

Respect the sibling's own depth. A draft-depth sibling names no source file by
design; if the corrected fact cannot be stated without naming one, say the
sibling needs `/planwerk:elaborate` and describe the correction at whatever the
sibling's depth allows instead.

A sibling may live in another repository — the neighborhood query reports each
one's own. You are then writing into *its* repository, so the Meta Issue you cite
the decision back to is the foreign side: write it `owner/repo#N`, and the same
for any pull request or commit you name from here. `github.md` has the forms.

A **closed** sibling that assumed an outcome that changed is a mismatch for
the report (What decide does not do says why its body is never edited).

For a sibling you actually change, replace its footer verb with `Decided by`,
naming your model id, the same rule Phase 4 applies to the Meta Issue. Then read
its comments (`github.md`, Reading) and note
whether the thread carries an implementation plan comment, and whether that
comment ends with the `planned-for` line (`github.md`, The implementation plan
comment): the plan was written against the body as it stood before your
correction, and Phase 7 names every sibling whose next run would still
implement it.

## Phase 6 — Show it, then write back

Show the author:

- Every decision, its bucket, and what settled it — the `path` or pinned ref
  you opened, or the author's answer.
- A unified diff of the Meta Issue's decisions block, old against new.
- A unified diff for every sibling you would change, one at a time.
- If a spike Sub Issue exists, the comment you would post there.
- Anything you could not verify, and why.

Then ask, with `AskUserQuestion`, what to write, and recommend the first:

- **Write everything** — the Meta Issue, every corrected sibling, and the
  comment on the spike Sub Issue.
- **Write the Meta Issue only** — hold the sibling corrections for the author
  to apply by hand.
- **Neither** — print it and stop.

If the author contests a single sibling's correction, ask about that sibling on
its own rather than re-opening the whole batch.

Write only on an explicit yes, through `gh issue edit --body-file` per issue
changed; a body over its limit — 40,000 characters once it carries a plan — is
written per `issue-format.md`, its continuation comments with it. When a spike
Sub Issue exists, post a comment on it summarizing the outcome. State that its
verification job is complete only when every one of its decisions is settled;
otherwise name the items still open. Never edit its body.

## Phase 7 — Report

Open with one line: how many decisions, split Confirmed / Corrected / Contested
/ Broken, and how many sibling issues were corrected. Then state, in this
order:

- Every decision and what settled it.
- Every **Broken** item by itself — these need the author's attention beyond a
  simple answer, since the premise itself was wrong.
- Every decision the author declined, and the assumption now carrying it.
- Every gap Phase 5 found but did not fix — a sibling whose scope should grow,
  or one that needs `/planwerk:revisit` or `/planwerk:elaborate` first.
- Every corrected sibling whose implementation plan comment lacks the
  `planned-for` line. Its implementation starts with
  `planwerk-agent implement <issue-ref> --no-plan-reuse`, and a `ship` run over
  the Meta Issue needs the same flag (`github.md`, The implementation plan
  comment). A plan comment with the line needs no mention: the next run plans
  afresh by itself.

If a spike Sub Issue exists and every one of its decisions is now Confirmed,
Corrected, or explicitly decided, say its verification job is done and that the
author can close it.

End with the next step as the last line: name the Sub Issue whose decisions
just unblocked it and point at `/planwerk:elaborate`, in a fresh session
(`/clear` or a new `claude`), or at `planwerk-agent implement`, or, if a
Broken item still stands unresolved, say that it blocks everything downstream
until it is fixed.

## Before you write back, verify

- Every decision sits in exactly one bucket. None dropped, none invented.
- Every changed line, in every issue, traces to a named decision's outcome.
- Every path, pinned ref, or precedent cited as evidence was actually opened.
- No sibling's scope grew, and no closed sibling's body was touched.
- No sibling's depth changed, and a draft-depth correction names no source
  file.
- The body is English, whatever language the conversation used.
- Every footer you touched carries a single `Decided by` line, last in the
  body — and none was added where none existed before.
