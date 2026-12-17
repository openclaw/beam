# Compact conversations

Use compact mode when the destination needs the opening request and recent
work, not the full trace. It is opt-in: ordinary `pack` keeps its existing
full-trace behavior and safety limits.

```sh
# Best for long source sessions: compact before normal packet tail truncation.
beam pack --from codex --session SESSION_ID --compact --out compact.beam.json

# Or compact an existing reviewed packet without reopening its source.
beam compact full.beam.json --head 2 --tail 6 --summary-chars 3000 --out compact.beam.json --json
beam review compact.beam.json
```

The default keeps the first **2** and last **6** cleaned items. `--head X` and
`--tail N` choose different counts; they count items, not tokens or exchanges.
An item may be a user message, agent message, or another visible trace item.
Retained items stay in chronological order, without overlapping duplicates.

The omitted middle becomes one `other` item containing a labelled local
extractive summary: bounded, evenly spaced excerpts with their item types.
This is **not an LLM-generated semantic summary** or a complete account of
intermediate decisions. No model or external summarization service receives
your data. Cleaning and explicit omissions happen before summary selection,
so redacted text and omitted items cannot reappear in excerpts.

The default summary limit is 3000 UTF-16 units (the same character accounting
as packet limits). It is further reduced relative to the omitted text; small
traces remain unchanged when adding a summary would not save space. Beam compares
the encoded packet bytes, including participant aliases and JSON escaping. When
a source exceeds 200 items, Beam keeps the selected opening and closing turns
and uses the summary to fit the item limit. Compacted
packets are marked `truncated: true` and receipts report `compactedItems` as the
number of middle items replaced. Existing partial-source status is preserved.
Saved goals and source identity are retained separately, not summarized.

```sh
# Smaller retained context and summary.
beam pack --from codex --session SESSION_ID --compact --head 1 --tail 3 --summary-chars 1000 --out short.beam.json

# Summary only, without head or tail items.
beam compact full.beam.json --head 0 --tail 0 --out summary.beam.json

# Explicit direct transfer; inspect a packed file first when review is needed.
beam push --from codex --session SESSION_ID --to claude --compact --dry-run --out preview.beam.json
```

Head and tail must be nonnegative integers with a combined maximum of 199.
The summary limit accepts 256–6000 UTF-16 units. Controls on `pack` and `push`
require `--compact`; a stray `--head` will fail rather than silently change an
ordinary transfer. `compact --out` refuses the source file, including hard-link
aliases or redirected stdin. Use a new destination file. `--expect-digest`
can guard the original packet against changes before compaction.

If requested retained content cannot fit the 56 KiB packet budget, compaction
fails with instructions to reduce the selected counts or summary limit. It
does not silently throw away the requested opening context. Compaction of an
already-truncated packet cannot recover earlier discarded items; use
`pack --compact` on the original source for long sessions.

Compact packets can be bundled normally. Fast adaptive ZIP compression is the
default; use `--compression store` for old Beam ZIP readers. Compaction reduces
the packet itself, while ZIP compression only changes bundle encoding. See
[low-data transfers](low-data.md) for the HTTP publication boundary.

## Measure

```sh
go test ./internal/clean -run '^$' -bench BenchmarkCompactConversation -benchmem
```

This benchmark uses only synthetic text and reports encoded packet bytes and
retained item counts alongside time and allocations. It is not a measure of
summary completeness. Review the actual compact output before a handoff.
