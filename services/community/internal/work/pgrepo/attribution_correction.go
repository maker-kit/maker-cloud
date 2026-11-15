package pgrepo

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"reflect"
	"sort"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/xt-line/maker-kit/maker-cloud/services/community/internal/work"
)

type AttributionCorrectionPlan struct {
	Version int                         `json:"version"`
	Items   []AttributionCorrectionItem `json:"items"`
}

type AttributionCorrectionItem struct {
	Match       AttributionCorrectionMatch `json:"match"`
	Attribution work.SourceAttribution     `json:"source_attribution"`
}

type AttributionCorrectionMatch struct {
	WorkID      string                        `json:"work_id"`
	Category    work.Category                 `json:"category"`
	Support     work.Support                  `json:"support"`
	Artifacts   []MetadataBackfillArtifactRef `json:"artifacts"`
	Attribution work.SourceAttribution        `json:"source_attribution"`
}

type AttributionCorrectionResult struct {
	Matched   int
	Changed   int
	Unchanged int
}

func LoadAttributionCorrectionPlan(path string) (AttributionCorrectionPlan, error) {
	file, err := os.Open(path)
	if err != nil {
		return AttributionCorrectionPlan{}, err
	}
	defer file.Close()
	decoder := json.NewDecoder(file)
	decoder.DisallowUnknownFields()
	var plan AttributionCorrectionPlan
	if err := decoder.Decode(&plan); err != nil {
		return AttributionCorrectionPlan{}, err
	}
	if err := ValidateAttributionCorrectionPlan(plan); err != nil {
		return AttributionCorrectionPlan{}, err
	}
	return plan, nil
}

func ValidateAttributionCorrectionPlan(plan AttributionCorrectionPlan) error {
	if plan.Version != 1 || len(plan.Items) == 0 {
		return errors.New("attribution correction plan header is invalid")
	}
	seenWorkIDs := make(map[string]struct{}, len(plan.Items))
	for index, item := range plan.Items {
		if _, err := uuid.Parse(item.Match.WorkID); err != nil || item.Match.Support != work.SupportAsset ||
			!validCorrectionCategory(item.Match.Category) || len(item.Match.Artifacts) == 0 {
			return fmt.Errorf("attribution correction item %d is incomplete", index)
		}
		if _, exists := seenWorkIDs[item.Match.WorkID]; exists {
			return fmt.Errorf("attribution correction item %d repeats a work ID", index)
		}
		seenWorkIDs[item.Match.WorkID] = struct{}{}
		if !validBackfillAttribution(item.Match.Attribution) || !validBackfillAttribution(item.Attribution) ||
			reflect.DeepEqual(item.Match.Attribution, item.Attribution) {
			return fmt.Errorf("attribution correction item %d has invalid attribution", index)
		}
		artifacts := append([]MetadataBackfillArtifactRef(nil), item.Match.Artifacts...)
		sort.Slice(artifacts, func(i, j int) bool { return artifacts[i].Kind < artifacts[j].Kind })
		seenKinds := make(map[string]struct{}, len(artifacts))
		for _, artifact := range artifacts {
			if (artifact.Kind != "model" && artifact.Kind != "thumbnail") || !backfillDigest.MatchString(artifact.SHA256) {
				return fmt.Errorf("attribution correction item %d has invalid artifact match", index)
			}
			if _, exists := seenKinds[artifact.Kind]; exists {
				return fmt.Errorf("attribution correction item %d repeats an artifact kind", index)
			}
			seenKinds[artifact.Kind] = struct{}{}
		}
		if _, ok := seenKinds["model"]; !ok {
			return fmt.Errorf("attribution correction item %d lacks a model artifact", index)
		}
	}
	return nil
}

func (r *PgWorkRepository) CorrectAssetAttributions(ctx context.Context, plan AttributionCorrectionPlan, apply bool) (AttributionCorrectionResult, error) {
	var result AttributionCorrectionResult
	if err := ValidateAttributionCorrectionPlan(plan); err != nil {
		return result, err
	}
	tx, err := r.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.Serializable})
	if err != nil {
		return result, err
	}
	defer tx.Rollback(ctx)
	for index, item := range plan.Items {
		var artifactsRaw, attributionRaw []byte
		var category work.Category
		var support work.Support
		err := tx.QueryRow(ctx, `
			SELECT artifacts, COALESCE(category, ''), COALESCE(support, ''), source_attribution
			FROM works
			WHERE work_id = $1
			FOR UPDATE`, item.Match.WorkID).Scan(&artifactsRaw, &category, &support, &attributionRaw)
		if err != nil {
			return AttributionCorrectionResult{}, fmt.Errorf("attribution correction item %d: find work: %w", index, err)
		}
		var artifacts []work.ArtifactRef
		var attribution work.SourceAttribution
		if err := json.Unmarshal(artifactsRaw, &artifacts); err != nil {
			return AttributionCorrectionResult{}, fmt.Errorf("attribution correction item %d: decode artifacts: %w", index, err)
		}
		if err := json.Unmarshal(attributionRaw, &attribution); err != nil {
			return AttributionCorrectionResult{}, fmt.Errorf("attribution correction item %d: decode attribution: %w", index, err)
		}
		if category != item.Match.Category || support != item.Match.Support || !matchesArtifactSet(artifacts, item.Match.Artifacts) {
			return AttributionCorrectionResult{}, fmt.Errorf("attribution correction item %d does not match immutable guards", index)
		}
		result.Matched++
		if reflect.DeepEqual(attribution, item.Attribution) {
			result.Unchanged++
			continue
		}
		if !reflect.DeepEqual(attribution, item.Match.Attribution) {
			return AttributionCorrectionResult{}, fmt.Errorf("attribution correction item %d conflicts with current attribution", index)
		}
		result.Changed++
		if !apply {
			continue
		}
		replacement, err := json.Marshal(item.Attribution)
		if err != nil {
			return AttributionCorrectionResult{}, err
		}
		if _, err := tx.Exec(ctx, `UPDATE works SET source_attribution = $2 WHERE work_id = $1`, item.Match.WorkID, replacement); err != nil {
			return AttributionCorrectionResult{}, err
		}
	}
	if !apply {
		if err := tx.Rollback(ctx); err != nil {
			return AttributionCorrectionResult{}, err
		}
		return result, nil
	}
	if err := tx.Commit(ctx); err != nil {
		return AttributionCorrectionResult{}, err
	}
	return result, nil
}

func validCorrectionCategory(category work.Category) bool {
	switch category {
	case work.CategoryNameplate, work.CategoryPattern, work.CategoryGlass, work.CategoryFurniture,
		work.CategoryToy, work.CategoryFigurine, work.CategoryDecor:
		return true
	default:
		return false
	}
}
