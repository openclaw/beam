package receiver

import (
	"bytes"
	"encoding/json"
	"image"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/openclaw/beam/internal/bundle"
	"github.com/openclaw/beam/internal/packet"
)

func TestShareReviewedPresentation(t *testing.T) {
	t.Run("PNG", func(t *testing.T) { testSharePresentation(t, false, 2) })
	t.Run("PNG and PDF", func(t *testing.T) { testSharePresentation(t, true, 2) })
	t.Run("v3 goal with PNG and PDF", func(t *testing.T) { testSharePresentation(t, true, 3) })
}

func testSharePresentation(t *testing.T, withPDF bool, version int) {
	dir := t.TempDir()
	raw := fixture(t)
	if version == 3 {
		raw = bytes.Replace(raw, []byte(`"version":2`), []byte(`"version":3,"goal":{"objective":"keep the fixture","status":"paused","tokensUsed":1}`), 1)
	}
	raw = append(raw, '\n')
	var pngBytes bytes.Buffer
	if err := png.Encode(&pngBytes, image.NewRGBA(image.Rect(0, 0, 2, 2))); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "review.png")
	if err := os.WriteFile(file, append(bytes.Clone(pngBytes.Bytes()), []byte("private trailer")...), 0600); err != nil {
		t.Fatal(err)
	}
	opts := bundle.CreateOptions{Paths: []string{file}, StripPNGMetadata: true}
	doc := []byte("%PDF-1.7\n% reviewed café\n%%EOF\n")
	docName := "résumé.pdf"
	wantContentType, operation := screenshotContentType, "publishScreenshot"
	wantDigest := packet.Digest(append([]byte("review.png\x00"), pngBytes.Bytes()...))
	if withPDF {
		docPath := filepath.Join(dir, docName)
		if err := os.WriteFile(docPath, doc, 0600); err != nil {
			t.Fatal(err)
		}
		opts.Paths = append([]string{docPath}, file)
		wantContentType, operation = attachmentsContentType, "publishAttachments"
		docDigest := packet.Digest(append([]byte(docName+"\x00"), doc...))
		wantDigest = packet.Digest([]byte("beam-attachments-v1\x00" + wantDigest + "\x00" + docDigest))
	}
	archive, _, err := bundle.Create(raw, opts)
	if err != nil {
		t.Fatal(err)
	}
	var writes, removals int
	var head *Publication
	supported := false
	loseReply := true
	var recordedKey string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case v2Path + "/capabilities":
			versions := []int{2}
			ops := []string{"publish"}
			if supported {
				versions = append(versions, 3)
			}
			if supported || version == 3 {
				ops = append(ops, operation)
			}
			json.NewEncoder(w).Encode(Capabilities{Protocol: 2, PacketVersions: versions, MaxBodyBytes: packet.MaxBytes, MaxScreenshotBytes: pngBytes.Len(), MaxDocumentBytes: len(doc), MaxAttachmentBytes: pngBytes.Len() + len(doc), Operations: ops})
		case v2Path + "/snapshots/" + fixtureID + "/head":
			if head == nil {
				w.WriteHeader(404)
				return
			}
			json.NewEncoder(w).Encode(head)
		case v2Path + "/snapshots/" + fixtureID:
			if r.Header.Get("Content-Type") != wantContentType {
				if head == nil || r.Header.Get("If-Match") != head.Revision {
					t.Error("text-only replacement needs the current revision")
				}
				head.PresentationDigest = ""
				head.Revision = `"2"`
				removals++
				json.NewEncoder(w).Encode(head)
				return
			}
			writes++
			if r.Method != "PUT" || r.Header.Get("Content-Type") != wantContentType || r.Header.Get("If-None-Match") != "*" {
				t.Errorf("unexpected rich PUT")
			}
			var envelope struct {
				Packet, Name string
				PNG          []byte
				Document     *struct {
					Name string
					PDF  []byte
				}
			}
			if err := json.NewDecoder(r.Body).Decode(&envelope); err != nil || envelope.Packet != string(raw) || envelope.Name != "review.png" || !bytes.Equal(envelope.PNG, pngBytes.Bytes()) {
				t.Errorf("changed screenshot or packet")
			}
			if withPDF {
				if envelope.Document == nil || envelope.Document.Name != docName || !bytes.Equal(envelope.Document.PDF, doc) {
					t.Error("changed or missing reviewed PDF")
				}
			} else if envelope.Document != nil {
				t.Error("single PNG envelope unexpectedly contains a document")
			}
			key := r.Header.Get("Idempotency-Key")
			if recordedKey != "" && recordedKey != key {
				t.Error("replay changed request id")
			}
			recordedKey = key
			head = &Publication{BeamID: fixtureID, PublicationID: "one", Revision: `"1"`, State: "writable", Digest: packet.Digest(raw), PresentationDigest: wantDigest, Disposition: "applied", URL: "/beam/review", APIURL: v2Path + "/publications/one"}
			if loseReply {
				loseReply = false
				w.Header().Set("Content-Length", "100")
				w.Write([]byte("{"))
				return
			}
			json.NewEncoder(w).Encode(head)
		default:
			t.Errorf("unexpected path %s", r.URL.Path)
			w.WriteHeader(404)
		}
	}))
	defer srv.Close()
	run := func() (int, error) {
		var out bytes.Buffer
		return Run(t.Context(), "share", []string{"-", "--to", srv.URL, "--state", filepath.Join(dir, "state.sqlite"), "--json"}, bytes.NewReader(archive), &out, &out)
	}
	if code, _ := run(); code != 3 || writes != 0 {
		t.Fatalf("unsupported receiver: exit=%d writes=%d", code, writes)
	}
	supported = true
	if code, _ := run(); code == 0 {
		t.Fatal("lost acknowledgement reported success")
	}
	if withPDF {
		opts.Paths[0], opts.Paths[1] = opts.Paths[1], opts.Paths[0]
		archive, _, err = bundle.Create(raw, opts)
		if err != nil {
			t.Fatal(err)
		}
	}
	if code, err := run(); err != nil || code != 0 || writes != 2 {
		t.Fatalf("retry: %d %v writes=%d", code, err, writes)
	}
	if code, err := run(); err != nil || code != 0 || writes != 2 {
		t.Fatalf("unchanged: %d %v writes=%d", code, err, writes)
	}
	client, err := New(Config{Endpoint: srv.URL, StatePath: filepath.Join(dir, "state.sqlite"), HTTPClient: srv.Client()})
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	caps, err := client.Capabilities(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	retained, err := client.sharePacket(t.Context(), caps, raw, true)
	if err != nil || retained.PresentationDigest != wantDigest || removals != 0 {
		t.Fatal("handoff changed the existing preview", err)
	}
	result, err := client.Share(t.Context(), raw)
	if err != nil || result.PresentationDigest != "" || removals != 1 {
		t.Fatal("text-only share did not remove the screenshot", err)
	}
}

func TestLegacyBundleCanBePreviewedButRequiresReviewBeforeShare(t *testing.T) {
	raw := bytes.Replace(fixture(t), []byte(`"version":2`), []byte(`"version":1,"hookEvent":"stop"`), 1)
	var picture bytes.Buffer
	if err := png.Encode(&picture, image.NewRGBA(image.Rect(0, 0, 2, 2))); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	imagePath := filepath.Join(dir, "preview.png")
	if err := os.WriteFile(imagePath, picture.Bytes(), 0600); err != nil {
		t.Fatal(err)
	}
	archive, info, err := bundle.Create(raw, bundle.CreateOptions{Paths: []string{imagePath}})
	if err != nil || info.Manifest.PacketDigest != packet.Digest(raw) {
		t.Fatalf("creating legacy bundle: %v", err)
	}
	b, err := bundle.Read(archive)
	if err != nil {
		t.Fatal(err)
	}
	preview, err := b.Preview()
	if err != nil || !bytes.Contains(preview, []byte("reviewed context")) {
		t.Fatalf("previewing legacy bundle: %v", err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("unreviewed v1 publication contacted receiver: %s", r.URL.Path)
		w.WriteHeader(http.StatusBadRequest)
	}))
	defer srv.Close()
	var out bytes.Buffer
	code, err := Run(t.Context(), "share", []string{"-", "--to", srv.URL, "--state", filepath.Join(dir, "state.sqlite"), "--json"}, bytes.NewReader(archive), &out, &out)
	var result struct{ Error struct{ Code string } }
	if err != nil || code != 2 || json.Unmarshal(out.Bytes(), &result) != nil || result.Error.Code != "review_v2_packet_first" {
		t.Fatalf("share: exit=%d error=%v output=%s", code, err, out.Bytes())
	}
}

func TestShareBundleRejectsIncompleteSelection(t *testing.T) {
	raw := fixture(t)
	var picture bytes.Buffer
	if err := png.Encode(&picture, image.NewRGBA(image.Rect(0, 0, 2, 2))); err != nil {
		t.Fatal(err)
	}
	doc := []byte("%PDF-1.7\nreviewed\n%%EOF")
	dir := t.TempDir()
	for name, data := range map[string][]byte{"image.png": picture.Bytes(), "brief.pdf": doc, "notes.txt": []byte("notes")} {
		if err := os.WriteFile(filepath.Join(dir, name), data, 0600); err != nil {
			t.Fatal(err)
		}
	}
	pair := []string{"image.png", "brief.pdf"}
	for _, tc := range []struct {
		name   string
		files  []string
		change func(*Capabilities)
		code   string
	}{
		{"missing PNG", []string{"brief.pdf"}, nil, "one_png_bundle_required"},
		{"extra file", append(pair, "notes.txt"), nil, "one_png_bundle_required"},
		{"duplicate PNG", []string{"image.png", "image.png"}, nil, "one_png_bundle_required"},
		{"duplicate PDF", append(pair, "brief.pdf"), nil, "one_png_bundle_required"},
		{"text alongside PNG", []string{"image.png", "notes.txt"}, nil, "one_png_bundle_required"},
		{"screenshot-only receiver", pair, func(c *Capabilities) { c.Operations = []string{"publish", "publishScreenshot"} }, "attachments_unsupported"},
		{"missing image limit", pair, func(c *Capabilities) { c.MaxScreenshotBytes = 0 }, "attachments_unsupported"},
		{"missing document limit", pair, func(c *Capabilities) { c.MaxDocumentBytes = 0 }, "attachments_unsupported"},
		{"missing combined limit", pair, func(c *Capabilities) { c.MaxAttachmentBytes = 0 }, "attachments_unsupported"},
		{"packet too large", pair, func(c *Capabilities) { c.MaxBodyBytes-- }, "too_large"},
		{"image too large", pair, func(c *Capabilities) { c.MaxScreenshotBytes-- }, "too_large"},
		{"document too large", pair, func(c *Capabilities) { c.MaxDocumentBytes-- }, "too_large"},
		{"pair too large", pair, func(c *Capabilities) { c.MaxAttachmentBytes-- }, "too_large"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var files []string
			for _, name := range tc.files {
				files = append(files, filepath.Join(dir, name))
			}
			archive, _, err := bundle.Create(raw, bundle.CreateOptions{Paths: files})
			if err != nil {
				t.Fatal(err)
			}
			caps := Capabilities{Protocol: 2, PacketVersions: []int{2}, Operations: []string{"publish", "publishAttachments"}, MaxBodyBytes: len(raw), MaxScreenshotBytes: picture.Len(), MaxDocumentBytes: len(doc), MaxAttachmentBytes: picture.Len() + len(doc)}
			if tc.change != nil {
				tc.change(&caps)
			}
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if tc.change == nil || r.Method != "GET" || r.URL.Path != v2Path+"/capabilities" {
					t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
				}
				json.NewEncoder(w).Encode(caps)
			}))
			defer srv.Close()
			var out bytes.Buffer
			code, err := Run(t.Context(), "share", []string{"-", "--to", srv.URL, "--state", filepath.Join(dir, "unused.sqlite"), "--json"}, bytes.NewReader(archive), &out, &out)
			var result struct{ Error struct{ Code string } }
			if err != nil || code == 0 || json.Unmarshal(out.Bytes(), &result) != nil || result.Error.Code != tc.code {
				t.Fatalf("expected %s, got exit %d, error %v, output %s", tc.code, code, err, out.Bytes())
			}
		})
	}
}
