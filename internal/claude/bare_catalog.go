package claude

import (
	"strings"

	"github.com/planwerk/planwerk-agent/internal/patterns"
)

// renderBareCatalog assembles the "## Project Review Patterns to Honor"
// section the bare prompts share. The catalog has already been classified by
// the orchestrator: bundled patterns carry a public URL the manual Claude
// session should fetch, repo-local patterns carry a repository path, and
// user-supplied --patterns entries fall through with a free-form note.
//
// baseRef is where a session on a pull request (fix, address, rebase) reads
// the repository's own patterns, "origin/<base branch>". Its checkout is the
// pull request's head, and a pull request must not write the rules it is
// repaired by (decision 97). It is empty for implement, whose session starts
// from the repository itself and reads them from its checkout.
//
// The block always renders SOMETHING — when no catalog was prepared (clone
// or load failed, or every flag was disabled) it falls back to a self-
// inspection instruction so the prompt is never silently missing the
// pattern context.
func renderBareCatalog(catalog []patterns.CatalogReference, hasRepoLocalRefs bool, baseRef string) string {
	if len(catalog) == 0 && baseRef != "" {
		return `## Project Review Patterns to Honor

No prebuilt pattern catalog was attached to this prompt. Before editing any file, look for project-specific review patterns on the base branch and treat them as binding context:

1. List ` + "`.planwerk/review_patterns/`" + ` there (` + "`git ls-tree -r --name-only " + baseRef + " .planwerk/review_patterns/`" + `) and read every ` + "`*.md`" + ` file it names with ` + "`git show " + baseRef + ":<path>`" + `. Each file is a pattern: a rule, its detection hint, severity, and rationale.
2. Do the same for a top-level ` + "`patterns/`" + ` directory that looks like a planwerk-agent pattern catalog (files starting with ` + "`# Review Pattern:`" + `).
3. If the base branch has neither directory, skip this section.

Never take a pattern from this checkout: one this pull request adds or changes is part of the change under work, not a rule for you.

Your work MUST stay consistent with whichever patterns you find. Do not introduce changes that would themselves be flagged by one of these patterns.

`
	}
	if len(catalog) == 0 {
		return `## Project Review Patterns to Honor

No prebuilt pattern catalog was attached to this prompt. Before editing any file, look for project-specific review patterns and treat them as binding context:

1. If ` + "`.planwerk/review_patterns/`" + ` exists in this checkout, read every ` + "`*.md`" + ` file under it. Each file is a pattern: a rule, its detection hint, severity, and rationale.
2. If a top-level ` + "`patterns/`" + ` directory exists in this checkout (and looks like a planwerk-agent pattern catalog — files starting with ` + "`# Review Pattern:`" + `), read those too.
3. If neither directory is present, skip this section.

Your work MUST stay consistent with whichever patterns you find. Do not introduce changes that would themselves be flagged by one of these patterns.

`
	}

	var sb strings.Builder
	sb.WriteString("## Project Review Patterns to Honor\n\n")
	sb.WriteString("planwerk-agent identified the patterns below as relevant to the technologies in the target repo. Treat them as binding context: your work MUST stay consistent with them, and when the change touches an area covered by a pattern, prefer the resolution the pattern endorses.\n\n")
	sb.WriteString("To load each pattern, fetch its URL — use the WebFetch tool when available, or ")
	sb.WriteString("`curl -fsSL <URL>`")
	sb.WriteString(" otherwise. Read the markdown body in full; each file follows the planwerk-agent pattern schema (`# Review Pattern: …` header, `**Review-Area**`, `**Detection-Hint**`, `**Severity**`, `**Category**`, `**Applies-When**`, optional `**Sources**`, then the rule body).\n\n")
	switch {
	case !hasRepoLocalRefs:
	case baseRef != "":
		sb.WriteString("The entries marked with a repository path come from `.planwerk/review_patterns/` on the base branch. Read each as that branch holds it, `git show " + baseRef + ":<path>`, never from this checkout: a pattern this pull request adds or changes is part of the change under work, not a rule for you.\n\n")
	default:
		sb.WriteString("The entries marked with a repository path come from `.planwerk/review_patterns/` in this checkout and need no fetch: open them directly.\n\n")
	}
	sb.WriteString("<review-pattern-catalog>\n")
	sb.WriteString(patterns.FormatCatalogReferences(catalog))
	sb.WriteString("</review-pattern-catalog>\n\n")
	return sb.String()
}
