"""Plan a synthetic multiplayer trace, or publish it to an explicitly named Dataset."""
import argparse
import hashlib
import json
import subprocess
import sys
import tempfile
from pathlib import Path


def exercise(beam, repo, publish):
    def run(*args, raw=None):
        return subprocess.run([beam, *map(str, args)], input=raw, stdout=subprocess.PIPE, check=True).stdout

    def result(*args):
        receipt = json.loads(run(*args, "--json"))
        assert receipt["ok"]
        return receipt["result"]

    with tempfile.TemporaryDirectory(prefix="beam-hf-fixture-") as tmp:
        root = Path(tmp)
        source, compact, lineage = [root / s for s in ("source.json", "compact.json", "lineage.json")]
        items = [{"type": "userMessage", "speaker": "p1", "text": "same café 🦊"},
                 {"type": "userMessage", "speaker": "p2", "text": "same café 🦊"}]
        items.extend({"type": "agentMessage", "text": f"synthetic middle {i} " * 25} for i in range(10))
        items.extend([{"type": "userMessage", "speaker": "p1", "text": "back again"},
                      {"type": "agentMessage", "text": "fixture complete"}])
        source.write_text(json.dumps({"version": 3, "beamId": "ab"*16, "source": "file",
            "updatedAt": "2026-01-01T00:00:00Z", "completed": True, "title": "Beam multiplayer sink fixture",
            "goal": {"objective": "Review the synthetic handoff", "status": "paused", "tokensUsed": 1},
            "items": items}, ensure_ascii=False), encoding="utf-8")
        lineage.write_bytes(run("compact", source, "--head", "2", "--tail", "2", "--out", compact, "--json"))
        assert json.loads(lineage.read_bytes())["result"]["report"]["compactedItems"] > 0
        display = ["--speaker-labels", "--lineage", str(lineage)]
        trace = run("export", compact, "--format", "hf", *display)
        rows = list(map(json.loads, trace.splitlines()))
        messages = [row["message"]["content"] for row in rows[1:]]
        assert "[p1] same café 🦊" in messages and "[p2] same café 🦊" in messages and "[p1] back again" in messages
        assert rows[0]["beam"]["truncated"] and rows[0]["beam"]["goal"]["status"] == "paused"
        asset, archive = root / "note.txt", root / "bundle.zip"
        asset.write_bytes(b"Synthetic reviewed fixture only.\n")
        run("bundle", "create", compact, "--attach", asset, "--out", archive)
        args = [archive, "--to", "hf:"+repo, *display, "--include-packet", "--asset", "assets/01.txt"]
        plan = result("sink", "plan", *args)
        files = plan["files"]
        assert len(files) == 4 and files[0]["digest"] == "sha256:"+hashlib.sha256(trace).hexdigest()
        if not publish:
            print(json.dumps({"planDigest": plan["planDigest"], "files": len(files), "hosted": False}))
            return
        from huggingface_hub import HfApi
        flags = ["--expect-plan", plan["planDigest"], "--hf-python", sys.executable]
        receipt = result("sink", "publish", *args, *flags)
        replay = result("sink", "publish", *args, *flags)
        assert replay["disposition"] == "unchanged" and replay["planDigest"] == receipt["planDigest"]
        api = HfApi(endpoint="https://huggingface.co", token=True)
        recovered = api.hf_hub_download(repo, files[1]["path"], repo_type="dataset",
            revision=receipt["revision"], cache_dir=str(root / "download"))
        assert Path(recovered).read_bytes() == compact.read_bytes()
        run("open", recovered, "--in", "file", "--mode", "stage", "--out", root/"reference.md",
            "--expect-digest", receipt["packetDigest"])
        print(json.dumps({k: receipt[k] for k in ("revision", "planDigest", "url", "viewerUrl", "disposition")}))


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--beam", default="beam")
    parser.add_argument("--dataset", required=True, help="owner/name")
    parser.add_argument("--publish", action="store_true", help="publish only the generated fixture")
    args = parser.parse_args()
    exercise(args.beam, args.dataset, args.publish)
