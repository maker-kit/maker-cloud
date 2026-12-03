package fdm

import (
	"archive/zip"
	"bytes"
	"errors"
	"io"
	"regexp"
	"strconv"
)

const MaxInput = 16 << 20
const maxExpanded = 48 << 20
const ModelMIME = "model/3mf"

var errModel = errors.New("invalid_3mf")

const xmlHeader = "<?xml version=\"1.0\" encoding=\"UTF-8\"?>\n"
const contentTypes = xmlHeader + "<Types xmlns=\"http://schemas.openxmlformats.org/package/2006/content-types\"><Default Extension=\"rels\" ContentType=\"application/vnd.openxmlformats-package.relationships+xml\"/><Default Extension=\"model\" ContentType=\"application/vnd.ms-package.3dmanufacturing-3dmodel+xml\"/></Types>"
const relationships = xmlHeader + "<Relationships xmlns=\"http://schemas.openxmlformats.org/package/2006/relationships\"><Relationship Target=\"/3D/3dmodel.model\" Id=\"rel-1\" Type=\"http://schemas.microsoft.com/3dmanufacturing/2013/01/3dmodel\"/></Relationships>"
const modelHead = xmlHeader + "<model unit=\"millimeter\" xml:lang=\"en-US\" xmlns=\"http://schemas.microsoft.com/3dmanufacturing/core/2015/02\" xmlns:slic3rpe=\"http://schemas.slic3r.org/3mf/2017/06\">\n<metadata name=\"slic3rpe:Version3mf\">1</metadata>\n<resources><object id=\"1\" type=\"model\"><mesh><vertices>"
const modelTail = "</triangles></mesh></object></resources><build><item objectid=\"1\" transform=\"1 0 0 0 1 0 0 0 1 0 0 0\"/></build></model>"
const configHead = xmlHeader + "<config>\n <object id=\"1\" instances_count=\"1\">\n  <metadata type=\"object\" key=\"name\" value=\"cavo-fdm\"/>\n"
const configTail = "\n </object>\n</config>\n"

var vertex = regexp.MustCompile("^<vertex x=\"(-?[0-9]{1,4}\\.[0-9]{4})\" y=\"(-?[0-9]{1,4}\\.[0-9]{4})\" z=\"(-?[0-9]{1,4}\\.[0-9]{4})\"/>")
var triangle = regexp.MustCompile("^<triangle v1=\"([0-9]{1,7})\" v2=\"([0-9]{1,7})\" v3=\"([0-9]{1,7})\"/>")
var volume = regexp.MustCompile("^  <volume firstid=\"([0-9]{1,7})\" lastid=\"([0-9]{1,7})\">\n   <metadata type=\"volume\" key=\"name\" value=\"part-([1-8])\"/>\n   <metadata type=\"volume\" key=\"volume_type\" value=\"ModelPart\"/>\n   <metadata type=\"volume\" key=\"extruder\" value=\"([12])\"/>\n  </volume>")

// Read only the placement-only package emitted by Electron. In particular,
// printer/process configuration, custom commands and relationships other than
// the fixed local model are excluded. Repack before passing bytes to the engine.
func normalizeModel(raw []byte, output io.Writer) ([2]bool, error) {
	var slots [2]bool
	names := []string{"[Content_Types].xml", "_rels/.rels", "3D/3dmodel.model", "Metadata/Slic3r_PE_model.config"}
	input, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
	if err != nil || len(input.File) != len(names) {
		return slots, errModel
	}
	files := make(map[string][]byte, len(names))
	for _, entry := range input.File {
		if len(entry.Name) > 64 || files[entry.Name] != nil || !entry.Mode().IsRegular() ||
			entry.UncompressedSize64 > maxExpanded {
			return slots, errModel
		}
		switch entry.Name {
		case names[0], names[1], names[2], names[3]:
		default:
			return slots, errModel
		}
		if entry.Name != names[2] && entry.UncompressedSize64 > 8192 {
			return slots, errModel
		}
		reader, err := entry.Open()
		if err != nil {
			return slots, errModel
		}
		data, err := io.ReadAll(io.LimitReader(reader, int64(entry.UncompressedSize64)+1))
		reader.Close()
		if err != nil || uint64(len(data)) != entry.UncompressedSize64 {
			return slots, errModel
		}
		files[entry.Name] = data
	}
	if string(files[names[0]]) != contentTypes || string(files[names[1]]) != relationships {
		return slots, errModel
	}
	model, ok := inner(files[names[2]], modelHead, modelTail)
	if !ok {
		return slots, errModel
	}
	vertices, triangles, ok := bytes.Cut(model, []byte("</vertices><triangles>"))
	if !ok {
		return slots, errModel
	}
	vertexCount, err := scanElements(vertices, vertex, 400000, func(fields [][]byte, _ int) bool {
		for _, field := range fields {
			value, err := strconv.ParseFloat(string(field), 64)
			if err != nil || value < 0 || value > 360 {
				return false
			}
		}
		return true
	})
	if err != nil {
		return slots, err
	}
	triangleCount, err := scanElements(triangles, triangle, 600000, func(fields [][]byte, _ int) bool {
		a, b, c := decimal(fields[0]), decimal(fields[1]), decimal(fields[2])
		return a < vertexCount && b < vertexCount && c < vertexCount && a != b && a != c && b != c
	})
	if err != nil {
		return slots, err
	}
	config, ok := inner(files[names[3]], configHead, configTail)
	if !ok {
		return slots, errModel
	}
	next := 0
	for part := 1; len(config) > 0; part++ {
		fields := volume.FindSubmatch(config)
		if len(fields) == 0 || part > 8 || decimal(fields[3]) != part {
			return slots, errModel
		}
		first, last := decimal(fields[1]), decimal(fields[2])
		if first != next || last < first || last >= triangleCount {
			return slots, errModel
		}
		slots[decimal(fields[4])-1] = true
		next = last + 1
		config = config[len(fields[0]):]
		if len(config) > 0 {
			if config[0] != '\n' || len(config) == 1 {
				return slots, errModel
			}
			config = config[1:]
		}
	}
	if next != triangleCount {
		return slots, errModel
	}
	writer := zip.NewWriter(output)
	for _, name := range names {
		member, err := writer.CreateHeader(&zip.FileHeader{Name: name, Method: zip.Store})
		if err != nil {
			return slots, err
		}
		if _, err = member.Write(files[name]); err != nil {
			return slots, err
		}
	}
	return slots, writer.Close()
}

func inner(data []byte, prefix, suffix string) ([]byte, bool) {
	if len(data) < len(prefix)+len(suffix) || !bytes.HasPrefix(data, []byte(prefix)) ||
		!bytes.HasSuffix(data, []byte(suffix)) {
		return nil, false
	}
	return data[len(prefix) : len(data)-len(suffix)], true
}

func scanElements(content []byte, pattern *regexp.Regexp, maximum int, validate func([][]byte, int) bool) (int, error) {
	count := 0
	for len(content) > 0 {
		fields := pattern.FindSubmatch(content)
		if len(fields) == 0 || count == maximum || !validate(fields[1:], count) {
			return 0, errModel
		}
		content = content[len(fields[0]):]
		count++
	}
	if count == 0 {
		return 0, errModel
	}
	return count, nil
}

func decimal(raw []byte) int {
	value, _ := strconv.Atoi(string(raw))
	return value
}
