# Low-data transfers

Fast adaptive compression is the default. It changes the ZIP encoding, not the reviewed packet or
attachment bytes. The packet and file digests remain the same; the ZIP digest
changes. Inspect the final ZIP before sending it.

```sh
beam bundle create task.beam.json --attach build-log.txt --compression fast --out task.beam.zip --json
beam bundle inspect task.beam.zip --json
beam bundle preview task.beam.zip --out task.html
```

## Choose a mode

- `store`: no compression. Use this for Beam readers that predate
  DEFLATE support, or when creating an uncompressed archive is intentional.
- `fast` (default): ZIP DEFLATE at Go's best-speed level. Start here on metered links.
- `best`: ZIP DEFLATE at Go's best-compression level. Try this when transfer
  size matters more than packing time. It is not guaranteed to beat `fast`
  on every input; compare the archive sizes.

Both compressed modes keep an entry stored when DEFLATE would make it larger.
They consider packet JSON, manifest JSON, UTF-8 text, PDF and WAV. They leave
PNG, JPEG, GIF, WebP, MP3, MP4 and WebM stored rather than spending CPU trying
to recompress encoded media. Original file metadata stays intact unless you
also request the existing `--strip-png-metadata` transformation.

Current Beam readers accept stored, deflated, and mixed ZIP entries. Older
Beam readers that accept only stored entries reject compressed archives.
Compression does not raise attachment, packet, member-count, or decompressed
byte limits. CRC and manifest digest checks still apply.

## Read size reports

The `storage` object in create/inspect receipts reports:

- `archiveBytes`: the entire ZIP file to transfer, including headers.
- `contentBytes`: total original member bytes, including packet and manifest.
- `compressedBytes`: total encoded member bytes, excluding ZIP headers.
- `savedBytes`: `contentBytes - compressedBytes`, excluding ZIP headers.

Use `archiveBytes` to compare files or estimate transfer time. Do not describe
`savedBytes` as total network traffic saved: transport framing, retransmissions,
and the destination's upload protocol are separate. Creation and inspection
report the same sizes for the same ZIP.

## Transfer scope

These modes reduce **ZIP file transfers**. They do not enable HTTP request
compression. In particular, `beam share` currently extracts a reviewed single
PNG bundle and sends the packet and image in a JSON request. ZIP compression
does not reduce that JSON upload. Sending compressed HTTP bodies requires an
explicit receiver contract; Beam does not assume that an existing Gateway
supports it or replay a rejected publication using a different encoding.

This feature does not add chunking, resume, delta transfer, or lossy media
conversion. A dropped direct file transfer must be resumed by the chosen file
transport. Existing publication/reconciliation rules remain unchanged.

## Reproduce measurements

From a checkout with Go installed:

```sh
go test ./internal/bundle -run '^$' -bench BenchmarkBundleCompression -benchmem
```

The benchmark compares synthetic text, the repository's WebP fixture, and a
mixed bundle in all three modes. It reports packing time, allocations, complete
`archive-B`, and `saved-percent` relative to the stored ZIP. File reads and ZIP
framing are included. No private transcripts or live network are used.

For a bandwidth estimate, divide archive bytes by available **bytes** per second.
That is an ideal payload-only time, not an airplane-Wi-Fi latency measurement.
Text-heavy archives should benefit most; media-heavy archives may barely shrink.
Measure representative reviewed data before selecting a fleet-wide policy.
