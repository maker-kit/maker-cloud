package cam

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

const maxWorkerDiagnosticBytes = 64 * 1024

type Runner interface {
	Run(context.Context, WorkerRequest, string) (WorkerManifest, []Diagnostic, error)
}

type ProcessRunner struct {
	Command []string
}

func (r ProcessRunner) Run(ctx context.Context, request WorkerRequest, requestPath string) (WorkerManifest, []Diagnostic, error) {
	if len(r.Command) == 0 || strings.TrimSpace(r.Command[0]) == "" {
		return WorkerManifest{}, nil, fmt.Errorf("%w: worker command is empty", ErrWorkerContract)
	}
	if err := writeJSONAtomic(requestPath, request); err != nil {
		return WorkerManifest{}, nil, err
	}
	cmd := exec.Command(r.Command[0], append(r.Command[1:], requestPath)...)
	stderr, err := cmd.StderrPipe()
	if err != nil {
		return WorkerManifest{}, nil, err
	}
	cmd.Stdout = io.Discard
	if err := cmd.Start(); err != nil {
		return WorkerManifest{}, nil, err
	}

	var diagnostics []Diagnostic
	var diagnosticMu sync.Mutex
	doneReading := make(chan struct{})
	go func() {
		defer close(doneReading)
		limited := io.LimitReader(stderr, maxWorkerDiagnosticBytes)
		scanner := bufio.NewScanner(limited)
		for scanner.Scan() {
			var progress struct {
				Type    string `json:"type"`
				Stage   string `json:"stage"`
				State   string `json:"state"`
				Level   string `json:"level"`
				Code    string `json:"code"`
				Message string `json:"message"`
			}
			if json.Unmarshal(scanner.Bytes(), &progress) != nil {
				continue
			}
			if progress.Code == "" && progress.Stage != "" {
				progress.Code = "worker." + progress.Stage + "." + progress.State
			}
			if progress.Level == "" {
				progress.Level = "info"
				if progress.State == "failed" {
					progress.Level = "error"
				}
			}
			if progress.Message == "" && progress.Stage != "" {
				progress.Message = progress.Stage + " " + progress.State
			}
			if progress.Code != "" {
				diagnosticMu.Lock()
				diagnostics = append(diagnostics, Diagnostic{Severity: progress.Level, Code: progress.Code, Message: progress.Message})
				diagnosticMu.Unlock()
			}
		}
	}()

	processDone := make(chan error, 1)
	go func() { processDone <- cmd.Wait() }()
	select {
	case err = <-processDone:
	case <-ctx.Done():
		_ = os.WriteFile(filepath.Join(request.TaskRoot, request.CancelFile), []byte("cancelled\n"), 0o600)
		select {
		case err = <-processDone:
		case <-time.After(500 * time.Millisecond):
			_ = cmd.Process.Kill()
			err = <-processDone
		}
	}
	<-doneReading
	diagnosticMu.Lock()
	collected := append([]Diagnostic(nil), diagnostics...)
	diagnosticMu.Unlock()
	if ctx.Err() != nil {
		return WorkerManifest{}, collected, ctx.Err()
	}
	if err != nil {
		return WorkerManifest{}, collected, fmt.Errorf("%w: %v", ErrWorkerFailed, err)
	}
	manifestPath := filepath.Join(request.TaskRoot, request.OutputDirectory, "manifest.json")
	data, err := os.ReadFile(manifestPath)
	if err != nil {
		return WorkerManifest{}, collected, fmt.Errorf("%w: final manifest: %v", ErrWorkerContract, err)
	}
	var manifest WorkerManifest
	decoder := json.NewDecoder(strings.NewReader(string(data)))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&manifest); err != nil {
		return WorkerManifest{}, collected, fmt.Errorf("%w: parse final manifest: %v", ErrWorkerContract, err)
	}
	return manifest, collected, nil
}

func writeJSONAtomic(path string, value any) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), ".request-*.json")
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
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		return err
	}
	return nil
}

func isContextCancellation(err error) bool {
	return errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded)
}
