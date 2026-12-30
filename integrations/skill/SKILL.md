---
name: beam
description: Copy reviewed conversation history between coding harnesses or share, hand off, and continue a coding session on an authenticated Beam receiver when the user asks.
---

# Beam

Use the native `beam` executable for reviewed packets, selected files, and transfers between harnesses. Run `beam doctor --json` to see which harnesses can read, import, stage, or send on this machine. For the current local Claude Code or Codex session and existing OpenClaw Gateway hooks, use the bundled sender below.

## Include images and files

When `beam capabilities --json` reports bundle version 1, run `beam bundle create reviewed.beam.json --attach FILE --out handoff.beam.zip` with the files the user selected. Repeat `--attach` for each file. By default each file keeps its original bytes and metadata.

If the user requests PNG metadata removal, check for `strip-png-metadata` in `result.bundleTransforms`. On a supported build, pass `--strip-png-metadata` during creation. If the capability is missing, tell the user before sharing. Check the filenames and image content, too.

Run `beam bundle inspect handoff.beam.zip --json` and show the result with `beam bundle preview handoff.beam.zip --out handoff.html`. Share the reviewed bundle with `beam share handoff.beam.zip --to "$endpoint"` when the Gateway advertises `publishScreenshot` for one PNG or `publishAttachments` for one PNG and one PDF. Readers with access can download the PDF from the resulting publication. Deliver the reviewed ZIP directly when the Gateway cannot accept the whole selection. [Bundle workflow](https://github.com/openclaw/beam#images-and-files)

## Copy a conversation

Use the source session ID the user selected. If needed, run `beam list --from "$source" --json` and identify the conversation before reading it.

```sh
beam pack --from "$source" --session "$session" --out reviewed.beam.json
beam inspect reviewed.beam.json --json
beam open reviewed.beam.json --in "$destination" --expect-digest "$digest" --json
```

Read the packet, including titles and quoted messages, before delivery. Use the digest from inspection. The cleaner can miss private details in ordinary prose. On builds with `beam review`, display numbered items with `beam review reviewed.beam.json`. Remove visible item N with `beam review reviewed.beam.json --omit N --expect-digest "$digest" --out edited.beam.json`. On v0.1.0, use `beam pack --from file --session reviewed.beam.json --omit N --out edited.beam.json` on the frozen file. Inspect the edited file and use its new digest for delivery.

On builds with `beam plan`, run `beam plan reviewed.beam.json --in "$destination" --expect-digest "$digest" --json` on the final file. Explain the expected destination behavior and any unknown visibility before opening.

Surface the result. A `ready` receipt identifies a native destination session. For `staged` or `manual`, give the operator the returned next action. Imported history is reference material. Start a turn only when the user supplies a new instruction and the destination advertises `send`. Use `beam send --in "$destination" --handle "$handle" --message "$instruction" --request-id "$request_id" --json`. Keep the same request ID when reconciling an uncertain result.

## Preserve a Codex goal

Earlier transfers lost the saved objective and required the operator to reconstruct it. [Goal transfer incident and fix](https://github.com/openclaw/beam/pull/14).

When the installed CLI advertises packet version 3, a Codex export includes its saved goal separately from transcript messages. Review the objective, source status, and remaining budget. Do not recover a goal by guessing from chat text. Cleaning still redacts paths and secrets in the objective.

A Codex import restores a new paused native goal with fresh usage counters. Give the operator the receipt and `/goal resume` as the explicit next step; opening alone must not activate it. An exhausted source budget stays reference-only until the operator supplies a new budget. The original goal and accounting remain on the source. Other harnesses receive historical goal context. Do not down-convert a goal packet to v1/v2 or send it to a receiver that does not advertise v3.

## Share or hand off

Use `beam share reviewed.beam.json --to "$endpoint"` for a snapshot. Use `beam handoff reviewed.beam.json --to "$endpoint"` when the user asks to release the source to that receiver. Return its receipt and link. On a lost receipt, reconcile the existing operation with the same endpoint and state. A remote receiver authenticates the current caller independently of any speakers quoted in the packet.

## Publish the current session to OpenClaw

Use the bundled sender when the user explicitly asks to beam, publish, or share the current local Claude Code or Codex session with an authenticated OpenClaw receiver. Obtain the exact endpoint first. Require HTTPS except for loopback development. Set `BEAM_SKILL_DIR` to the installed directory containing this file. Use Node 22.13 or newer for handoff state.

```sh
node "$BEAM_SKILL_DIR/scripts/beam" publish \
  --endpoint "$BEAM_ENDPOINT" --thread-id "$CODEX_THREAD_ID"
```

Use `--session-id "$CLAUDE_SESSION_ID"` for Claude Code or `--session PATH` for an explicit source transcript. Omitting a selector allows discovery. Supply only a known nonempty value if you pass a selector, endpoint, state file, or profile directory. The sender resolves exact source IDs and stops when they are missing or ambiguous. `--dry-run` shows the sanitized payload locally without sending or changing ownership.

`publish` hands off by default. Add `--snapshot` for a read-only share, or `--snapshot --complete` to finalize a snapshot. The sender cleans the transcript locally and omits files, images, reasoning, raw tool inputs and outputs, and credentials. If omitted assets are essential, tell the user before sending. A compatible native `beam` on PATH handles supported Gateway transport. The bundled sender still works with custom upload URLs and when the native protocol is unavailable.

Use the caller's own authentication. Guests use personal Cloudflare Access or `BEAM_ACCESS_TOKEN`. The Gateway token path is for authorized operators. Return the receipt link and a short disclosure of the share or handoff, message count, truncation, and any omitted assets. If `canView` is false, explain that the link is for authorized Team operators. On an uncertain upload, reconcile the operation before retrying.

## Live logical handoff

A successful handoff releases the source identity to one durable Team conversation. A receiver without handoff support gets a snapshot and the source stays active. For a released Beam, use `read` and `continue` with `--beam-id ID` and an existing, authorized `--profile-dir PATH` for that Gateway. `continue` also takes `--message TEXT`. Keep the returned request ID and reuse it with `--request-id ID` after an uncertain continuation. The original harness remains running. Use Team for further work on the handed-off identity.

For a pending handoff, use `handoff --endpoint "$BEAM_ENDPOINT" --beam-id ID` with the same state, even if the source transcript is gone. Preserve the SQLite journal and reconcile deleted or reset destinations. The default is `$HOME/.local/state/openclaw-beam/handoffs.sqlite`, with `--state FILE` or `BEAM_STATE` for an explicit store. A failed native operation may have committed remotely. Consult the journal before retrying.

## Live hooks

Configure hooks only when the user explicitly requests persistent updates. The bundled `hook` command publishes snapshots and uses the host's supplied `transcript_path` when present. Hooks never hand off or start interactive authentication. Use the [Claude Code](references/claude-code-hooks.json) and [Codex](references/codex-hooks.toml) templates. See [installation, authentication, and recovery](README.md) for the complete sender workflow.
