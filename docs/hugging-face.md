# Hugging Face trace export

Beam exports a reviewed conversation as Hugging Face's
[Session Trace Simple Format (STS-Format)](https://huggingface.co/docs/hub/session-traces-format).
This command writes a local JSONL file. Use the [HF Dataset sink](sinks.md) to publish a reviewed trace.

## Export

```sh
beam pack --from codex --session SESSION_ID --out task.beam.json
beam review task.beam.json
beam export task.beam.json --format hf --out task.jsonl
```

Use the digest printed by review with `--expect-digest sha256:...` to reject a
changed source. Existing output files, including symlinks, are never replaced.
New files use private permissions (0600 on Unix). Export does not call a model,
contact Hugging Face or read any other session.

Omit `--out`, or use `--out -`, to stream JSONL on stdout. For a machine receipt,
use `--json --out task.jsonl`; `--json` requires a file so the receipt cannot be
mixed into the trace stream. The receipt includes source/output digests, byte
count and the visible-conversation scope.

Shell redirection is controlled by your shell: it can overwrite an existing
file before Beam starts. Prefer `--out` for overwrite protection.

## Compact views

Export keeps every item in the reviewed packet, without another cleaning or
summarization pass. To export a smaller view, make that choice separately:

```sh
beam compact task.beam.json --head 2 --tail 6 --out compact.beam.json
beam review compact.beam.json
beam export compact.beam.json --format hf --out compact.jsonl
```

The existing truncation status and labelled summary survive export. Exporting
cannot recover messages already omitted by packing, review or compacting.

## What the file contains

The first line has `type: "session"`, `harness: "beam"`, a snapshot ID and the
reviewed title. The ID combines Beam's hashed source identity and exact input
digest, so repeated exports of the same bytes are identical, while a changed or
compact packet gets a different ID.

The header's `beam` object is an exporter metadata schema (currently
`schemaVersion: 1`), not a version claimed by the HF standard:

- `representation: "visible-conversation"` and `fullTrace: false`.
- `source`, `sourceId`, `sourceDigest` and `packetVersion` for provenance.
- `updatedAt`, `completed`, `truncated`, optional `sourceModel` and `goal`
  copied from the packet. `updatedAt` is not a per-message timestamp, and
  `sourceModel` is not a per-message model attribution.
- `items`, in packet order, with the original Beam item `type`, optional local
  `speaker` alias and one-based `messageIndex` into the following message lines.
  Message 1 is Beam's synthetic scope notice; the first source item is message 2.

Each later line has `type: "message"` and a message with a role and string
content. User and agent messages map to user and assistant. Beam `other`
items map to system-role context with an explicit historical-context prefix;
they are not original system instructions. Original text is otherwise retained,
including newlines and Unicode, encoded within a single JSONL record.

The initial synthetic system-role notice makes the limited scope visible even
in viewers that ignore custom metadata. It also displays any historical goal
and partial status. Dataset consumers should use `beam.items` to distinguish
observed text from these synthetic context lines; do not treat them as original
system prompts or blindly replay the export as live instructions.

Beam does not fabricate tool calls/results, reasoning, costs, token usage or
message timestamps. Original system/developer messages and attachments are not
in this export. A source goal's token counters describe that goal, not measured
trace token usage.

## Review before upload

Beam cleans selected history during packing, but automated redaction is
best-effort and an edited packet may contain anything. Export does not reclean
reviewed text. Read the JSONL before sharing; do not mistake a valid schema or
`fullTrace: false` for a privacy guarantee.

Hugging Face supports STS JSONL in both Dataset Data Studio and Storage Buckets.
Create/select a **private** destination and authenticate separately. Only after
reviewing and authorizing that destination, these HF CLI commands upload the
file (Beam does not run them):

```sh
hf upload OWNER/DATASET task.jsonl task.jsonl --repo-type dataset
hf buckets sync ./reviewed-traces hf://buckets/OWNER/BUCKET/beam
```

The sync command includes every file in the selected directory. Use a dedicated
directory of reviewed exports, never an agent's whole session directory by
default. Private repositories/buckets still grant access to their authorized
readers.

This exporter has local schema/CLI conformance tests. Those tests do not prove a
live upload or viewer render. See [trace-lake design](trace-lake.md) for the
separate collection, storage, indexing and evaluation layers. The HF Dataset sink handles remote delivery. ATIF, Parquet, S3 and full-trace collection remain separate design work.

## Multiplayer and compact lineage

Use `--speaker-labels` to prefix attributed user turns with their packet-local
aliases in the displayed text. A viewer can then distinguish two speakers even
if it ignores the Beam header. Ordinary export keeps reviewed user text exact.

To carry a compact operation into the export, save its machine receipt:

```sh
beam compact task.beam.json --out compact.beam.json --json > compact.receipt.json
beam export compact.beam.json --format hf --lineage compact.receipt.json --speaker-labels --out compact.jsonl
```

The exported transform records the operation, version and input/output digests.
Beam checks that the receipt matches the selected bytes. A no-op compact can
have identical digests. Without a receipt, upstream ancestry is unknown.
