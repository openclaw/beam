"""Plan a synthetic multiplayer trace, or publish it to an explicitly named Dataset."""
import argparse
import hashlib
import json
import shutil
import subprocess
import sys
import tempfile
from pathlib import Path


def exercise(beam, repo, publish, *, hf_python=sys.executable, api=None, check_loader=False, viewer=None, session_id="ab"*16):
    def run(*args, raw=None):
        proc = subprocess.run([beam, *map(str, args)], input=raw, stdout=subprocess.PIPE)
        if proc.returncode and "--json" in args:
            error = json.loads(proc.stdout)["error"]
            raise AssertionError(f"{args[:2]} failed with {error['code']}")
        proc.check_returncode()
        return proc.stdout

    def result(*args):
        receipt = json.loads(run(*args, "--json"))
        assert receipt["ok"]
        return receipt["result"]

    with tempfile.TemporaryDirectory(prefix="beam-hf-fixture-") as tmp:
        root = Path(tmp) / "review café"
        root.mkdir()
        source, compact, lineage = [root / s for s in ("source.json", "compact.json", "lineage.json")]
        items = [{"type": "userMessage", "speaker": "p1", "text": "same café 🦊"},
                 {"type": "userMessage", "speaker": "p2", "text": "same café 🦊"}]
        items.extend({"type": "agentMessage", "text": f"synthetic middle {i} " * 25} for i in range(10))
        items.extend([{"type": "userMessage", "speaker": "p1", "text": "back again\u0085after newline"},
                      {"type": "agentMessage", "text": "fixture complete"}])
        source.write_text(json.dumps({"version": 3, "beamId": session_id, "source": "file",
            "updatedAt": "2026-01-01T00:00:00Z", "completed": True, "title": "Beam multiplayer sink fixture",
            "goal": {"objective": "Review the synthetic handoff", "status": "paused", "tokensUsed": 1},
            "items": items}, ensure_ascii=False), encoding="utf-8")
        lineage.write_bytes(run("compact", source, "--head", "2", "--tail", "2", "--out", compact, "--json"))
        assert json.loads(lineage.read_bytes())["result"]["report"]["compactedItems"] > 0
        display = ["--speaker-labels", "--lineage", str(lineage)]
        trace = run("export", compact, "--format", "hf", *display)
        rows = list(map(json.loads, trace.decode("utf-8").splitlines()))
        messages = [row["message"]["content"] for row in rows[1:]]
        assert "[p1] same café 🦊" in messages and "[p2] same café 🦊" in messages and "[p1] back again\u0085after newline" in messages
        assert rows[0]["beam"]["truncated"] and rows[0]["beam"]["goal"]["status"] == "paused"
        if check_loader:
            from datasets import load_dataset
            repo_dir = root / "dataset"
            (repo_dir / "traces").mkdir(parents=True)
            (repo_dir / "packets").mkdir()
            (repo_dir / "traces" / "fixture.jsonl").write_bytes(trace)
            (repo_dir / "packets" / "fixture.beam.json").write_bytes(compact.read_bytes())
            card = Path(__file__).resolve().parents[1] / "hugging-face" / "README.md"
            shutil.copyfile(card, repo_dir / "README.md")
            dataset = load_dataset(str(repo_dir), split="train", cache_dir=str(root / "datasets-cache"))
            assert len(dataset) == 1
            row = dataset[0]
            assert row["metadata"]["trace_type"] == "sts" and row["metadata"]["harness"] == "beam"
            assert row["session_id"] == rows[0]["id"]
            assert [m["content"] for m in row["messages"] if m["role"] == "user"] == [
                m for m in messages if m.startswith(("[p1]", "[p2]"))]
            assert row["num_user_messages"] == 3 and row["num_tool_calls"] == 0
            assert row["trace"] == trace.decode("utf-8")
        asset, archive = root / "review 添付.pdf", root / "bundle.zip"
        asset.write_bytes(b"%PDF-1.4\r\n%\xff\x00\x1a\r\n%%EOF\n")
        run("bundle", "create", compact, "--attach", asset, "--out", archive)
        args = [archive, "--to", "hf:"+repo, *display, "--include-packet", "--asset", "assets/01.pdf"]
        if viewer:
            args += ["--viewer", viewer]
        plan = result("sink", "plan", *args)
        files = plan["files"]
        assert len(files) == (5 if viewer else 4) and files[0]["digest"] == "sha256:"+hashlib.sha256(trace).hexdigest()
        if not publish:
            return {"planDigest": plan["planDigest"], "files": len(files), "hosted": False}
        from huggingface_hub import HfApi
        flags = ["--expect-plan", plan["planDigest"], "--hf-python", str(hf_python)]
        receipt = result("sink", "publish", *args, *flags)
        replay = result("sink", "publish", *args, *flags)
        assert replay["disposition"] == "unchanged" and replay["planDigest"] == receipt["planDigest"]
        if api is None:
            api = HfApi(endpoint="https://huggingface.co", token=True)
        packet_path = next(f["path"] for f in files if f["path"].startswith("packets/"))
        recovered = api.hf_hub_download(repo, packet_path, repo_type="dataset",
            revision=receipt["revision"], cache_dir=str(root / "download"))
        assert Path(recovered).read_bytes() == compact.read_bytes()
        run("open", recovered, "--in", "file", "--mode", "stage", "--out", root/"reference.md",
            "--expect-digest", receipt["packetDigest"])
        return {k: receipt[k] for k in ("revision", "planDigest", "url", "viewerUrl", "disposition")}


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--beam", default="beam")
    parser.add_argument("--dataset", required=True, help="owner/name")
    parser.add_argument("--publish", action="store_true", help="publish only the generated fixture")
    parser.add_argument("--check-loader", action="store_true", help="load the exported trace with HF Datasets and teich")
    parser.add_argument("--viewer", choices=["parquet"], help="publish one native viewer row with the trace")
    parser.add_argument("--session-id", default="ab"*16, help="synthetic Beam session ID (32 hex digits)")
    args = parser.parse_args()
    print(json.dumps(exercise(args.beam, args.dataset, args.publish, check_loader=args.check_loader,
                              viewer=args.viewer, session_id=args.session_id)))
