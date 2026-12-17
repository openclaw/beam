# Trace sinks

A sink publishes explicitly selected artifacts to a named destination and returns
a receipt. A harness adapter reads or opens a conversation. A file format
describes the bytes. Each registered sink binds a destination, plans files offline
and publishes the plan; CLI capability discovery reads the same registry. Beam's first sink is `hf`, targeting an existing private
Hugging Face Dataset. Its conversation artifact uses HF Session Trace Simple
Format (STS). Future destinations can use different formats and authentication.

## Review and publish

When `beam capabilities --json` lists `hf` under `result.sinks`, choose the Dataset and inspect the exact file list:

```sh
beam sink plan task.beam.json --to hf:OWNER/DATASET --json > plan.json
beam sink publish task.beam.json --to hf:OWNER/DATASET \
  --expect-plan "$(jq -r .result.planDigest plan.json)" --json > publication.json
```

Planning works offline. Publishing uses the official Python `huggingface_hub`
SDK and the HF login available to that interpreter. Run `hf auth login` for
the intended account. Beam selects the installed HF CLI's Python when it can identify it, or
uses the platform's Python. Pass `--hf-python PATH` to select an interpreter with the
SDK installed. CI exercises 1.17.0 and 2.7.0 on Windows, macOS and Linux. The sink contacts the official HF endpoint.
A Gateway or Cloudflare login applies to its own receiver. Beam checks private visibility under the HF account. Writing a new
commit requires write access. An unchanged replay verifies read access and stored bytes.

In PowerShell, capture the plan directly and pass its digest back to Beam.

```powershell
$plan = beam sink plan task.beam.json --to hf:OWNER/DATASET --json | ConvertFrom-Json
if ($LASTEXITCODE -ne 0) { throw "Beam could not plan the publication" }
beam sink publish task.beam.json --to hf:OWNER/DATASET --expect-plan $plan.result.planDigest --json
```

The plan always includes one `traces/<sha256>.jsonl` file. Use the same
`--speaker-labels` and optional `--lineage compact.receipt.json` on both commands.
`--expect-digest` pins input packet or ZIP bytes. `--expect-plan` also pins the
destination, exported bytes and selected companion files. The commit uses the
observed Dataset head as its parent. Beam verifies the stored bytes at a pinned
revision before returning success. Identical replays reuse the files. A mismatch
produces a conflict. On a lost reply, retry the same reviewed plan.

The receipt includes the file list, revision, disposition, revision-pinned
trace URL and Dataset viewer URL. HF enables the private Dataset Viewer for
PRO users and Team or Enterprise organizations. A Dataset owner can also disable
the viewer. The revision-pinned file URL and HF download work independently of
Data Studio indexing. [HF private viewer requirements](https://huggingface.co/docs/hub/datasets-viewer-configure#private-datasets)
Open the viewer and select the trace to check rendering. A commit receipt proves
storage and byte readback. It cannot guarantee how a viewer renders an item or
how the owner will configure repository visibility later.

## Private Data Studio

For a private Dataset that should show one row per reviewed trace, merge the
YAML in the [viewer Dataset card](../conformance/hugging-face-viewer/README.md)
into its root `README.md` once. It selects `viewer/*.parquet`. Pass
`--viewer parquet` on each plan and publish so new traces appear in that split.

```sh
beam sink plan task.beam.json --to hf:OWNER/DATASET --viewer parquet --json > plan.json
beam sink publish task.beam.json --to hf:OWNER/DATASET --viewer parquet \
  --expect-plan "$(jq -r .result.planDigest plan.json)" --json
```

The native CLI generates the Parquet bytes offline and writes uncompressed pages for identical encodings across CPU architectures. The trace digest names
`viewer/<trace-sha256>.parquet`, and the plan records a separate digest for
the Parquet file itself. Beam commits the row, original STS and manifest
together. The row preserves the exact JSONL in its trace column and the
reviewed roles and content in its messages. Its harness is `beam`. Replaying
the same plan verifies the existing files. A different file already stored at
that viewer path produces a conflict for the Dataset owner to review.

## Rich artifacts and round trips

Inspect the verified archive, then select members by their archive paths:

```sh
beam bundle inspect team.beam.zip --json
beam sink plan team.beam.zip --to hf:OWNER/DATASET \
  --include-packet --asset assets/01.png --asset assets/02.pdf --json > rich-plan.json
beam sink publish team.beam.zip --to hf:OWNER/DATASET \
  --include-packet --asset assets/01.png --asset assets/02.pdf \
  --expect-plan "$(jq -r .result.planDigest rich-plan.json)" --json > publication.json
```

Only the selected members travel with the trace. A manifest links their names,
types, paths and digests in the same commit. Sibling assets can be downloaded
individually. For an STS-only split, merge the YAML from the [raw trace Dataset card](../conformance/hugging-face/README.md) into the Dataset’s root `README.md`. It selects `traces/*.jsonl` and declares the HF agent-trace columns. The Parquet split above also works when HF’s hosted reader cannot stream private JSONL. The sink leaves card ownership with the Dataset maintainer.

With Datasets 5.2.0, automatic JSON inference can give each message its own row. The card selects the session reader explicitly. That release can label the top-level `harness` column as `pi` for STS sessions. Use `metadata.harness` or the original STS header for the producer (`beam`). [HF manual Dataset configuration](https://huggingface.co/docs/hub/datasets-manual-configuration)

`--include-packet` publishes the exact original bytes. A v1 packet can contain
legacy transport fields that the visible-conversation export drops. Review
that file when choosing to include it. To bring it back into a harness:

```sh
revision=$(jq -r .result.revision publication.json)
member=$(jq -r '.result.files[] | select(.path | startswith("packets/")) | .path' publication.json)
digest=$(jq -r .result.packetDigest publication.json)
hf download OWNER/DATASET "$member" --repo-type dataset --revision "$revision" --local-dir selected
beam review "selected/$member" --expect-digest "$digest"
beam share "selected/$member" --to https://gateway.example
```

On the receiving OpenClaw Gateway, run `openclaw plugins enable beam` and
restart the Gateway. Use its base URL above and set `BEAM_AUTH_TOKEN` to a
credential with publishing access. The receiver must support the packet version.
Open the receipt URL to read the historical snapshot. Sharing starts no model
turn. To continue the session, use the explicit
[handoff flow](standalone-beam.md#operator-experience).
The trace JSONL, synthetic notices and v1 control fields are never used as live
instructions by the sink. Publishing a multiplayer packet uses the publisher's
HF identity; packet-local speaker aliases only describe the reviewed turns.

## Result contract

Both commands support the protocol-1 CLI envelope. The plan has a versioned
file list with the relative destination path, media type, byte length, SHA-256
digest and optional selected display name. The manifest bytes are the UTF-8
compact Go JSON encoding of the plan before appending its own digest and
manifest file. Carry the returned digest through review and publication.
Publication extends the plan with `revision`, `url`, `viewerUrl` and
`disposition` (`published`, `unchanged`, or `reconciled`).

The [sink result schema](../schema/sink-v1.schema.json) covers successful
machine results. For failures use the existing [CLI envelope](../schema/cli-v1.schema.json).
See the [HF export guide](hugging-face.md) for the projection and
[trace-lake design](trace-lake.md) for future collection and analytic formats.

## Conformance

The local HTTP fixture exercises private visibility, concurrent publishes,
partial sync, replay and commit-pinned downloads with the official SDK.
Pass the built binary to test publication, packet recovery and passive opening
through the CLI. The test uses a temporary interpreter and a loopback Dataset.

```sh
python -I -B conformance/e2e/hf_sink_test.py --beam /path/to/beam
```

To inspect a generated multiplayer plan with a historical goal, compacted
middle, returning speaker and selected attachment:

```sh
python3 conformance/e2e/hf_sink_fixture.py --beam /path/to/beam --dataset OWNER/DATASET
```

Add `--check-loader` with `datasets` and `teich` installed to exercise the Dataset card locally.
Add `--publish` with an explicitly chosen private fixture Dataset and an
interpreter with the SDK. The test checks publication, replay, downloads the
exact packet and stages it through a passive adapter. Open its `viewerUrl` to
verify how HF displays the two identical user messages and the returning speaker.
