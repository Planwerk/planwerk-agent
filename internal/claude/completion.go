package claude

import (
	"fmt"
	"log/slog"
	"strings"

	"github.com/planwerk/planwerk-agent/internal/patterns"
	"github.com/planwerk/planwerk-agent/internal/report"
)

// maxCompletionNudges bounds the follow-up turns runWithCompletionNudge spends
// on a session that ended without its terminal report. Two attempts cover the
// dominant failure — a session whose last turn ended on a summary instead of
// the report needs one resumed turn to finish the verification and emit it,
// and occasionally a second when that turn is itself interrupted — while
// keeping a session that structurally refuses to report from looping
// (decision 163).
const maxCompletionNudges = 2

// Status vocabularies rendered into the completion nudge, matching each
// session's report contract. Only the implement report knows PARTIAL (a
// genuinely interrupted multi-package implementation); every other mutating
// session escalates with BLOCKED / NEEDS_CONTEXT.
const (
	reportStatusChoices          = report.StatusDone + " | " + report.StatusDoneWithConcerns + " | " + report.StatusBlocked + " | " + report.StatusNeedsContext
	implementReportStatusChoices = report.StatusDone + " | " + report.StatusDoneWithConcerns + " | " + report.StatusPartial + " | " + report.StatusBlocked + " | " + report.StatusNeedsContext
)

// terminalReportComplete returns the completion gate for a session whose
// contract is a terminal report: the output must carry the session's report
// heading AND a terminal STATUS line (report.TerminalStatus). A session that
// yielded mid-work — "waiting for the tests to finish", a bare summary —
// fails the gate, which is exactly the shape the completion nudge repairs.
func terminalReportComplete(heading string) func(string) bool {
	return func(out string) bool {
		return strings.Contains(out, heading) && report.TerminalStatus(out) != ""
	}
}

// completionNudgePrompt is the follow-up turn sent to a resumed session that
// ended without its terminal report. The session keeps its full context, so
// the prompt does not restate the task; it names the one thing the previous
// turn got wrong (no report) and demands the report as the turn's final
// output, with an early stop only for a condition the session's own prompt
// names. It says nothing about killed
// background commands: since Claude Code 2.1.292 the process exits only once
// every backgrounded command has exited or been stopped by the CLI's
// background time limit, and the session is woken either way, so none died
// unseen with the turn the nudge follows (decision 163). The escalation it
// accepts is one the session's own prompt names: the implement prompt makes
// the circuit breakers the only route to PARTIAL and its rationalizations
// table rebuts "too much remains for this turn", so the nudge must not name
// remaining work as a route of its own. The
// report's Next line follows the STATUS line (reportShapeBlock), so the nudge
// asks for the status line, not for the last line.
func completionNudgePrompt(heading, statuses string) string {
	return fmt.Sprintf(`Your previous turn ended WITHOUT the mandatory terminal report: planwerk-agent did not find both the %q heading and a terminal STATUS line, so it treats the session as unfinished and stops the run unless this turn completes it.

Do this now, in this turn:

1. Re-check the state of your work (git status, git log): confirm what is committed and what is not.
2. Re-run, in the FOREGROUND, any verification whose result you have not seen in this session, and wait for it to finish. If a command genuinely outlives the Bash tool's foreground time limit, run it in the background and poll its output from within this same turn until it exits — NEVER end the turn to "wait" for it.
3. Commit any finished but uncommitted work.
4. Finish the work your first message asked for, then end the turn with the complete report: it carries the %q heading and its Status section's terminal "STATUS: <%s>" line. Stop early only for a condition your first message names, with the status it names for it; a turn without the report is not accepted.

Output the report as the last thing in this turn, with nothing after it.`, heading, heading, statuses)
}

// runWithCompletionNudge runs a session whose contract is a terminal report
// (heading + STATUS line) and, when the session ends without one, resumes the
// very same session — full context intact — with a completion nudge, up to
// maxCompletionNudges times. The session's id is pinned upfront via
// --session-id so the follow-up turn can find it with --resume.
//
// --resume needs the transcript Claude Code saved, so a spec whose transcript
// is not saved (persistsSession) runs once and its output goes back to the
// caller's gate unnudged. Every caller passes a spec built on autoSpec, which
// is always saved; the check keeps a read-only spec handed here from failing
// on its resume instead (decision 161).
//
// The nudge only repairs the yielded-mid-work shape (prose without a report);
// a genuine run error — a hit rate limit, an exhausted turn budget — is
// returned unchanged, since a follow-up turn cannot fix an API failure. A
// nudge turn that itself errors returns the previous incomplete output with a
// nil error: the caller's own report gate decides what an incomplete output
// means (the implement orchestrator persists it as resumable progress), which
// beats discarding the session's account behind an error. When the nudges are
// exhausted the last output is likewise returned for the caller's gate.
func (c *Client) runWithCompletionNudge(spec runSpec, prompt, heading, statuses string) (string, string, error) {
	complete := terminalReportComplete(heading)
	spec.sessionID = newSessionID()
	out, model, err := c.runSession(spec, prompt)
	if err != nil || complete(out) || spec.sessionID == "" || !c.persistsSession(spec) {
		return out, model, err
	}
	nudge := completionNudgePrompt(heading, statuses)
	for attempt := 1; attempt <= maxCompletionNudges; attempt++ {
		slog.Warn("session ended without its terminal report; resuming it with a completion nudge",
			"label", spec.label, "attempt", attempt, "heading", heading)
		resumed := spec
		resumed.resume = true
		nudgedOut, nudgedModel, nudgeErr := c.runSession(resumed, nudge)
		if nudgeErr != nil {
			slog.Warn("completion nudge failed; returning the incomplete output", "label", spec.label, "err", nudgeErr)
			return out, model, nil
		}
		out = nudgedOut
		if nudgedModel != "" {
			model = nudgedModel
		}
		if complete(out) {
			return out, model, nil
		}
	}
	slog.Warn("session still has no terminal report after the completion nudges; returning its last output",
		"label", spec.label, "nudges", maxCompletionNudges)
	return out, model, nil
}

// runClaudeAutoReport is runClaudeAuto for a mutating session whose contract
// is a terminal report: same auto permission mode and main model, plus the
// completion nudge that resumes the session when it ends without the report.
// The simplify-apply, review-apply, rebase-apply, and finalize sessions run
// through it; the implement session builds its own spec (model override,
// --agents) and the fix session its own (autoMemorySpec), and both call
// runWithCompletionNudge directly. Sessions without a heading + STATUS
// contract run without the nudge: address returns schema-validated JSON with
// its own repair recovery, and the rebase conflict session returns free-form
// text.
// cat is the pattern catalog whose directory the session may read
// (--add-dir), noCatalog for a session without one.
func (c *Client) runClaudeAutoReport(dir, prompt, label, heading, statuses string, cat patterns.Catalog) (string, string, error) {
	return c.runWithCompletionNudge(c.autoSpec(dir, label, cat), prompt, heading, statuses)
}
