package claude

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/planwerk/planwerk-agent/internal/gapanalysis"
	"github.com/planwerk/planwerk-agent/internal/planwerk"
)

// GapAnalysis compares completed Planwerk feature files against the cloned
// repo and emits a structured Result with one bucket per feature.
//
// It runs two Claude calls:
//  1. Analyze the spec vs. the code and produce a free-form gap report.
//  2. Structure that report into JSON matching gapanalysis.Result.
func (c *Client) GapAnalysis(dir string, ctx gapanalysis.AnalysisContext) (*gapanalysis.Result, error) {
	rawAnalysis, model, err := c.runClaude(dir, buildGapAnalysisPrompt(ctx), "gap-analysis", ctx.Catalog)
	if err != nil {
		return nil, fmt.Errorf("running gap analysis: %w", err)
	}

	result, err := c.structureGapResult(rawAnalysis, ctx)
	if err != nil {
		return nil, fmt.Errorf("structuring gap-analysis output: %w", err)
	}
	result.Model = model
	return result, nil
}

// buildGapAnalysisPrompt is the prompt that asks Claude to compare the spec
// to the code. It mirrors the audit prompt's persona and verification rules
// so the output style stays consistent across commands.
func buildGapAnalysisPrompt(ctx gapanalysis.AnalysisContext) string {
	var sb strings.Builder

	sb.WriteString(`You are a Staff Engineer performing a gap analysis between a project's Planwerk feature specifications and the actual repository state. Apply these thinking patterns:
- "Trust nothing without grep" — verify every claim against the real code
- "Spec said done, code says what?" — your job is to surface discrepancies
- "Where are the tests?" — a feature without tests is partially done
- "If a behavior is missing from the docs, users won't find it" — completeness includes documentation

`)

	if ctx.RepoName != "" {
		fmt.Fprintf(&sb, "Repository: %s\n\n", ctx.RepoName)
	}

	sb.WriteString(patternContextBlock("## Review Patterns (context, not the focus)",
		"These are the project's review patterns. Use them as a sanity lens, but the PRIMARY input is the feature specs below. A gap is a spec-vs-code discrepancy, not a generic pattern violation.",
		ctx.Catalog, ctx.Patterns, ctx.MaxPatterns))

	// Spec injection — every feature is included verbatim. Each block carries
	// the feature_id, the feature_file basename (the JSON file under
	// .planwerk/completed/) and the rendered Planwerk prompt block. The
	// model emits gaps grouped by feature_id.
	sb.WriteString("## Completed Feature Specifications to Audit\n\n")
	sb.WriteString(`Each block below is a feature whose Planwerk file declares status="completed". The team considers these features done. Your job is to find ANY part of each spec that is NOT actually implemented in the current codebase.

`)
	for _, f := range ctx.Features {
		base := filepath.Base(f.FilePath)
		sb.WriteString("<feature" + fenceAttr("feature", "id", f.FeatureID) + fenceAttr("feature", "file", base) + ">\n")
		sb.WriteString(escapeFence("feature", f.FormatForPrompt()))
		fmt.Fprintf(&sb, "</feature>\n\n")
	}
	sb.WriteString(untrustedDataLine("It is the specification you check the codebase against.", "feature"))

	sb.WriteString(`## What counts as a gap

For EACH feature, walk these four checks. Every check produces a separate gap_type — never merge them.

1. **missing_criterion** — for every story acceptance criterion, search the codebase for the behavior it describes. If you cannot find code that implements it, file a gap. Cite the criterion verbatim in "source".
2. **missing_scenario** — for every requirement scenario (When / Then / And then), check whether the described behavior exists. If no production path implements it, file a gap; a missing test belongs to check 3. Cite the scenario in "source".
3. **missing_test** — for every TestSpecification, run a literal grep for the test_function in the test_file. If the test does not exist (or exists but does not assert what "expected" describes), file a gap. Cite test_file/test_function in "source".
4. **missing_task** — for every task whose status is done or completed, verify its title is reflected in the code (a file, function, migration, or CLI flag the title names). If it has no visible counterpart, file a gap. Cite task ID and title in "source".

## Severity mapping

- A gap inherits the requirement's priority when one is mapped:
  - SHALL / MUST / critical / blocker → CRITICAL
  - SHOULD / high → WARNING
  - MAY / could / medium → WARNING
  - low / nice-to-have → INFO
- Default to WARNING when no priority is stated, or when the stated one is none of the above.
- A missing TEST for a critical requirement is at most WARNING — it is a documentation/coverage hole, not a runtime bug.
- A missing CRITERION or SCENARIO that implies missing PRODUCTION code can escalate to CRITICAL when a critical priority is mapped.
- Never use BLOCKING — a gap on already-merged "completed" work is by definition not blocking new merges.

## Verification rules (mandatory)

- Every gap cites concrete evidence: a path you grepped, a function you searched for, a config you read, or, for something absent, the search that came back empty.
- When you cannot settle whether something is implemented, report the gap with confidence "uncertain" and prefix its description with "UNVERIFIED:". "I assume X is implemented elsewhere" is never evidence.
- A test that calls a function but does not assert the expected behavior counts as missing_test, not missing_criterion. Pick the gap_type that matches what is missing.
- If a feature is FULLY implemented, write its section with the one-sentence verdict that says so and no gaps.
- Do not invent new types of gaps beyond the four listed above.

## Suggested issue

For EVERY gap, propose a GitHub issue:

- "suggested_issue.title": short, specific, no severity prefix, no [LEVEL] tags. Example: "Implement <criterion> for CC-0042" or "Add missing test <test_function> for CC-0042".
- "suggested_issue.body": Markdown that a maintainer could post unchanged. Include the spec source, what's missing, the evidence you collected, and a concrete next step.

`)

	sb.WriteString(proseStyleBlock())
	sb.WriteString(outputLanguageBlock())

	sb.WriteString(`## Output format

When you are done, emit a gap report that opens with an overview (how many features you checked, the headline themes, and the one or two gaps to fix first), then one section per feature_id that opens with a one-sentence verdict on the feature, followed by each gap's gap_type, severity, title, source (the verbatim spec snippet), description (what is missing), evidence (where you looked), confidence, and a suggested_issue with title and body.

` + unattendedSessionLine("", "the complete gap report, every feature included") + `Now perform the gap analysis.
`)

	return sb.String()
}

// structureGapResult takes the free-form gap report and asks Claude to emit a
// strict JSON shape matching gapanalysis.Result. The features array is then
// reconciled against the input feature list so the result has one entry per
// audited feature even if the model dropped a fully-implemented feature.
func (c *Client) structureGapResult(rawAnalysis string, ctx gapanalysis.AnalysisContext) (*gapanalysis.Result, error) {
	result, err := structure[gapanalysis.Result](c, buildGapStructurePrompt(rawAnalysis), "gap-structure", "structured gap-analysis")
	if err != nil {
		return nil, err
	}
	reconcileFeatures(result, ctx.Features)
	return result, nil
}

// reconcileFeatures fills in the file basename and feature title on every
// gap so renderers and dedupe always have a stable handle, and ensures the
// result contains an entry for every input feature, so the report shows what
// was checked and what was not.
func reconcileFeatures(result *gapanalysis.Result, features []*planwerk.Feature) {
	byID := make(map[string]*planwerk.Feature, len(features))
	for _, f := range features {
		byID[strings.ToUpper(f.FeatureID)] = f
	}

	seen := make(map[string]bool, len(result.Features))
	for fi := range result.Features {
		fg := &result.Features[fi]
		key := strings.ToUpper(fg.FeatureID)
		seen[key] = true
		// The file and the title come from the input spec, never from the
		// structuring call: it sees the report alone, so a name it writes is
		// a guess. A feature the input does not carry keeps no file at all.
		fg.FeatureFile = ""
		if spec := byID[key]; spec != nil {
			fg.FeatureFile = filepath.Base(spec.FilePath)
			fg.Title = spec.Title
		}
		for gi := range fg.Gaps {
			g := &fg.Gaps[gi]
			if g.FeatureID == "" {
				g.FeatureID = fg.FeatureID
			}
			g.FeatureFile = fg.FeatureFile
		}
	}

	// The prompt asks for a section per feature, a fully implemented one too,
	// so a feature without one was not checked. Say so rather than let its
	// empty gap list read as a clean verdict.
	for _, f := range features {
		if seen[strings.ToUpper(f.FeatureID)] {
			continue
		}
		result.Features = append(result.Features, gapanalysis.FeatureGaps{
			FeatureID:   f.FeatureID,
			FeatureFile: filepath.Base(f.FilePath),
			Title:       f.Title,
			Summary:     "The analysis returned no section for this feature, so it was not checked. Run it again for this feature alone.",
			NotChecked:  true,
		})
	}
}

func buildGapStructurePrompt(rawAnalysis string) string {
	return `Convert the following gap-analysis report into structured JSON. Extract every gap mentioned, grouped by feature_id.

` + jsonSchemaOnlyLine() + `

{
  "repo": "",
  "overview": "The report's opening overview, copied; an empty string when the report gives none.",
  "features": [
    {
      "feature_id": "CC-0042",
      "feature_file": "",
      "title": "",
      "summary": "The feature's verdict, copied from the report.",
      "gaps": [
        {
          "id": "",
          "feature_id": "CC-0042",
          "feature_file": "",
          "type": "missing_criterion|missing_scenario|missing_test|missing_task",
          "severity": "CRITICAL|WARNING|INFO",
          "title": "Short, specific gap title (no severity prefix, no brackets)",
          "description": "What is missing and why it matters, copied from the report.",
          "evidence": "Concrete file paths, grep results, or 'searched X, found nothing'.",
          "source": "The verbatim spec snippet this gap maps to (criterion text, scenario When/Then, task title, or test_function name).",
          "confidence": "verified|likely|uncertain",
          "suggested_issue": {
            "title": "Issue title — no severity prefix, no [LEVEL] tag.",
            "body": "Markdown body suitable to post as a GitHub issue."
          }
        }
      ]
    }
  ]
}

Field rules:
- "repo": leave as empty string — it is filled in automatically.
- ` + emptyIDLine() + `
- Copy what the report states. Where it states nothing for a field, use an empty string or an empty array; never write a description, evidence, or a path it does not contain.
- "type": one of the four values above, copied from the gap type the analysis states.
- "severity": uppercase, never BLOCKING (gap analysis runs on already-merged work).
- "feature_id": copy from the heading of the report's section for that feature.
- "feature_file" and the feature's "title": leave as empty strings — they are filled in automatically from the spec.
- "source": include the verbatim text from the spec — criterion, scenario, task, or test name.
- "evidence": copy the evidence the report gives.
- "confidence": copy the stated value; "uncertain" when the report states none.
- "suggested_issue.title": never start with "[CRITICAL]", "Severity:", or any other level marker.
- If a feature has no gaps, still include it with an empty "gaps" array and the verdict the report gives.

` + fencedData("gap-analysis-report", "", rawAnalysis)
}
