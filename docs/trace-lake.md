# Trace lakes and Beam exports

## What a trace lake is

A trace lake stores agent runs durably and makes them searchable for debugging,
evaluation and dataset curation. Object storage alone is not a trace lake:
ingestion, provenance, indexing, access control and an evaluation feedback loop
are separate concerns. Braintrust uses the term for its full-history storage
and analysis architecture; it is not an interchange schema.

For Beam, keep three layers distinct:

1. **Source evidence:** authorized native traces in private, immutable storage.
   Retain tools, timing and other details only under a separate collection and
   access policy. Beam's conversation cleaner is not a full-trace collector.
2. **Portable views:** selected, reviewed Beam conversations exported for a
   consumer such as the Hugging Face trace viewer.
3. **Derived datasets:** summaries, compact views, annotations, eval examples and
   analytical tables. Link each derivation to its input digest and transform
   version. Never replace source evidence with a summary.

A lake can use content-addressed objects and a catalog keyed by source identity
and snapshot digest. This keeps different snapshots and compact views distinct
and permits retry deduplication. Partition a catalog by ingestion date/source
rather than embedding private local paths in object names. Apply retention,
deletion and access policies to indexes and derived data as well as originals.
Parquet can serve analytical tables later; it is not required for the first
portable export.

## What Hugging Face accepts

Hugging Face supports several native agent JSONL formats and a generic **Session
Trace Simple Format (STS-Format)**. STS is one session per JSONL file:

- First line: `type: "session"`, `harness`, unique `id`, optional `name`.
- Following lines: `type: "message"` with a `message` containing `role` and
  string `content`.
- Roles are user, assistant, system and tool. Optional fields carry reasoning,
  tool calls/results, timestamps and model names when the source supplies them.
- Extra session-header metadata is allowed and ignored by the viewer.

Datasets support curated, versioned publication and Data Studio. Storage Buckets
support object-oriented storage and syncing. Both can display supported traces.
Neither destination grants permission to publish source conversations.

## Beam boundary and export design

The repository audit of main `dfbdc6b` on 2026-12-15 found native destination handoffs and Markdown
rendering, but no Hugging Face/STS, ATIF, S3 or Parquet exporter. The earlier
request for those destinations was not implementation evidence.

Beam packets contain selected visible text, a source identity, completion and
truncation status, optional source-model hints and optional goals. They exclude
original system/developer instructions, hidden reasoning, tool inputs/results
and binary content. The normal packet limits are 200 items and 56 KiB; compact
mode is a further lossy, explicit transformation.

The first export should therefore:

- Write STS JSONL locally from an explicitly selected, reviewed Beam packet.
  Do not add credentials, networking, automatic scanning or uploading.
- Identify the producer as `beam`, retain the source harness separately, and use
  the source identity plus exact packet digest for a snapshot-specific ID.
- Preserve visible user/assistant text, packet-local speaker aliases, goals and
  completion/truncation metadata. Label synthetic context rather than implying
  it was an original system instruction.
- State that the result is a visible-conversation projection, not a full trace.
  Preserve an existing compact summary as a summary, not recovered evidence.
- Do not invent per-message timestamps, models, token counts, reasoning or tools.
  A session-level model hint is not proof of the model used for every message.
- Refuse accidental output overwrite and support an exact input digest check.
- Keep ordinary export lossless relative to the packet. To export a compact view,
  create and review that view explicitly first.
- Require a separate destination/privacy decision before any future upload.

The [local HF exporter](hugging-face.md) implements this portable-view boundary.

The [HF Dataset sink](sinks.md) publishes the reviewed projection and selected companions with a pinned commit receipt. A sink names a delivery destination. OpenTelemetry or an ATIF artifact on S3 could use this boundary later, with their own source fidelity and receipt requirements.

ATIF is a separate trajectory schema, not an alias for STS. Supporting it needs
its own mapping and conformance tests. A full-fidelity collection pipeline,
analytical index, bucket sync and ATIF exporter remain separate work;
this design does not claim to implement them.

## Primary references

Inspected 2026-12-15:

- [Hugging Face agent traces](https://huggingface.co/docs/hub/agent-traces)
- [Hugging Face Session Traces Format](https://huggingface.co/docs/hub/session-traces-format)
- [Hugging Face Storage Buckets](https://huggingface.co/docs/hub/storage-buckets)
- [Braintrust's trace-lake definition](https://www.braintrust.dev/encyclopedia/trace-lake)
- [Braintrust Trace keynote](https://www.braintrust.dev/blog/trace-keynote)

The Braintrust pages describe its product and terminology; their performance
claims are vendor claims, not Beam benchmarks.
