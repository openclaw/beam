package receiver

import (
	"bytes"
	"context"
	"encoding/json"
	"image/png"
	"slices"

	"github.com/openclaw/beam/internal/bundle"
	"github.com/openclaw/beam/internal/packet"
)

const screenshotContentType = "application/vnd.openclaw.beam.screenshot+json"
const attachmentsContentType = "application/vnd.openclaw.beam.attachments+json"

type presentation struct {
	contentType string
	digest      string
}

type documentUpload struct {
	Name string `json:"name"`
	PDF  []byte `json:"pdf"`
}

type screenshotUpload struct {
	Packet   string          `json:"packet"`
	Name     string          `json:"name"`
	PNG      []byte          `json:"png"`
	Document *documentUpload `json:"document,omitempty"`
}

func namedDigest(file bundle.NamedFile) string {
	return packet.Digest(append([]byte(file.Name+"\x00"), file.Data...))
}

func (c *Client) shareBundle(ctx context.Context, archive []byte, selectedID string) (Publication, error) {
	b, err := bundle.Read(archive)
	if err != nil {
		return Publication{}, err
	}
	p := b.Reviewed.Packet
	if b.Reviewed.WireVersion != p.Version {
		return Publication{}, failure("review_v2_packet_first", "never")
	}
	if selectedID != "" && selectedID != p.BeamID {
		return Publication{}, failure("beam_id_mismatch", "never")
	}
	image, doc, ok := b.ScreenshotFiles()
	if !ok {
		return Publication{}, failure("one_png_bundle_required", "never")
	}
	cfg, err := png.DecodeConfig(bytes.NewReader(image.Data))
	if err != nil || uint64(cfg.Width)*uint64(cfg.Height) > 16_777_216 || !bytes.HasSuffix(image.Data, []byte("\x00\x00\x00\x00IEND\xae\x42\x60\x82")) {
		return Publication{}, failure("invalid_screenshot", "never")
	}
	capability, unsupported := "publishScreenshot", "screenshot_unsupported"
	if doc.Data != nil {
		capability, unsupported = "publishAttachments", "attachments_unsupported"
	}
	if c.legacy {
		return Publication{}, failure(unsupported, "never")
	}
	caps, err := c.Capabilities(ctx)
	if err != nil {
		return Publication{}, err
	}
	if err := require(caps, "publish"); err != nil {
		return Publication{}, err
	}
	if !slices.Contains(caps.PacketVersions, b.Reviewed.WireVersion) {
		return Publication{}, failure("unsupported_packet_version", "never")
	}
	if !slices.Contains(caps.Operations, capability) || caps.MaxScreenshotBytes <= 0 ||
		(doc.Data != nil && (caps.MaxDocumentBytes <= 0 || caps.MaxAttachmentBytes <= 0)) {
		return Publication{}, failure(unsupported, "never")
	}
	if len(image.Data) > caps.MaxScreenshotBytes || len(b.Reviewed.Raw) > caps.MaxBodyBytes ||
		(doc.Data != nil && (len(doc.Data) > caps.MaxDocumentBytes || len(image.Data)+len(doc.Data) > caps.MaxAttachmentBytes)) {
		return Publication{}, failure("too_large", "never")
	}
	upload := screenshotUpload{Packet: string(b.Reviewed.Raw), Name: image.Name, PNG: image.Data}
	media := presentation{contentType: screenshotContentType, digest: namedDigest(image)}
	if doc.Data != nil {
		upload.Document = &documentUpload{Name: doc.Name, PDF: doc.Data}
		// Canonical role order keeps reordered selections on the same revision and replay body.
		media.contentType = attachmentsContentType
		media.digest = packet.Digest([]byte("beam-attachments-v1\x00" + media.digest + "\x00" + namedDigest(doc)))
	}
	body, err := json.Marshal(upload)
	if err != nil {
		return Publication{}, err
	}
	return c.publish(ctx, p.BeamID, body, b.Manifest.PacketDigest, media, false)
}
