package fdm

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

const (
	engineVersion = "2.9.7"
	printer       = "Original Prusa XL - 2T Input Shaper 0.4 nozzle"
	process       = "0.20mm SPEED @XLIS 0.4"
	printerID     = "XL2IS"
	maxGcode      = 32 << 20
	maxPreview    = 128 << 20
)

var materials = map[string]string{"pla": "Prusament PLA @XLIS", "petg": "Prusament PETG @XL"}

type Slot struct {
	Material string `json:"material"`
	Color    string `json:"color"`
}

type Identity struct {
	Version       string `json:"version"`
	SlicerSHA256  string `json:"slicer_sha256"`
	ProfileSHA256 string `json:"profile_sha256"`
	PreviewSHA256 string `json:"preview_parser_sha256"`
	Printer       string `json:"printer_profile"`
	Process       string `json:"process_profile"`
}

// Stats is the Electron parser's preflight report. A typed object also keeps
// the MCP output schema aligned with the JSON sent over HTTP.
type Stats struct {
	PrinterModel     string      `json:"printerModel"`
	PrinterProfile   string      `json:"printerProfile"`
	ProcessProfile   string      `json:"processProfile"`
	FilamentProfiles []string    `json:"filamentProfiles"`
	FilamentColours  []string    `json:"filamentColours"`
	BedMm            []float64   `json:"bedMm"`
	HeightMm         *float64    `json:"heightMm"`
	FilamentUsedMm   []float64   `json:"filamentUsedMm"`
	FilamentUsedG    []float64   `json:"filamentUsedG"`
	EstimatedTime    *string     `json:"estimatedTime"`
	ToolChanges      int         `json:"toolChanges"`
	Layers           int         `json:"layers"`
	Tools            []ToolUsage `json:"tools"`
	BoundsMm         Bounds      `json:"boundsMm"`
}

type ToolUsage struct {
	Tool             int     `json:"tool"`
	ModelExtrusionMm float64 `json:"modelExtrusionMm"`
	ExtrusionMm      float64 `json:"extrusionMm"`
	Segments         int     `json:"segments"`
}

type Bounds struct {
	Min []*float64 `json:"min"`
	Max []*float64 `json:"max"`
}

type Engine struct {
	slicer, node, assets string
	identity             Identity
}

func NewEngine(slicer, profile, parser, node, assets string) (*Engine, error) {
	for _, path := range []string{slicer, profile, parser, node, assets} {
		if !filepath.IsAbs(path) {
			return nil, errors.New("engine paths must be absolute")
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	command := exec.CommandContext(ctx, slicer, "--help")
	var version boundedBuffer
	version.limit = 4 << 20
	command.Stdout = &version
	if err := command.Run(); err != nil || !strings.HasPrefix(version.data.String(), "PrusaSlicer-"+engineVersion+" ") {
		return nil, errors.New("PrusaSlicer 2.9.7 is required")
	}
	digest, _, err := inspectFile(slicer, 512<<20)
	if err != nil {
		return nil, err
	}
	if err = os.MkdirAll(filepath.Join(assets, "vendor"), 0700); err != nil {
		return nil, err
	}
	profiles, err := readBounded(profile, 16<<20)
	if err != nil {
		return nil, errors.New("read PrusaResearch vendor profile")
	}
	previewParser, err := readBounded(parser, 2<<20)
	if err != nil {
		return nil, errors.New("read Electron G-code parser module")
	}
	for name, data := range map[string][]byte{
		"vendor/PrusaResearch.ini": profiles,
		"PrusaSlicer.ini":          []byte("[vendor:PrusaResearch]\nmodel:XL2IS = 0.4\n"),
		"gcode.mjs":                previewParser,
	} {
		if err = os.WriteFile(filepath.Join(assets, name), data, 0600); err != nil {
			return nil, err
		}
	}
	return &Engine{slicer: slicer, node: node, assets: assets, identity: Identity{
		Version: engineVersion, SlicerSHA256: digest, ProfileSHA256: sum(profiles),
		PreviewSHA256: sum(previewParser), Printer: printer, Process: process,
	}}, nil
}

func (e *Engine) Identity() Identity { return e.identity }

// Both preflight and preview are computed by the Electron parser from the
// exact published G-code. Typed batches use JSON arrays on the wire.
const previewScript = `
import { readFileSync } from 'node:fs';
import { pathToFileURL } from 'node:url';
const [parser, input] = process.argv.slice(1);
const { parseGcode } = await import(pathToFileURL(parser).href);
console.log(JSON.stringify(parseGcode(readFileSync(input, 'utf8')),
  (_, value) => ArrayBuffer.isView(value) ? Array.from(value) : value));`

func (e *Engine) Run(ctx context.Context, dir string, slots []Slot, required [2]bool) (*Stats, error) {
	dataDir := filepath.Join(dir, "profiles")
	if err := os.MkdirAll(filepath.Join(dataDir, "vendor"), 0700); err != nil {
		return nil, err
	}
	for _, file := range []string{"vendor/PrusaResearch.ini", "PrusaSlicer.ini"} {
		raw, err := os.ReadFile(filepath.Join(e.assets, file))
		if err != nil {
			return nil, err
		}
		if err = os.WriteFile(filepath.Join(dataDir, file), raw, 0600); err != nil {
			return nil, err
		}
	}
	gcode := filepath.Join(dir, "job.gcode")
	args := []string{"--datadir", dataDir, "--printer-profile", printer, "--print-profile", process}
	colors := []string{}
	for _, slot := range slots {
		args = append(args, "--material-profile", materials[slot.Material])
		colors = append(colors, slot.Color)
	}
	args = append(args, "--filament-colour", strings.Join(colors, ";"), "--binary-gcode=0", "--dont-arrange",
		"--export-gcode", "--output", gcode, filepath.Join(dir, "model.3mf"))
	command := exec.CommandContext(ctx, e.slicer, args...)
	command.Dir = dir
	command.Env = []string{"HOME=" + dir, "TMPDIR=" + dir, "LANG=C", "LC_ALL=C"}
	if err := command.Run(); err != nil {
		return nil, errors.New("slicer_failed")
	}
	if _, size, err := inspectFile(gcode, maxGcode); err != nil || size == 0 {
		return nil, errors.New("gcode_unavailable")
	}
	command = exec.CommandContext(ctx, e.node, "--max-old-space-size=256", "--input-type=module", "-e",
		previewScript, filepath.Join(e.assets, "gcode.mjs"), gcode)
	command.Dir = dir
	command.Env = []string{"HOME=" + dir, "TMPDIR=" + dir}
	var output boundedBuffer
	output.limit = maxPreview
	command.Stdout = &output
	if err := command.Run(); err != nil {
		return nil, errors.New("preview_failed")
	}
	var decoded struct {
		Stats   *Stats          `json:"stats"`
		Preview json.RawMessage `json:"preview"`
	}
	if json.Unmarshal(output.data.Bytes(), &decoded) != nil ||
		!preflight(decoded.Stats, slots, required) || len(decoded.Preview) < 2 {
		return nil, errors.New("preflight_rejected")
	}
	if err := os.WriteFile(filepath.Join(dir, "preview.json"), decoded.Preview, 0600); err != nil {
		return nil, err
	}
	return decoded.Stats, nil
}

func preflight(report *Stats, slots []Slot, required [2]bool) bool {
	if report == nil || report.PrinterModel != printerID ||
		report.PrinterProfile != printer || report.ProcessProfile != process || report.Layers <= 0 ||
		len(report.FilamentProfiles) < len(slots) || len(report.FilamentColours) < len(slots) ||
		len(report.BoundsMm.Min) != 3 || len(report.BoundsMm.Max) != 3 {
		return false
	}
	for axis, min := range report.BoundsMm.Min {
		max := report.BoundsMm.Max[axis]
		if min == nil || max == nil || *min < 0 || *max > 360 || *min > *max {
			return false
		}
	}
	for i, slot := range slots {
		if report.FilamentProfiles[i] != materials[slot.Material] ||
			!strings.EqualFold(report.FilamentColours[i], slot.Color) {
			return false
		}
	}
	for _, tool := range report.Tools {
		if tool.Tool >= 0 && tool.Tool < len(required) && tool.ModelExtrusionMm > 0 {
			required[tool.Tool] = false
		}
	}
	return !required[0] && !required[1]
}

type boundedBuffer struct {
	data  bytes.Buffer
	limit int
}

func (b *boundedBuffer) Write(data []byte) (int, error) {
	if len(data) > b.limit-b.data.Len() {
		return 0, errors.New("output limit exceeded")
	}
	return b.data.Write(data)
}

func sum(data []byte) string { return fmt.Sprintf("sha256:%x", sha256.Sum256(data)) }

func inspectFile(path string, limit int64) (string, int64, error) {
	file, err := os.Open(path)
	if err != nil {
		return "", 0, err
	}
	defer file.Close()
	hasher := sha256.New()
	size, err := io.Copy(hasher, io.LimitReader(file, limit+1))
	if err != nil || size > limit {
		return "", 0, errors.New("file exceeds limit or is unreadable")
	}
	return fmt.Sprintf("sha256:%x", hasher.Sum(nil)), size, nil
}

func readBounded(path string, limit int64) ([]byte, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	raw, err := io.ReadAll(io.LimitReader(file, limit+1))
	if err != nil || int64(len(raw)) > limit {
		return nil, errors.New("file exceeds limit or is unreadable")
	}
	return raw, nil
}
