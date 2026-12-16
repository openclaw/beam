package receiver

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/openclaw/beam/internal/journal"
	"github.com/openclaw/beam/internal/packet"
)

type Instruction struct {
	RequestID string `json:"requestId"`
	Text      string `json:"instruction"`
	Agent     string `json:"agent,omitempty"`
}

type SendReceipt struct {
	RequestID   string       `json:"requestId"`
	State       string       `json:"state"`
	Destination *Destination `json:"destination,omitempty"`
}

func parseSendReceipt(raw []byte, id string) (SendReceipt, error) {
	var r SendReceipt
	if json.Unmarshal(raw, &r) != nil || !strings.EqualFold(r.RequestID, id) || !slices.Contains([]string{"pending", "accepted", "completed", "needs_reconciliation"}, r.State) {
		return r, failure("invalid_send_receipt", "after_reconcile")
	}
	r.RequestID = strings.ToLower(id)
	if r.State == "needs_reconciliation" {
		return r, failure("needs_reconciliation", "after_reconcile")
	}
	return r, nil
}

func (c *Client) knownSendStatus(ctx context.Context, publication, id string) (SendReceipt, error) {
	r, err := c.request(ctx, "GET", v2Path+"/publications/"+publication+"/requests/"+id, nil, nil)
	// A hidden or expired request is indistinguishable from a change of reader.
	if asHTTP(err, 404) || asHTTP(err, 410) {
		return SendReceipt{}, failure("needs_reconciliation", "after_reconcile")
	}
	if err != nil {
		return SendReceipt{}, err
	}
	return parseSendReceipt(r.body, id)
}

func (c *Client) Continue(ctx context.Context, link string, in Instruction) (SendReceipt, error) {
	publication, err := c.publicationID(link)
	if err != nil {
		return SendReceipt{}, err
	}
	if strings.TrimSpace(in.Text) == "" || !utf8.ValidString(in.Text) || len(in.Text) > 48*1024 || in.Agent != "" && !agentName.MatchString(in.Agent) {
		return SendReceipt{}, failure("invalid_instruction", "never")
	}
	if in.RequestID != "" && !uuidRE.MatchString(in.RequestID) {
		return SendReceipt{}, failure("invalid_request_id", "never")
	}
	in.RequestID = strings.ToLower(in.RequestID)
	caps, err := c.Capabilities(ctx)
	if err != nil {
		return SendReceipt{}, err
	}
	canWrite := slices.Contains(caps.Operations, "continue")
	if !canWrite {
		// A caller may retain read access after losing the right to send.
		// Only query intents already recorded by this client under that mode.
		if !slices.Contains(caps.Operations, "read") {
			return SendReceipt{}, failure("unsupported_capability", "never")
		}
		exists, err := c.hasJournal()
		if err != nil {
			return SendReceipt{}, err
		}
		if !exists {
			return SendReceipt{}, failure("unsupported_capability", "never")
		}
	}
	s, err := c.journal()
	if err != nil {
		return SendReceipt{}, err
	}
	confirmed := func(id string) (SendReceipt, bool, error) {
		original, resource, digest, found, err := s.SentUUID(ctx, c.legacyEndpoint, id)
		if err != nil || !found {
			return SendReceipt{}, false, err
		}
		wire := in
		wire.RequestID = original
		b, _ := json.Marshal(wire)
		if resource != publication || digest != packet.Digest(b) {
			return SendReceipt{}, true, failure("request_identity_conflict", "never")
		}
		receipt, err := c.knownSendStatus(ctx, publication, id)
		return receipt, true, err
	}
	p, found, err := s.Pending(ctx, c.legacyEndpoint, "send", publication)
	if err != nil {
		return SendReceipt{}, err
	}
	// Begin checks confirmed UUIDs inside its write transaction. When this
	// caller cannot start a send, it can still look up its earlier receipt.
	if in.RequestID != "" && (found || !canWrite || caps.SendReceiptRetentionSeconds <= 0) {
		if receipt, sent, err := confirmed(in.RequestID); sent || err != nil {
			return receipt, err
		}
	}
	if !found {
		if !canWrite {
			return SendReceipt{}, failure("unsupported_capability", "never")
		}
		if caps.SendReceiptRetentionSeconds <= 0 {
			return SendReceipt{}, failure("send_recovery_unavailable", "never")
		}
		id := in.RequestID
		if id == "" {
			id, err = newID()
			if err != nil {
				return SendReceipt{}, err
			}
		}
		wire := in
		wire.RequestID = id
		data, err := json.Marshal(wire)
		if err != nil {
			return SendReceipt{}, err
		}
		var inserted bool
		p, inserted, err = s.Begin(ctx, journal.Pending{Endpoint: c.legacyEndpoint, Kind: "send", Resource: publication, ID: id, Body: []byte(packet.Digest(data)), Created: time.Now()})
		if errors.Is(err, journal.ErrSendConfirmed) {
			receipt, found, err := confirmed(id)
			if err == nil && !found {
				return SendReceipt{}, journal.ErrConflict
			}
			return receipt, err
		}
		if err != nil {
			return SendReceipt{}, err
		}
		found = !inserted
	}
	// The original instruction can contain private text. Persist only its digest and
	// reconstruct the same bytes from the caller's input for a retry.
	wire := in
	wire.RequestID = p.ID
	data, err := json.Marshal(wire)
	if err != nil {
		return SendReceipt{}, err
	}
	digest := packet.Digest(data)
	if string(p.Body) != digest || (in.RequestID != "" && !strings.EqualFold(in.RequestID, p.ID)) {
		return SendReceipt{}, failure("pending_send_differs", "after_reconcile")
	}
	finish := func(receipt SendReceipt) (SendReceipt, error) {
		if receipt.State == "accepted" || receipt.State == "completed" {
			return receipt, s.ConfirmSend(ctx, p, digest)
		}
		return receipt, nil
	}
	if found {
		receipt, err := c.knownSendStatus(ctx, publication, p.ID)
		if err != nil {
			return SendReceipt{}, err
		}
		return finish(receipt)
	}
	r, err := c.request(ctx, "POST", v2Path+"/publications/"+publication+"/continue", data, http.Header{"Idempotency-Key": {p.ID}})
	if err != nil {
		return SendReceipt{}, err
	}
	receipt, err := parseSendReceipt(r.body, p.ID)
	if err != nil {
		return SendReceipt{}, err
	}
	return finish(receipt)
}
