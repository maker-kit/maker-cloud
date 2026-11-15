package pgrepo

import (
	"testing"

	"github.com/xt-line/maker-kit/maker-cloud/services/community/internal/work"
)

func TestCheckedInWayfairAttributionCorrectionPlan(t *testing.T) {
	plan, err := LoadAttributionCorrectionPlan("../../../seed/attribution-correction-2026-11-wayfair.json")
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Items) != 2 {
		t.Fatalf("plan items = %d, want 2", len(plan.Items))
	}
	if plan.Items[0].Match.WorkID != "8b85874a-e2ab-498d-b20e-719404be4591" ||
		plan.Items[1].Match.WorkID != "8c2c3ce0-a3a3-4158-8521-355743fffbaa" {
		t.Fatalf("unexpected work IDs: %+v", plan.Items)
	}
	for _, item := range plan.Items {
		if item.Match.Support != work.SupportAsset || item.Match.Attribution.Creator != "Eric Chadwick" {
			t.Fatalf("unexpected correction guards: %+v", item.Match)
		}
	}
}

func TestAttributionCorrectionRejectsMissingModelGuard(t *testing.T) {
	current := work.SourceAttribution{
		OriginalTitle: "Original", Creator: "Maker", SourceURL: "https://example.com/source",
		LicenseID: "CC-BY-4.0", LicenseURL: "https://creativecommons.org/licenses/by/4.0/legalcode",
	}
	replacement := current
	replacement.Creator = "Copyright holder; Maker"
	plan := AttributionCorrectionPlan{Version: 1, Items: []AttributionCorrectionItem{{
		Match: AttributionCorrectionMatch{
			WorkID: "00000000-0000-0000-0000-000000000001", Category: work.CategoryDecor, Support: work.SupportAsset,
			Artifacts:   []MetadataBackfillArtifactRef{{Kind: "thumbnail", SHA256: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"}},
			Attribution: current,
		},
		Attribution: replacement,
	}}}
	if err := ValidateAttributionCorrectionPlan(plan); err == nil {
		t.Fatal("plan without an exact model digest was accepted")
	}
}
