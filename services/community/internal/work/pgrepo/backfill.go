package pgrepo

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"reflect"
	"regexp"
	"sort"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/xt-line/maker-kit/maker-cloud/services/community/internal/work"
)

var backfillDigest = regexp.MustCompile(`^[0-9a-f]{64}$`)

type MetadataBackfillPlan struct {
	Version int                    `json:"version"`
	Items   []MetadataBackfillItem `json:"items"`
}

type MetadataBackfillItem struct {
	Match       MetadataBackfillMatch   `json:"match"`
	Category    work.Category           `json:"category"`
	Support     work.Support            `json:"support"`
	Attribution *work.SourceAttribution `json:"source_attribution,omitempty"`
}

type MetadataBackfillMatch struct {
	Title       string                        `json:"title"`
	Description string                        `json:"description"`
	Artifacts   []MetadataBackfillArtifactRef `json:"artifacts"`
}

type MetadataBackfillArtifactRef struct {
	Kind   string `json:"kind"`
	SHA256 string `json:"sha256"`
}

type MetadataBackfillResult struct {
	Matched   int
	Changed   int
	Unchanged int
}

func LoadMetadataBackfillPlan(path string) (MetadataBackfillPlan, error) {
	file, err := os.Open(path)
	if err != nil {
		return MetadataBackfillPlan{}, err
	}
	defer file.Close()
	decoder := json.NewDecoder(file)
	decoder.DisallowUnknownFields()
	var plan MetadataBackfillPlan
	if err := decoder.Decode(&plan); err != nil {
		return MetadataBackfillPlan{}, err
	}
	if err := ValidateMetadataBackfillPlan(plan); err != nil {
		return MetadataBackfillPlan{}, err
	}
	return plan, nil
}

func ValidateMetadataBackfillPlan(plan MetadataBackfillPlan) error {
	if plan.Version != 1 || len(plan.Items) == 0 {
		return errors.New("metadata backfill plan header is invalid")
	}
	seen := make(map[string]struct{}, len(plan.Items))
	for index, item := range plan.Items {
		if strings.TrimSpace(item.Match.Title) == "" || len(item.Match.Artifacts) == 0 || !validBackfillCategory(item.Category) {
			return fmt.Errorf("metadata backfill item %d is incomplete", index)
		}
		if item.Support != work.SupportEditable && item.Support != work.SupportInspiration {
			return fmt.Errorf("metadata backfill item %d has invalid support", index)
		}
		if item.Support == work.SupportInspiration {
			if item.Attribution == nil || !validBackfillAttribution(*item.Attribution) {
				return fmt.Errorf("metadata backfill item %d lacks valid attribution", index)
			}
		} else if item.Attribution != nil && !validBackfillAttribution(*item.Attribution) {
			return fmt.Errorf("metadata backfill item %d has invalid attribution", index)
		}
		artifacts := append([]MetadataBackfillArtifactRef(nil), item.Match.Artifacts...)
		sort.Slice(artifacts, func(i, j int) bool { return artifacts[i].Kind < artifacts[j].Kind })
		parts := make([]string, 0, len(artifacts))
		seenKinds := make(map[string]struct{}, len(artifacts))
		for _, artifact := range artifacts {
			if (artifact.Kind != "project" && artifact.Kind != "thumbnail") || !backfillDigest.MatchString(artifact.SHA256) {
				return fmt.Errorf("metadata backfill item %d has invalid artifact match", index)
			}
			if _, exists := seenKinds[artifact.Kind]; exists {
				return fmt.Errorf("metadata backfill item %d repeats an artifact kind", index)
			}
			seenKinds[artifact.Kind] = struct{}{}
			parts = append(parts, artifact.Kind+":"+artifact.SHA256)
		}
		key := item.Match.Title + "\x00" + item.Match.Description + "\x00" + strings.Join(parts, ",")
		if _, exists := seen[key]; exists {
			return fmt.Errorf("metadata backfill item %d duplicates an earlier match", index)
		}
		seen[key] = struct{}{}
	}
	return nil
}

func (r *PgWorkRepository) BackfillMetadata(ctx context.Context, plan MetadataBackfillPlan, apply bool) (MetadataBackfillResult, error) {
	var result MetadataBackfillResult
	if err := ValidateMetadataBackfillPlan(plan); err != nil {
		return result, err
	}
	tx, err := r.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.Serializable})
	if err != nil {
		return result, err
	}
	defer tx.Rollback(ctx)
	seenWorkIDs := make(map[string]struct{}, len(plan.Items))
	for index, item := range plan.Items {
		workID, currentCategory, currentSupport, currentAttribution, err := matchBackfillItem(ctx, tx, item)
		if err != nil {
			return MetadataBackfillResult{}, fmt.Errorf("metadata backfill item %d: %w", index, err)
		}
		if _, exists := seenWorkIDs[workID]; exists {
			return MetadataBackfillResult{}, fmt.Errorf("metadata backfill item %d matches a work already selected", index)
		}
		seenWorkIDs[workID] = struct{}{}
		result.Matched++
		if currentCategory == item.Category && currentSupport == item.Support && reflect.DeepEqual(currentAttribution, item.Attribution) {
			result.Unchanged++
			continue
		}
		if currentCategory != "" || currentSupport != "" || currentAttribution != nil {
			return MetadataBackfillResult{}, fmt.Errorf("metadata backfill item %d conflicts with existing metadata", index)
		}
		result.Changed++
		if !apply {
			continue
		}
		attribution, err := marshalAttribution(item.Attribution)
		if err != nil {
			return MetadataBackfillResult{}, err
		}
		if _, err := tx.Exec(ctx, `
			UPDATE works
			SET category = $2, support = $3, source_attribution = $4
			WHERE work_id = $1`, workID, string(item.Category), string(item.Support), attribution); err != nil {
			return MetadataBackfillResult{}, err
		}
	}
	if !apply {
		if err := tx.Rollback(ctx); err != nil {
			return MetadataBackfillResult{}, err
		}
		return result, nil
	}
	if err := tx.Commit(ctx); err != nil {
		return MetadataBackfillResult{}, err
	}
	return result, nil
}

func matchBackfillItem(ctx context.Context, tx pgx.Tx, item MetadataBackfillItem) (string, work.Category, work.Support, *work.SourceAttribution, error) {
	rows, err := tx.Query(ctx, `
		SELECT work_id, artifacts, COALESCE(category, ''), COALESCE(support, ''), source_attribution
		FROM works
		WHERE title = $1 AND description = $2
		FOR UPDATE`, item.Match.Title, item.Match.Description)
	if err != nil {
		return "", "", "", nil, err
	}
	defer rows.Close()
	type candidate struct {
		workID      string
		category    work.Category
		support     work.Support
		attribution *work.SourceAttribution
	}
	var matches []candidate
	for rows.Next() {
		var workID string
		var artifactsRaw, attributionRaw []byte
		var category work.Category
		var support work.Support
		if err := rows.Scan(&workID, &artifactsRaw, &category, &support, &attributionRaw); err != nil {
			return "", "", "", nil, err
		}
		var artifacts []work.ArtifactRef
		if err := json.Unmarshal(artifactsRaw, &artifacts); err != nil {
			return "", "", "", nil, err
		}
		if !matchesArtifactSet(artifacts, item.Match.Artifacts) {
			continue
		}
		var attribution *work.SourceAttribution
		if len(attributionRaw) > 0 {
			if err := json.Unmarshal(attributionRaw, &attribution); err != nil {
				return "", "", "", nil, err
			}
		}
		matches = append(matches, candidate{workID: workID, category: category, support: support, attribution: attribution})
	}
	if err := rows.Err(); err != nil {
		return "", "", "", nil, err
	}
	if len(matches) != 1 {
		return "", "", "", nil, fmt.Errorf("expected one exact work match, found %d", len(matches))
	}
	match := matches[0]
	return match.workID, match.category, match.support, match.attribution, nil
}

func matchesArtifactSet(actual []work.ArtifactRef, expected []MetadataBackfillArtifactRef) bool {
	if len(actual) != len(expected) {
		return false
	}
	seen := make(map[string]string, len(actual))
	for _, artifact := range actual {
		seen[artifact.Kind] = artifact.SHA256
	}
	for _, artifact := range expected {
		if seen[artifact.Kind] != artifact.SHA256 {
			return false
		}
	}
	return true
}

func validBackfillCategory(category work.Category) bool {
	switch category {
	case work.CategoryNameplate, work.CategoryPattern, work.CategoryGlass, work.CategoryFurniture:
		return true
	default:
		return false
	}
}

func validBackfillAttribution(attribution work.SourceAttribution) bool {
	values := []string{attribution.OriginalTitle, attribution.Creator, attribution.SourceURL, attribution.LicenseID, attribution.LicenseURL}
	for _, value := range values {
		if strings.TrimSpace(value) == "" {
			return false
		}
	}
	return backfillHTTPSURL(attribution.SourceURL) && backfillHTTPSURL(attribution.LicenseURL)
}

func backfillHTTPSURL(raw string) bool {
	parsed, err := url.Parse(raw)
	return err == nil && parsed.Scheme == "https" && parsed.Host != ""
}
