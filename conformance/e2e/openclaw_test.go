//go:build beam_openclaw

package e2e

import (
	"bytes"
	"context"
	"encoding/json"
	"image"
	"image/png"
	"io"
	"mime"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	beampacket "github.com/openclaw/beam/internal/packet"
)

func TestOpenClawPublishReleaseRestart(t *testing.T) {
	c := newCLI(t)
	models := new(modelCalls)
	model := httptest.NewServer(models)
	defer model.Close()
	g := newGateway(t, c, model.URL)
	g.enableBeam(t)
	g.start(t)
	var receipts gatewayReceipts
	a := g.proxy(t, "publisher@example.test", "192.0.2.10", &receipts)
	b := g.proxy(t, "teammate@example.test", "192.0.2.11", nil)
	packet := c.reviewed(t)
	file := filepath.Join(c.dir, "reviewed.beam.json")
	if err := os.WriteFile(file, packet, 0600); err != nil {
		t.Fatal(err)
	}
	db := filepath.Join(c.dir, "publisher.sqlite")
	var pub struct {
		PublicationID, APIURL, Revision, Digest string
		CanRelease                              bool
	}
	machineResult(t, c.run(t, nil, "share", file, "--to", a.URL, "--state", db, "--json"), &pub)
	if !pub.CanRelease || pub.PublicationID == "" || pub.Revision == "" || pub.Digest == "" {
		t.Fatalf("publisher receipt missing publication authority: %+v", pub)
	}
	link, err := url.Parse(pub.APIURL)
	if err != nil {
		t.Fatal(err)
	}
	machinePath := link.EscapedPath()
	// Staff can share access to this synthetic publication, but only the
	// verified original publisher may release it.
	body, _ := json.Marshal(map[string]string{"digest": pub.Digest})
	request, err := http.NewRequestWithContext(t.Context(), "POST", b.URL+machinePath+"/release", bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("If-Match", pub.Revision)
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Idempotency-Key", "10000000-0000-4000-8000-000000000001")
	res, err := b.Client().Do(request)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusForbidden && res.StatusCode != http.StatusNotFound {
		t.Fatalf("second person's release returned %d", res.StatusCode)
	}
	receipts.dropRelease.Store(true)
	_, _, _ = c.command(t, nil, "handoff", file, "--to", a.URL, "--state", db, "--json")
	if receipts.dropRelease.Load() {
		t.Fatal("did not reach a committed release response")
	}
	c.run(t, nil, "handoff", file, "--to", a.URL, "--state", db, "--json")
	other := filepath.Join(c.dir, "recipient.sqlite")
	pulled := filepath.Join(c.dir, "pulled.beam.json")
	c.run(t, nil, "pull", b.URL+machinePath, "--endpoint", b.URL, "--state", other, "--out", pulled)
	got, err := os.ReadFile(pulled)
	if err != nil || !bytes.Equal(got, packet) {
		t.Fatalf("new recipient did not receive the reviewed bytes: %v", err)
	}
	var dest struct{ State, Reference string }
	resolve := func() {
		machineResult(t, c.run(t, nil, "resolve", b.URL+machinePath, "--endpoint", b.URL, "--state", other, "--json"), &dest)
	}
	resolve()
	if dest.State != "released_unbound" || len(models.seen()) != 0 {
		t.Fatalf("release or read created a turn or destination: %+v", dest)
	}
	const requestID = "10000000-0000-4000-8000-000000000002"
	args := []string{"continue", a.URL + machinePath, "--endpoint", a.URL, "--state", db, "--message", "Answer the synthetic fixture question", "--request-id", requestID, "--json"}
	receipts.dropContinuation.Store(true)
	if _, _, err := c.command(t, nil, args...); err == nil || receipts.dropContinuation.Load() {
		t.Fatal("expected an unreadable outward receipt after the Gateway accepted the continuation")
	}
	for range 2 {
		var receipt struct{ RequestID, State string }
		machineResult(t, c.run(t, nil, args...), &receipt)
		if receipt.RequestID != requestID || (receipt.State != "accepted" && receipt.State != "completed") {
			t.Fatalf("same-UUID recovery returned an unexpected receipt: %+v", receipt)
		}
	}
	if receipts.sendPosts.Load() != 1 || receipts.statusReads.Load() != 2 {
		t.Fatalf("expected one continuation POST and two receipt GETs, got %d and %d", receipts.sendPosts.Load(), receipts.statusReads.Load())
	}
	wait, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	for len(models.seen()) == 0 && wait.Err() == nil {
		select {
		case <-wait.Done():
		case <-time.After(100 * time.Millisecond):
		}
	}
	requests := models.seen()
	if len(requests) != 1 || !bytes.Contains(requests[0], []byte(sourceMarker)) {
		t.Fatalf("replayed instruction produced %d model requests or lost source context", len(requests))
	}
	resolve()
	if dest.State != "ready" || dest.Reference == "" {
		t.Fatalf("destination receipt: %+v", dest)
	}
	ref := dest.Reference
	g.stop()
	g.start(t)
	resolve()
	if dest.State != "ready" || dest.Reference != ref || len(models.seen()) != 1 {
		t.Fatalf("restart changed bound destination or resent the instruction: %+v", dest)
	}
}

func TestOpenClawScreenshotShare(t *testing.T) {
	testOpenClawMediaShare(t, false)
}

func TestOpenClawAttachmentShare(t *testing.T) {
	testOpenClawMediaShare(t, true)
}

const fixtureDocumentName = "review café.pdf"

type mediaFixture struct {
	png, pdf     []byte
	documentPath string
}

func reviewedMediaBundle(t *testing.T, c cli, packetPath string, withDocument bool) mediaFixture {
	t.Helper()
	// A stored grayscale PNG leaves room for a PDF below 512 KiB at the exact 704 KiB aggregate.
	var picture bytes.Buffer
	enc := png.Encoder{CompressionLevel: png.NoCompression}
	if err := enc.Encode(&picture, image.NewGray(image.Rect(0, 0, 512, 512))); err != nil {
		t.Fatal(err)
	}
	f := mediaFixture{png: picture.Bytes()}
	if err := os.WriteFile(filepath.Join(c.dir, "diagram.png"), f.png, 0600); err != nil {
		t.Fatal(err)
	}
	args := []string{"bundle", "create", packetPath, "--attach", "diagram.png", "--out", "rich.beam.zip"}
	if withDocument {
		// Keep startxref and EOF at the end of a readable, one-page PDF while varying its length.
		const prefix = "%PDF-1.4\n" +
			"1 0 obj\n<< /Type /Catalog /Pages 2 0 R >>\nendobj\n" +
			"2 0 obj\n<< /Type /Pages /Count 1 /Kids [3 0 R] >>\nendobj\n" +
			"3 0 obj\n<< /Type /Page /Parent 2 0 R /MediaBox [0 0 240 240] /Resources << /Font << /F1 4 0 R >> >> /Contents 5 0 R >>\nendobj\n" +
			"4 0 obj\n<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>\nendobj\n" +
			"5 0 obj\n<< /Length 48 >>\nstream\nBT /F1 12 Tf 40 200 Td (Reviewed handoff) Tj ET\nendstream\nendobj\n" +
			"xref\n0 6\n0000000000 65535 f \n0000000009 00000 n \n0000000058 00000 n \n" +
			"0000000115 00000 n \n0000000241 00000 n \n0000000311 00000 n \n" +
			"trailer\n<< /Size 6 /Root 1 0 R >>\n"
		const suffix = "\nstartxref\n408\n%%EOF\n"
		f.pdf = append([]byte(prefix), bytes.Repeat([]byte{' '}, (704<<10)-len(f.png)-len(prefix)-len(suffix))...)
		f.pdf = append(f.pdf, suffix...)
		if err := os.WriteFile(filepath.Join(c.dir, fixtureDocumentName), f.pdf, 0600); err != nil {
			t.Fatal(err)
		}
		f.documentPath = "/attachments/" + beampacket.Digest(append([]byte(fixtureDocumentName+"\x00"), f.pdf...))
		args = append(args, "--attach", fixtureDocumentName)
	}
	c.run(t, nil, args...)
	return f
}

func testOpenClawMediaShare(t *testing.T, withDocument bool) {
	c := newCLI(t)
	models := new(modelCalls)
	model := httptest.NewServer(models)
	defer model.Close()
	g := newGateway(t, c, model.URL)
	g.enableBeam(t)
	g.start(t)
	var receipts gatewayReceipts
	a := g.proxy(t, "publisher@example.test", "192.0.2.10", &receipts)
	b := g.proxy(t, "teammate@example.test", "192.0.2.11", nil)
	packet := c.reviewed(t)
	if err := os.WriteFile(filepath.Join(c.dir, "reviewed.beam.json"), packet, 0600); err != nil {
		t.Fatal(err)
	}
	fixture := reviewedMediaBundle(t, c, "reviewed.beam.json", withDocument)
	share := []string{"share", "rich.beam.zip", "--to", a.URL, "--state", "publisher.sqlite", "--json"}
	if withDocument {
		res, err := a.Client().Get(a.URL + "/api/v2/beam/capabilities")
		if err != nil {
			t.Fatal(err)
		}
		var caps struct {
			Operations                                               []string
			MaxScreenshotBytes, MaxDocumentBytes, MaxAttachmentBytes int
		}
		err = json.NewDecoder(res.Body).Decode(&caps)
		res.Body.Close()
		if err != nil || !slices.Contains(caps.Operations, "publishAttachments") || caps.MaxScreenshotBytes != 512<<10 || caps.MaxDocumentBytes != 512<<10 || caps.MaxAttachmentBytes != len(fixture.png)+len(fixture.pdf) {
			t.Fatalf("unsupported OpenClaw attachment limits: %+v, err=%v", caps, err)
		}
		if err := os.WriteFile(filepath.Join(c.dir, fixtureDocumentName), append(bytes.Clone(fixture.pdf), '\n'), 0600); err != nil {
			t.Fatal(err)
		}
		c.run(t, nil, "bundle", "create", "reviewed.beam.json", "--attach", fixtureDocumentName, "--attach", "diagram.png", "--out", "over.beam.zip")
		result, _, shareErr := c.command(t, nil, "share", "over.beam.zip", "--to", a.URL, "--state", "publisher.sqlite", "--json")
		var rejected struct{ Error struct{ Code string } }
		if shareErr == nil || json.Unmarshal(result, &rejected) != nil || rejected.Error.Code != "too_large" {
			t.Fatalf("expected refusal one byte over the aggregate, got %s, %v", result, shareErr)
		}
		receipts.dropPublish.Store(true)
		if _, _, err := c.command(t, nil, share...); err == nil || receipts.dropPublish.Load() {
			t.Fatal("expected the fixture to drop the committed attachment receipt")
		}
		// Recreate both processes and reconcile the original conditional PUT from SQLite.
		g.stop()
		g.start(t)
	}
	var pub struct{ APIURL, URL, Digest, PresentationDigest string }
	machineResult(t, c.run(t, nil, share...), &pub)
	if pub.Digest == "" || pub.PresentationDigest == "" || pub.URL == "" {
		t.Fatalf("incomplete share receipt: %+v", pub)
	}
	resource, err := url.Parse(pub.APIURL)
	if err != nil {
		t.Fatal(err)
	}
	read := func(server *httptest.Server, suffix string, want []byte) {
		t.Helper()
		res, err := server.Client().Get(server.URL + resource.EscapedPath() + suffix)
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		if want == nil {
			if res.StatusCode != 401 && res.StatusCode != 403 && res.StatusCode != 404 {
				t.Fatalf("removed reader received %d", res.StatusCode)
			}
			return
		}
		if suffix == fixture.documentPath {
			disposition, params, err := mime.ParseMediaType(res.Header.Get("Content-Disposition"))
			if err != nil || disposition != "attachment" || params["filename"] != fixtureDocumentName || res.Header.Get("Content-Type") != "application/pdf" || !strings.Contains(res.Header.Get("Cache-Control"), "no-store") {
				t.Fatalf("unexpected PDF download headers: disposition %q, filename %q, type %q, cache %q", disposition, params["filename"], res.Header.Get("Content-Type"), res.Header.Get("Cache-Control"))
			}
		}
		body, err := io.ReadAll(res.Body)
		if err != nil || res.StatusCode != 200 || !bytes.Equal(body, want) {
			t.Fatalf("reader %s returned %d, bytes match=%v, error=%v", suffix, res.StatusCode, bytes.Equal(body, want), err)
		}
	}
	read(b, "/snapshot", packet)
	read(b, "/image", fixture.png)
	if withDocument {
		read(b, fixture.documentPath, fixture.pdf)
	}
	g.stop()
	g.start(t)
	read(b, "/image", fixture.png)
	if withDocument {
		read(b, fixture.documentPath, fixture.pdf)
	}
	g.stop()
	g.cli(t, "config", "set", "gateway.auth.trustedProxy.allowUsers", `["publisher@example.test"]`, "--strict-json")
	g.start(t)
	read(b, "/snapshot", nil)
	read(b, "/image", nil)
	read(a, "/image", fixture.png)
	if withDocument {
		read(b, fixture.documentPath, nil)
		read(a, fixture.documentPath, fixture.pdf)
	}
	var plain struct{ APIURL, Digest, PresentationDigest string }
	machineResult(t, c.run(t, nil, "share", "reviewed.beam.json", "--to", a.URL, "--state", "publisher.sqlite", "--json"), &plain)
	if plain.APIURL != pub.APIURL || plain.Digest != pub.Digest || plain.PresentationDigest != "" {
		t.Fatal("text-only replacement changed the publication or retained the image")
	}
	read(a, "/snapshot", packet)
	res, err := a.Client().Get(a.URL + resource.EscapedPath() + "/image")
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusNotFound {
		t.Fatalf("removed image returned %d", res.StatusCode)
	}
	if withDocument {
		res, err := a.Client().Get(a.URL + resource.EscapedPath() + fixture.documentPath)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		if res.StatusCode != http.StatusNotFound {
			t.Fatalf("removed PDF returned %d", res.StatusCode)
		}
		machineResult(t, c.run(t, nil, share...), &pub)
		c.run(t, nil, "handoff", "reviewed.beam.json", "--to", a.URL, "--state", "publisher.sqlite", "--json")
		read(a, "/snapshot", packet)
		read(a, "/image", fixture.png)
		read(a, fixture.documentPath, fixture.pdf)
	}
	if len(models.seen()) != 0 {
		t.Fatal("reading or handing off a reviewed bundle started a model turn")
	}
}
