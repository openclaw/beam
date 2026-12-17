// Package sink prepares reviewed artifacts for publication to an explicit destination.
package sink

import (
	"bytes"
	"encoding/json"
	"fmt"
	"path"
	"regexp"
	"strings"

	"github.com/openclaw/beam/internal/bundle"
	"github.com/openclaw/beam/internal/packet"
	"github.com/openclaw/beam/internal/traceexport"
)

type File struct {
	Path      string `json:"path"`
	Name      string `json:"name,omitempty"`
	MediaType string `json:"mediaType"`
	Bytes     int    `json:"bytes"`
	Digest    string `json:"digest"`
	data      []byte
}

type Plan struct {
	Format        string `json:"format"`
	FormatVersion int    `json:"formatVersion"`
	Version       int    `json:"version"`
	Sink          string `json:"sink"`
	Destination   string `json:"destination"`
	InputDigest   string `json:"inputDigest"`
	PacketDigest  string `json:"packetDigest"`
	Files         []File `json:"files"`
	PlanDigest    string `json:"planDigest,omitempty"`
}

type Selection struct {
	Viewer        string
	Trace         traceexport.Options
	IncludePacket bool
	Assets        []string
}

const repoComponent = `[A-Za-z0-9_](?:[A-Za-z0-9_.-]{0,94}[A-Za-z0-9_])?`

var datasetName = regexp.MustCompile("^" + repoComponent + "/" + repoComponent + "$")

type hfDataset struct {
	name   string
	python string
}

func openHF(name string, runtime Runtime) (Sink, error) {
	if !datasetName.MatchString(name) || strings.Contains(name, "--") || strings.Contains(name, "..") ||
		strings.HasSuffix(name, ".git") {
		return nil, fmt.Errorf("choose --to hf:OWNER/DATASET")
	}
	return hfDataset{name: name, python: runtime.HFPython}, nil
}

func (h hfDataset) Plan(raw []byte, selection Selection) (Plan, error) {
	var reviewed packet.Reviewed
	var archive *bundle.Bundle
	var err error
	if bytes.HasPrefix(raw, []byte("PK\x03\x04")) {
		archive, err = bundle.Read(raw)
		if err == nil {
			reviewed = archive.Reviewed
		}
	} else {
		reviewed, err = packet.ReadReviewed(raw)
	}
	if err != nil {
		return Plan{}, err
	}
	trace, err := traceexport.Marshal(reviewed, selection.Trace)
	if err != nil {
		return Plan{}, err
	}
	p := Plan{Version: 1, Sink: "hf", Format: "hf-sts", FormatVersion: 1, Destination: h.name, InputDigest: packet.Digest(raw), PacketDigest: packet.Digest(reviewed.Raw)}
	p.add("traces", ".jsonl", "", "application/x-ndjson", trace)
	if selection.Viewer != "" {
		if selection.Viewer != "parquet" {
			return Plan{}, fmt.Errorf("choose --viewer parquet for a Hugging Face Data Studio row")
		}
		data, err := viewerParquet(p.Files[0])
		if err != nil {
			return Plan{}, err
		}
		// A reviewed trace owns one viewer row. Same path with different writer
		// bytes is a conflict, so future encoders cannot silently duplicate it.
		p.addFile("viewer/"+strings.TrimPrefix(p.Files[0].Digest, "sha256:")+".parquet",
			"", "application/vnd.apache.parquet", data, packet.Digest(data))
	}
	if selection.IncludePacket {
		p.add("packets", ".beam.json", "", "application/json", reviewed.Raw)
	}
	wanted := make(map[string]bool, len(selection.Assets))
	for _, member := range selection.Assets {
		if wanted[member] {
			return Plan{}, fmt.Errorf("duplicate --asset %q", member)
		}
		wanted[member] = true
	}
	if archive != nil {
		// Archive order and verified member paths distinguish duplicate display names.
		for index, asset := range archive.Manifest.Assets {
			if wanted[asset.Path] {
				delete(wanted, asset.Path)
				p.add("assets", "/"+path.Base(asset.Path), asset.Name, asset.MediaType, archive.AssetBytes(index))
			}
		}
	}
	if len(wanted) != 0 {
		return Plan{}, fmt.Errorf("--asset requires a verified bundle member path from beam bundle inspect")
	}
	// The digest binds destination, exact content and selected names. It excludes
	// its own field and the local paths used to read the review artifacts.
	manifest, err := json.Marshal(p)
	if err != nil {
		return Plan{}, err
	}
	p.PlanDigest = packet.Digest(manifest)
	if len(p.Files) > 1 {
		p.add("manifests", ".json", "", "application/json", manifest)
	}
	return p, nil
}

func (p *Plan) add(dir, suffix, name, mediaType string, data []byte) {
	digest := packet.Digest(data)
	p.addFile(dir+"/"+strings.TrimPrefix(digest, "sha256:")+suffix, name, mediaType, data, digest)
}

func (p *Plan) addFile(remotePath, name, mediaType string, data []byte, digest string) {
	p.Files = append(p.Files, File{Path: remotePath, Name: name, MediaType: mediaType, Bytes: len(data), Digest: digest, data: data})
}
