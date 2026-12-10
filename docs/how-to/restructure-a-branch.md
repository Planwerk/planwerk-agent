# Restructure a branch's commits

Turn a branch that was put together by hand or across several sessions into
the history it would have had if the change had been written in one go: few
commits, each one self-contained change, each message in the house style. The
content stays byte for byte, and every commit keeps the trailers and the
author of the commits it was built from; where two authors' work meets, you
decide who is credited.

```
/planwerk:restructure
/planwerk:restructure --base develop
/planwerk:restructure the export endpoint for issue #42
```

Run it from inside a checkout, on the branch you want restructured, with a
clean working tree. The base is the open pull request's base, the default
branch when there is no pull request, or the ref `--base` names. Any other
text is your word on what the change is for, which the skill reads beside the
commit messages and the pull request.

## Restructuring changes how the change is told, never what it is

A branch that grew under review reads like a diary: `wip`, `fix tests`,
`fix this and that`, `address review`, a commit and its revert. A reviewer has
to replay the whole diary to see the change, and `git bisect` lands on commits
that never built. The skill rewrites that history and holds itself to three
invariants:

- **The content does not change.** The new branch ends on exactly the tree the
  old one ended on, and the skill proves it by comparing the two tree hashes
  before it asks you to move the branch. A debug print or a stray file it
  notices is named in the report and stays: removing it is a commit of its
  own.
- **The base does not move.** The new history starts at the merge base the old
  one had. To bring the branch up to date, run
  [`/planwerk:rebase`](/how-to/rebase-a-pr-interactively) afterwards, when
  there are fewer commits to replay.
- **Who made the change does not change.** Each new commit keeps the author
  and the author date of the commits it was built from (see Trailers and
  authors for two authors meeting in one commit), and carries their trailers
  as they stood. The skill adds no trailer of its own: no
  `Assisted-by` naming the model that restructured the branch, and no
  `Signed-off-by` for whoever ran it.

## What the new history looks like

The skill reads the branch's net diff first, since that is what the new
history must add up to, and then each commit and its message, to learn which
commits complete, repair, or undo which. It plans the new commits against one
bar:

- Each commit is one change a reviewer can judge on its own.
- No commit repairs, finishes, or reverts an earlier one. What a `fix`,
  `typo`, `lint`, `address review`, or `wip` commit did lands in the commit
  whose change it completes, and a change the branch made and undid again
  lands nowhere.
- Tests and documentation go into the commit whose change they cover.
- What the others build on comes first, then the change, then what stands
  apart, such as a version bump.
- Every commit builds and fails no test that passes at the old tip, so
  `git bisect` can stop on any of them.
- As few commits as the story needs. A branch that is one change becomes one
  commit.

## The messages

Every message follows the shape in `plugins/planwerk/shared/commits.md`, The
message, which `/planwerk:implement` writes too: an imperative subject of 72
characters or fewer, a body wrapped at 72 columns that says first what was
wrong or missing and then what the change does, with bullets for a change in
several parts. A commit-message rule your repository documents in its
`CONTRIBUTING.md`, `AGENTS.md`, or `CLAUDE.md` wins, and so does a convention
such as a `component:` prefix that the base branch's recent subjects follow
throughout.

A restructured message describes the commit as it now stands, never the
history it replaces. What the commit does comes from its diff, and why comes
from what someone wrote down: the old messages, the pull request, the linked
issue, your words. A claim no diff and no source backs stays out. Issue
references such as `Closes #12`, measurements, and links in the old messages
move to the commit they belong to.

## Trailers and authors

A new commit built from one old commit carries that commit's trailer block
unchanged. One built from several carries every line of their blocks, a
duplicate kept once, grouped by key in the order the keys first appear:

```
Assisted-by: Claude:claude-opus-5-5
Assisted-by: Claude:claude-sonnet-5-5
Signed-off-by: Alice Doe <alice@example.org>
```

A `Co-authored-by` line an old commit carries is carried too. The commits are
made with `--author` and `--date` and without `-s`, so you become the
committer, as with any rebase, and nothing else. A Go test
(`TestRestructureCarriesTrailersAndAuthors`) fails if the skill's commit line
ever gains `-s` or `--trailer`.

When the commits that would form one new commit have different authors, one
of them would be credited with the other's work. That is your call: keep the
authors apart in separate commits, or credit the author of the larger part
and let the other's trailers ride along. The skill recommends the second only
when the smaller part is a typo, a lint repair, or a review nit. If you skip
the question, the authors stay apart.

## What it asks you

- **The authors**, as above, when two of them meet in one commit.
- **The plan**: the new commits in order, each with its subject, author,
  sources, and paths, before anything is built. You approve it or say what to
  change.
- **The gate's cost**: when the repository's full build and test run takes
  longer than a few minutes, whether to run it at every commit or the build
  alone at every commit but the last, whose tree is the old tip's.
- **Whether the branch moves**, after you have seen the result.

## How it lands

The skill builds the new history on a detached `HEAD` at the merge base, so
your branch stays where it was until you say yes. Before it asks, you see
every new commit with its author, date, sources, and full message, the two
equal tree hashes, the gate's result at each commit, and, with an open pull
request, its body as a diff.

You choose between three outcomes:

- **Move the branch and push it.** The branch moves with
  `git update-ref` guarded by the old tip, so a commit that landed on it in the
  meantime makes the move fail instead of disappearing. A published branch is
  pushed with `--force-with-lease` naming the tip the skill read, never plain
  `--force`, and you see the push command written out before you answer. The
  push goes to the pull request's head branch or the branch's upstream, and
  never to the base: a branch whose upstream is the base, as after
  `git switch -c <branch> origin/main`, counts as unpublished. When the pull request has reviews, the skill says what the
  rewrite costs: reviewers lose GitHub's view of the changes since their last
  review, and comments on replaced commits show as outdated.
- **Move the branch, push nothing.**
- **Leave the branch as it was.** The report names the restructured tip, which
  only the `HEAD` reflog then holds, by default for 30 days;
  `git branch <name> <new tip>` keeps it, and
  `git update-ref refs/heads/<branch> <new tip> <old tip>` adopts it.

After a push, the skill reads the body again and repairs it (when someone
edited it meanwhile, it shows you the new edits first): SHA references to old
commits point to the new commit that absorbed them, and a list that walks the
old commits is rewritten to walk the new ones. A reference to an old commit
that went into several new commits, or into none, stays and is named in the
report. Nothing else in the body changes.

## The report

The skill emits a `## Restructure Report`: the commit count and tip before and
after, the tree hash that proves the content unchanged, every new commit with
its author, sources, and trailer count, the commits that cancelled out, the
gate per commit, what reached the remote and the pull request, and what it
noticed but left alone, closing with:

```
STATUS: <DONE | DONE_WITH_CONCERNS | BLOCKED | NEEDS_CONTEXT>
```

`BLOCKED` means no history could be built that clears the bar, for example a
pre-commit hook that rejects the content in its final form, and the branch is
exactly as it was.

## Next steps

- [Review a change interactively](/how-to/review-a-change-interactively)
  before the branch's pull request opens.
- [Rebase a PR interactively](/how-to/rebase-a-pr-interactively) when the
  branch is behind its base.
- [Fix failing checks](/how-to/fix-failing-checks) when the checks were
  already red before the restructure: the tree is unchanged, so they report
  what they reported before.
