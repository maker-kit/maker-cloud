package pgrepo

import (
	"testing"

	"github.com/xt-line/maker-kit/maker-cloud/services/community/internal/work"
)

func TestCheckedInMetadataBackfillPlan(t *testing.T) {
	plan, err := LoadMetadataBackfillPlan("../../../seed/metadata-backfill-v1.json")
	if err != nil {
		t.Fatal(err)
	}
	if len(plan.Items) != 37 {
		t.Fatalf("plan items = %d, want 37", len(plan.Items))
	}
	counts := map[work.Support]int{}
	categories := map[work.Category]int{}
	for _, item := range plan.Items {
		counts[item.Support]++
		categories[item.Category]++
	}
	if counts[work.SupportEditable] != 4 || counts[work.SupportInspiration] != 33 {
		t.Fatalf("support counts = %+v", counts)
	}
	if categories[work.CategoryNameplate] != 11 || categories[work.CategoryPattern] != 8 ||
		categories[work.CategoryGlass] != 9 || categories[work.CategoryFurniture] != 9 {
		t.Fatalf("category counts = %+v", categories)
	}
}

func TestMetadataBackfillRequiresExactArtifactSet(t *testing.T) {
	actual := []work.ArtifactRef{{Kind: "project", SHA256: "aaa"}, {Kind: "thumbnail", SHA256: "bbb"}}
	expected := []MetadataBackfillArtifactRef{{Kind: "thumbnail", SHA256: "bbb"}, {Kind: "project", SHA256: "aaa"}}
	if !matchesArtifactSet(actual, expected) {
		t.Fatal("exact artifact set did not match")
	}
	if matchesArtifactSet(actual, expected[:1]) {
		t.Fatal("partial artifact set matched")
	}
	expected[0].SHA256 = "different"
	if matchesArtifactSet(actual, expected) {
		t.Fatal("wrong digest matched")
	}
}

func TestMetadataBackfillRejectsUnattributedInspiration(t *testing.T) {
	plan := MetadataBackfillPlan{Version: 1, Items: []MetadataBackfillItem{{
		Match: MetadataBackfillMatch{
			Title: "Image", Artifacts: []MetadataBackfillArtifactRef{{Kind: "thumbnail", SHA256: "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"}},
		},
		Category: work.CategoryGlass,
		Support:  work.SupportInspiration,
	}}}
	if err := ValidateMetadataBackfillPlan(plan); err == nil {
		t.Fatal("unattributed inspiration plan was accepted")
	}
}
