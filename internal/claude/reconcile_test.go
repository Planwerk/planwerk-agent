package claude

import (
	"strings"
	"testing"

	"github.com/planwerk/planwerk-agent/internal/gapanalysis"
	"github.com/planwerk/planwerk-agent/internal/planwerk"
	"github.com/planwerk/planwerk-agent/internal/reviewprepared"
)

// The structuring call sees the report alone, never the <feature file=…>
// blocks the analysis read, so a file name or a title it returns is a guess.
// Both reconcile steps therefore take the two from the input spec, whatever
// the structured result carries: review-prepared commits the improved spec to
// that file name.

func TestReconcileReviewFeatures_TakesFileAndTitleFromTheSpec(t *testing.T) {
	features := []reviewprepared.PreparedFeature{{
		Feature: &planwerk.Feature{FeatureID: "PX-0001", Title: "Real title", FilePath: "/repo/.planwerk/features/PX-0001-real.json"},
	}}
	for _, guessed := range []string{"PX-0001-guessed.json", "../../outside.json", ""} {
		result := &reviewprepared.Result{Features: []reviewprepared.FeatureReview{
			{
				FeatureID:   "px-0001",
				FeatureFile: guessed,
				Title:       "Guessed title",
				Findings:    []reviewprepared.Finding{{FeatureFile: guessed}},
			},
			{FeatureID: "PX-9999", FeatureFile: "PX-9999-invented.json"},
		}}

		reconcileReviewFeatures(result, features)

		known := result.Features[0]
		if known.FeatureFile != "PX-0001-real.json" || known.Title != "Real title" {
			t.Errorf("guessed %q: feature = (%q, %q), want the input spec's file and title", guessed, known.FeatureFile, known.Title)
		}
		if got := known.Findings[0].FeatureFile; got != "PX-0001-real.json" {
			t.Errorf("guessed %q: finding file = %q, want the input spec's", guessed, got)
		}
		if got := result.Features[1].FeatureFile; got != "" {
			t.Errorf("a feature the input does not carry kept the file %q", got)
		}
	}
}

func TestReconcileFeatures_TakesFileAndTitleFromTheSpec(t *testing.T) {
	features := []*planwerk.Feature{{FeatureID: "CC-0042", Title: "Real title", FilePath: "/repo/.planwerk/completed/CC-0042-real.json"}}
	for _, guessed := range []string{"CC-0042-guessed.json", "../../outside.json", ""} {
		result := &gapanalysis.Result{Features: []gapanalysis.FeatureGaps{
			{
				FeatureID:   "cc-0042",
				FeatureFile: guessed,
				Title:       "Guessed title",
				Gaps:        []gapanalysis.Gap{{FeatureFile: guessed}},
			},
			{FeatureID: "CC-9999", FeatureFile: "CC-9999-invented.json"},
		}}

		reconcileFeatures(result, features)

		known := result.Features[0]
		if known.FeatureFile != "CC-0042-real.json" || known.Title != "Real title" {
			t.Errorf("guessed %q: feature = (%q, %q), want the input spec's file and title", guessed, known.FeatureFile, known.Title)
		}
		if got := known.Gaps[0].FeatureFile; got != "CC-0042-real.json" {
			t.Errorf("guessed %q: gap file = %q, want the input spec's", guessed, got)
		}
		if got := result.Features[1].FeatureFile; got != "" {
			t.Errorf("a feature the input does not carry kept the file %q", got)
		}
	}
}

// Both prompts ask for a section per feature, a clean one too, so a feature the
// result lacks was not covered. The entry reconcile adds for it must say that,
// not call the feature done.

func TestReconcileReviewFeatures_MarksWhatWasNotReviewed(t *testing.T) {
	features := []reviewprepared.PreparedFeature{
		{Feature: &planwerk.Feature{FeatureID: "PX-0001", Title: "Clean", FilePath: "/repo/.planwerk/features/PX-0001.json"}},
		{Feature: &planwerk.Feature{FeatureID: "PX-0002", Title: "Dropped", FilePath: "/repo/.planwerk/features/PX-0002.json"}},
	}
	result := &reviewprepared.Result{Features: []reviewprepared.FeatureReview{{FeatureID: "PX-0001", Summary: "Ready."}}}

	reconcileReviewFeatures(result, features)

	if len(result.Features) != 2 {
		t.Fatalf("got %d features, want 2", len(result.Features))
	}
	if clean := result.Features[0]; clean.NotReviewed || clean.Summary != "Ready." {
		t.Errorf("a feature with a section must keep its own verdict, got %+v", clean)
	}
	dropped := result.Features[1]
	if !dropped.NotReviewed || !strings.Contains(dropped.Summary, "was not reviewed") {
		t.Errorf("a feature without a section must be marked as not reviewed, got %+v", dropped)
	}
	if dropped.FeatureID != "PX-0002" || dropped.Title != "Dropped" || dropped.FeatureFile != "PX-0002.json" {
		t.Errorf("the added entry must name the input spec, got %+v", dropped)
	}
}

func TestReconcileFeatures_MarksWhatWasNotChecked(t *testing.T) {
	features := []*planwerk.Feature{
		{FeatureID: "CC-0001", Title: "Done", FilePath: "/repo/.planwerk/completed/CC-0001.json"},
		{FeatureID: "CC-0002", Title: "Dropped", FilePath: "/repo/.planwerk/completed/CC-0002.json"},
	}
	result := &gapanalysis.Result{Features: []gapanalysis.FeatureGaps{{FeatureID: "CC-0001", Summary: "Implemented."}}}

	reconcileFeatures(result, features)

	if len(result.Features) != 2 {
		t.Fatalf("got %d features, want 2", len(result.Features))
	}
	if done := result.Features[0]; done.NotChecked || done.Summary != "Implemented." {
		t.Errorf("a feature with a section must keep its own verdict, got %+v", done)
	}
	dropped := result.Features[1]
	if !dropped.NotChecked || !strings.Contains(dropped.Summary, "was not checked") {
		t.Errorf("a feature without a section must be marked as not checked, got %+v", dropped)
	}
	if dropped.FeatureID != "CC-0002" || dropped.Title != "Dropped" || dropped.FeatureFile != "CC-0002.json" {
		t.Errorf("the added entry must name the input spec, got %+v", dropped)
	}
}
