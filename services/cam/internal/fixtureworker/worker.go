package fixtureworker

import (
	"archive/zip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/xt-line/maker-kit/maker-cloud/services/cam/internal/cam"
)

const (
	ExitSuccess  = 0
	ExitContract = 2
	ExitArchive  = 3
	ExitSDK      = 4
	ExitCancel   = 5
	ExitIO       = 6
)

func Run(args []string, progress io.Writer) int {
	requestArg, ok := requestArgument(args)
	if !ok {
		emit(progress, "error", "contract", "usage: cam-fixture-worker --request /absolute/task/request.json")
		return ExitContract
	}
	requestPath, err := filepath.Abs(requestArg)
	if err != nil {
		return ExitContract
	}
	request, err := readRequest(requestPath)
	if err != nil {
		return ExitContract
	}
	archivePath, archiveOK := within(request.TaskRoot, request.Archive)
	outputPath, outputOK := within(request.TaskRoot, request.OutputDirectory)
	cancelPath, cancelOK := within(request.TaskRoot, request.CancelFile)
	if !archiveOK || !outputOK || !cancelOK || fileExists(outputPath) {
		return ExitContract
	}
	if cancelled(cancelPath) {
		return ExitCancel
	}
	emit(progress, "info", "archive_check", "validating frozen archive")
	archiveSize, err := validateArchive(archivePath, request.ArchiveSHA256)
	if err != nil {
		return ExitArchive
	}
	if request.CAMRequest.MachineProfile.ID != "cavo-virtual-c-v1" || request.CAMRequest.MachineProfile.Version != "1" || request.CAMRequest.PanelLayoutID == "" {
		return ExitSDK
	}
	if delay := fixtureDelay(); delay > 0 {
		deadline := time.Now().Add(delay)
		for time.Now().Before(deadline) {
			if cancelled(cancelPath) {
				return ExitCancel
			}
			time.Sleep(10 * time.Millisecond)
		}
	}

	stagePath := filepath.Join(request.TaskRoot, ".fixture-output")
	_ = os.RemoveAll(stagePath)
	if err := os.Mkdir(stagePath, 0o700); err != nil {
		return ExitIO
	}
	defer os.RemoveAll(stagePath)
	executed := request.CAMRequest
	executed.SourceRevision = 1
	planBase := struct {
		SchemaVersion   int                `json:"schemaVersion"`
		SourceRevision  int64              `json:"sourceRevision"`
		PanelLayoutID   string             `json:"panelLayoutId"`
		MachineProfile  cam.MachineProfile `json:"machineProfile"`
		CoordinateSpace string             `json:"coordinateSpace"`
		PhysicalMachine bool               `json:"physicalMachine"`
		Validation      string             `json:"validation"`
	}{
		3, executed.SourceRevision, executed.PanelLayoutID, executed.MachineProfile,
		"sheet-layout", false, "virtual-runtime-only",
	}
	baseBytes, _ := json.Marshal(planBase)
	planHash := "sha256:" + sumBytes(baseBytes)
	var plan map[string]any
	_ = json.Unmarshal(baseBytes, &plan)
	plan["planHash"] = planHash
	planBytes, _ := json.MarshalIndent(plan, "", "  ")
	planBytes = append(planBytes, '\n')
	previewBytes := []byte{0xa1, 0x67, 'f', 'i', 'x', 't', 'u', 'r', 'e', 0xf5}
	jobBytes := []byte(fmt.Sprintf("; Cavo fixture only\n; plan %s\nG21\nG90\nM5\nG0 X0 Y0\n", planHash))
	if cancelled(cancelPath) {
		return ExitCancel
	}
	planArtifact, err := writeArtifact(stagePath, "plan.json", "application/json", planBytes)
	if err != nil {
		return ExitIO
	}
	previewArtifact, err := writeArtifact(stagePath, "preview.cbor-seq", "application/vnd.cavo.preview+cbor-seq;version=1", previewBytes)
	if err != nil {
		return ExitIO
	}
	jobArtifact, err := writeArtifact(stagePath, "job.gcode", "text/x-gcode", jobBytes)
	if err != nil {
		return ExitIO
	}
	manifest := cam.WorkerManifest{
		SchemaVersion: 1, State: "succeeded",
		SDK: cam.WorkerSDKManifest{
			Package: "maker-sdk", PackageVersion: "0.1.0", ABIVersion: 65536,
			CapabilitiesSHA256: sumBytes([]byte("controlled-fixture-capabilities-v1")),
		},
		Source: cam.WorkerSourceManifest{
			ArchiveSHA256: request.ArchiveSHA256, ArchiveSize: archiveSize,
			ExpectedHeadToken: request.Source.ExpectedHeadToken, ImportedHeadToken: request.Source.ExpectedHeadToken,
			HeadTokenVerified: true, ClaimedSavedRevision: request.Source.ClaimedSavedRevision,
			SDKSourceRevision: 1, FormatVersion: 4, CheckState: "unchanged",
		},
		CAM: cam.WorkerCAMManifest{
			Requested: request.CAMRequest, Executed: executed,
			Terminal: cam.WorkerTerminal{
				SchemaVersion: 1, State: "succeeded", Stale: false, SourceRevision: executed.SourceRevision,
				PlanHash: planHash, PhysicalMachine: false, Validation: "virtual-runtime-only",
				PreviewBytes: int64(len(previewBytes)), JobBytes: int64(len(jobBytes)),
				JobMIME: "text/x-gcode", JobExtension: ".gcode", PanelLayoutID: executed.PanelLayoutID,
			},
			PlanHash: planHash, PhysicalMachine: false, Validation: "virtual-runtime-only",
			Plan: planArtifact, Preview: previewArtifact, Job: &jobArtifact,
		},
		Diagnostics: []map[string]any{{"severity": "warning", "code": "fixture_engine", "message": "controlled fixture; not maker-sdk execution"}},
	}
	manifestBytes, _ := json.MarshalIndent(manifest, "", "  ")
	if err := writeAtomic(filepath.Join(stagePath, "manifest.json"), append(manifestBytes, '\n')); err != nil {
		return ExitIO
	}
	if cancelled(cancelPath) {
		return ExitCancel
	}
	if err := os.Rename(stagePath, outputPath); err != nil {
		return ExitIO
	}
	emit(progress, "info", "succeeded", "fixture output published")
	return ExitSuccess
}

func requestArgument(args []string) (string, bool) {
	if len(args) == 1 {
		return args[0], true
	}
	if len(args) == 2 && args[0] == "--request" {
		return args[1], true
	}
	return "", false
}

func readRequest(path string) (cam.WorkerRequest, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return cam.WorkerRequest{}, err
	}
	var request cam.WorkerRequest
	decoder := json.NewDecoder(strings.NewReader(string(data)))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&request); err != nil {
		return cam.WorkerRequest{}, err
	}
	if request.SchemaVersion != 1 || !filepath.IsAbs(request.TaskRoot) || request.ArchiveSHA256 == "" ||
		request.Source.ExpectedHeadToken == "" || request.Source.ClaimedSavedRevision <= 0 ||
		request.CAMRequest.SourceRevision != request.Source.ClaimedSavedRevision {
		return cam.WorkerRequest{}, fmt.Errorf("unsupported or incomplete worker request")
	}
	return request, nil
}

func within(root, relative string) (string, bool) {
	clean := filepath.Clean(relative)
	if clean == "." || filepath.IsAbs(clean) || clean == ".." || strings.HasPrefix(clean, ".."+string(filepath.Separator)) {
		return "", false
	}
	return filepath.Join(root, clean), true
}

func validateArchive(path, expectedHash string) (int64, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return 0, err
	}
	if sumBytes(data) != expectedHash {
		return 0, fmt.Errorf("archive hash mismatch")
	}
	reader, err := zip.OpenReader(path)
	if err != nil {
		return 0, err
	}
	defer reader.Close()
	required := map[string]bool{"manifest.json": false, "scene.json": false}
	for _, file := range reader.File {
		if _, ok := required[file.Name]; ok {
			required[file.Name] = true
		}
	}
	for _, found := range required {
		if !found {
			return 0, fmt.Errorf("incomplete cavo archive")
		}
	}
	return int64(len(data)), nil
}

func writeArtifact(root, name, mime string, data []byte) (cam.ManifestArtifact, error) {
	if err := writeAtomic(filepath.Join(root, name), data); err != nil {
		return cam.ManifestArtifact{}, err
	}
	return cam.ManifestArtifact{Path: name, SHA256: sumBytes(data), Size: int64(len(data)), MIMEType: mime}, nil
}

func sumBytes(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func writeAtomic(path string, data []byte) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".artifact-*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer os.Remove(name)
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(name, path)
}

func emit(writer io.Writer, level, code, message string) {
	_ = json.NewEncoder(writer).Encode(map[string]string{"level": level, "code": code, "message": message})
}

func cancelled(path string) bool { return fileExists(path) }

func fileExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

func fixtureDelay() time.Duration {
	value, _ := strconv.Atoi(os.Getenv("CAM_FIXTURE_DELAY_MS"))
	if value < 0 || value > 30000 {
		return 0
	}
	return time.Duration(value) * time.Millisecond
}
