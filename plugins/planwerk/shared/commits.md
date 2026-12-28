# Commits

Rules for every commit a planwerk skill creates, its message and its trailers,
for every push that publishes one, and for the checks and the red test that
justify a fix. Folding a change into the commit that caused it — and
publishing that fold — is in `commits-fold.md`, for the skills that repair
existing work.

## The message

A commit message tells a reader of `git log`, who has the diff and nothing
else, what the commit changes and why. Write it in English, under the prose
rules of `house-style.md`.

- The subject is one line of 72 characters or fewer, in the imperative mood
  ("Add", "Tell the sessions", "Record"), naming what is different once the
  commit lands. It carries no trailing period, no type prefix such as `feat:`,
  and no ticket number.
- The body follows after a blank line, wrapped at 72 columns. It opens with
  what was wrong, missing, or impossible before the change, then says what the
  change does, naming the commands, flags, symbols, and files a reader would
  search for. A change with several parts lists them as `- ` bullets. A change
  its subject fully describes needs no body.
- The message describes the change as it stands in the diff, never how the
  work went: no "after review", "now really", "WIP", or "as discussed". What
  it says the commit does, the diff shows.
- A commit-message rule the repository documents, in the files the Trailers
  section names, wins over this section. So does a convention the base
  branch's recent subjects follow throughout, such as a `component:` prefix.
- A skill that says what the body of its own commits holds adds that to this
  section, and wins where the two differ: `/planwerk:diagnose` records the
  hypotheses it refuted and the loop command.

## Trailers

Every commit you create must end with exactly these two trailers, in this order
(a `git commit --fixup` commit is exempt: the autosquash discards its message;
so is a commit `/planwerk:restructure` builds from a branch's existing commits,
as the last paragraph of this section says):

```
Assisted-by: Claude
Signed-off-by: <committer name> <committer email>
```

- Pass `-s` to `git commit` so git appends the `Signed-off-by` line from the
  committer identity. It must be the very last line of the message.
- Name yourself in an `Assisted-by` trailer. Append your exact model id when your
  runtime provides it (`Assisted-by: Claude:claude-opus-5-6`); otherwise emit
  `Assisted-by: Claude` alone — never guess the id. Drop any bracketed suffix
  such as `[1m]`: it names a context window, not the model. Pass the trailer as
  the final `-m` paragraph, not via `--trailer`: git places `--trailer` values
  *after* the sign-off, which breaks the order.
- Where the repository forbids attributing commits to an AI, its rule wins:
  every commit ends with the `Signed-off-by` line alone, and no line of the
  message names Claude or a model. Read `AGENTS.md`, `CLAUDE.md`,
  `.claude/CLAUDE.md`, and `CONTRIBUTING.md` (at the root, under `.github/`, and
  under `docs/`) as the base branch has them before your first commit. The
  attribution footer on what you post to GitHub still names the model.
- Never add a `Co-authored-by` trailer — not for Claude, not for planwerk-agent,
  not for anyone. The harness proposes one by default; this project records
  assistance in `Assisted-by` instead, or not at all where the repository
  forbids it.
- Never pass `--no-verify` or `--no-gpg-sign`. A pre-commit hook that rejects
  your commit has found something; it is not an obstacle to route around.

A commit `/planwerk:restructure` builds from a branch's existing commits
carries the trailers of those commits unchanged and adds none of its own: no
`-s`, no `Assisted-by`. The rules above on which trailers a commit carries, the
repository's ban on AI attribution included, do not apply to it. The rule on
hooks and signing does.

## What never makes a check green

A check that goes green because the check was silenced hides the cause and
costs the next person a bisect. None of these is a fix, in a repair or in a
fresh change: `t.Skip`, `pytest.skip`, `xit`, or `xdescribe` added to bypass a
test; `//nolint`, `# noqa`, `# type: ignore`, `@ts-ignore`, or
`@SuppressWarnings` added to silence a finding, unless the same suppression is
already idiomatic in that file; widening a type to `any`,
`interface{}`, `unknown`, or `Any` to silence a type-checker; deleting a test
case or relaxing an assertion, except for a test of behavior the change
deliberately changed or removed, with the line of the issue, the pull request,
or the author's answer that says so; pinning a dependency backwards to dodge a
security finding; adding a retry, a sleep, or a longer timeout to a test, or
re-running the job, to turn a result green; `--no-verify` on a commit.

## A red you forced counts once a diff shows the edit

A test that fails before a fix proves the fix only when it failed for the
reason you think. When you force that red by editing code or a fixture
(reverting the fix, planting the bug, breaking an input), save a copy of the
file just before the edit, `diff` the edited file against it, and find your
change in the output before you trust the red. `git diff -- <file>` serves as
that copy only when the state before the edit is the committed one, which a
reverted, uncommitted fix is not. An edit
can report success and change nothing: a `sed` address that never matched, a
write into the wrong copy of a file, a build output that gets regenerated. A
`grep` for the new text proves presence, not change, since the text may have
been there already.

## References in a commit message

A commit message resolves its references against the repository the commit lands
in. Anything from another repository is written out in full — `owner/repo#123`
for an issue or pull request, `owner/repo@<sha>` for a commit, a URL for
everything else. The same holds for a closing keyword: `Closes owner/repo#123`
links and closes across repositories, while `Closes #123` closes whatever issue
carries that number here.
