package cam

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

type artifactRecord struct {
	Kind            string `json:"kind"`
	FileName        string `json:"file_name"`
	MIMEType        string `json:"mime_type"`
	SHA256          string `json:"sha256"`
	SizeBytes       int64  `json:"size_bytes"`
	FormatVersion   *int   `json:"format_version,omitempty"`
	PlanHash        string `json:"plan_hash,omitempty"`
	PhysicalMachine *bool  `json:"physical_machine,omitempty"`
	Validation      string `json:"validation,omitempty"`
}

type jobRecord struct {
	OwnerID            string             `json:"owner_id,omitempty"`
	JobID              string             `json:"job_id"`
	IdempotencyKey     string             `json:"idempotency_key"`
	IdempotencyAliases []string           `json:"idempotency_aliases,omitempty"`
	Status             Status             `json:"status"`
	InputDigest        string             `json:"input_digest"`
	FrozenInput        FrozenInput        `json:"frozen_input"`
	ImportedSource     *SourceIdentity    `json:"imported_source,omitempty"`
	Execution          *ExecutionIdentity `json:"execution,omitempty"`
	Worker             *WorkerIdentity    `json:"worker,omitempty"`
	Artifacts          []artifactRecord   `json:"artifacts,omitempty"`
	Diagnostics        []Diagnostic       `json:"diagnostics,omitempty"`
	CancellationAsked  bool               `json:"cancellation_requested,omitempty"`
	CreatedAt          timeJSON           `json:"created_at"`
	UpdatedAt          timeJSON           `json:"updated_at"`
	StartedAt          *timeJSON          `json:"started_at,omitempty"`
	FinishedAt         *timeJSON          `json:"finished_at,omitempty"`
}

// timeJSON persists UTC instants as nanoseconds without leaking storage types into the API.
type timeJSON struct{ Value int64 }

func newTimeJSON(unixNano int64) timeJSON { return timeJSON{Value: unixNano} }

func (t timeJSON) MarshalJSON() ([]byte, error)     { return json.Marshal(t.Value) }
func (t *timeJSON) UnmarshalJSON(data []byte) error { return json.Unmarshal(data, &t.Value) }

type fileStore struct{ root string }

func newFileStore(root string) (*fileStore, error) {
	if root == "" {
		return nil, fmt.Errorf("%w: state root is required", ErrInvalidArgument)
	}
	if err := os.MkdirAll(filepath.Join(root, "jobs"), 0o700); err != nil {
		return nil, err
	}
	return &fileStore{root: root}, nil
}

func (s *fileStore) jobDir(jobID string) string {
	return filepath.Join(s.root, "jobs", jobID)
}

func (s *fileStore) save(record *jobRecord) error {
	dir := s.jobDir(record.JobID)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(record, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".job-*.json")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmpName, filepath.Join(dir, "job.json"))
}

func (s *fileStore) load() ([]*jobRecord, error) {
	entries, err := os.ReadDir(filepath.Join(s.root, "jobs"))
	if err != nil {
		return nil, err
	}
	result := make([]*jobRecord, 0, len(entries))
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		data, err := os.ReadFile(filepath.Join(s.root, "jobs", entry.Name(), "job.json"))
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		var record jobRecord
		if err := json.Unmarshal(data, &record); err != nil {
			return nil, fmt.Errorf("load job %s: %w", entry.Name(), err)
		}
		result = append(result, &record)
	}
	return result, nil
}
