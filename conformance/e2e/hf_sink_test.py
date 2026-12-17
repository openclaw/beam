"""Exercise the official Hub SDK against a private Dataset HTTP fixture."""
import argparse
import base64
from collections import Counter
from concurrent.futures import ThreadPoolExecutor
import hashlib
import importlib.util
import json
import os
import shutil
import subprocess
import sys
import tempfile
import venv
import threading
import unittest
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path
from unittest.mock import patch
from urllib.parse import parse_qs, urlsplit

from huggingface_hub import CommitOperationAdd, HfApi

spec = importlib.util.spec_from_file_location("beam_hf", Path(__file__).resolve().parents[2] / "internal/sink/hf.py")
sink = importlib.util.module_from_spec(spec)
spec.loader.exec_module(sink)
fixture_spec = importlib.util.spec_from_file_location("fixture", Path(__file__).with_name("hf_sink_fixture.py"))
fixture = importlib.util.module_from_spec(fixture_spec)
fixture_spec.loader.exec_module(fixture)
BEAM = None
CHECK_VIEWER = False
REPO = "fixture/reviews"
ORIGINAL, PUBLISHED, LATER = "1" * 40, "2" * 40, "3" * 40


class Dataset(BaseHTTPRequestHandler):
    def log_message(self, *args):
        pass

    def reply(self, code, data, **headers):
        body = data if isinstance(data, bytes) else json.dumps(data).encode()
        self.send_response(code)
        self.send_header("Content-Length", str(len(body)))
        for key, value in headers.items():
            self.send_header(key, value)
        self.end_headers()
        if self.command != "HEAD":
            self.wfile.write(body)

    def do_GET(self):
        state = self.server.state
        url = urlsplit(self.path).path
        if url == "/api/datasets/" + REPO + "/revision/main":
            state["head_reads"] += 1
            if state["head_reads"] == 2 and "concurrent" in state:
                state["head"] = LATER
                state["snapshots"][LATER] = state["concurrent"]
            self.reply(200, {"id": REPO, "sha": state["head"], "private": state["private"]})
            return
        prefix = f"/datasets/{REPO}/resolve/"
        if url.startswith(prefix):
            revision, _, path = url[len(prefix):].partition("/")
            content = state["snapshots"].get(revision, {}).get(path)
            if content is not None:
                state["resolves"][(self.command, revision, path)] += 1
                oid = hashlib.sha1(f"blob {len(content)}\0".encode() + content).hexdigest()
                self.reply(200, content, **{"X-Repo-Commit": revision, "ETag": oid})
                return
        self.reply(404, {})
    do_HEAD = do_GET

    def do_POST(self):
        state = self.server.state
        url = urlsplit(self.path).path
        data = self.rfile.read(int(self.headers["Content-Length"]))
        prefix = "/api/datasets/" + REPO
        revision = url.removeprefix(prefix + "/paths-info/")
        if revision in state["snapshots"]:
            files = state["snapshots"][revision]
            if state["commits"] and state.pop("fail_readback", False):
                self.reply(404, {"error": "revision temporarily unavailable"})
                return
            paths = parse_qs(data.decode()).get("paths", [])
            entries = []
            for path in paths:
                if path == state.get("folder"):
                    entries.append({"type": "directory", "path": path, "oid": "b"*40})
                elif path in files:
                    data = files[path]
                    blob = hashlib.sha1(f"blob {len(data)}\0".encode() + data).hexdigest()
                    entry = {"type": "file", "path": path, "size": len(data), "oid": blob}
                    if path == state.get("lfs"):
                        entry.update(oid="f"*40, lfs={"oid": hashlib.sha256(data).hexdigest(),
                                                     "size": len(data), "pointerSize": 128})
                    if path == state.get("xet_only"):
                        entry.update(oid="e"*40, xetHash="f"*64)
                    entries.append(entry)
            self.reply(200, entries)
        elif url == prefix + "/preupload/main":
            self.reply(200, {"files": [{"path": f["path"], "uploadMode": "regular", "shouldIgnore": False}
                                       for f in json.loads(data)["files"]]})
        elif url == prefix + "/commit/main":
            barrier = state.get("commit_barrier")
            if barrier:
                barrier.wait(timeout=10)
            with state["commit_lock"]:
                self.commit(state, data)
        else:
            self.reply(404, {})

    def commit(self, state, data):
        header, *adds = map(json.loads, data.splitlines())
        if header["value"]["parentCommit"] != state["head"]:
            self.reply(412, {})
            return
        files = dict(state["snapshots"][state["head"]])
        for operation in adds:
            f = operation["value"]
            files[f["path"]] = base64.b64decode(f["content"])
            state["added"].append(f["path"])
        state["commits"] += 1
        revision = PUBLISHED if state["commits"] == 1 else f"{state['commits']+2:040x}"
        state["head"] = revision
        state["snapshots"][revision] = files
        if state.get("advance_after_commit"):
            state["head"] = LATER
            state["snapshots"][LATER] = {}
        if state.get("public_after_commit"):
            state["private"] = False
        if state.get("corrupt_after_commit"):
            files["assets/picture.png"] = b"wrong!!"
        if status := state.pop("lost_ack", None):
            self.reply(status, {"error": "commit acknowledgement unavailable"})
        else:
            self.reply(200, {"commitOid": revision, "commitUrl": self.server.origin + "/datasets/"+REPO+"/commit/"+revision})


def check_dataset(root, files):
    from datasets import load_dataset
    dataset_dir = root / "dataset"
    for path, data in files.items():
        target = dataset_dir / path
        target.parent.mkdir(exist_ok=True, parents=True)
        target.write_bytes(data)
    card = Path(__file__).resolve().parents[1] / "hugging-face-viewer/README.md"
    shutil.copyfile(card, dataset_dir / "README.md")
    rows = load_dataset(str(dataset_dir), split="train", cache_dir=str(root / "dataset-cache"))
    assert len(rows) == 2 and len(set(rows["session_id"])) == 2
    for row in rows:
        trace = files[row["file_path"]]
        header, *envelopes = map(json.loads, trace.decode().splitlines())
        assert row["trace"].encode() == trace and row["session_id"] == header["id"]
        assert row["harness"] == row["metadata"]["harness"] == "beam"
        assert row["metadata"]["trace_type"] == "sts"
        assert row["messages"] == [e["message"] for e in envelopes]
        assert row["prompt"] == "[p1] same café 🦊"
        assert row["sent_at"] is None and row["tools"] == []
        assert row["num_tool_calls"] == 0 and row["num_user_messages"] == 3


class HFSinkTest(unittest.TestCase):
    def setUp(self):
        self.server = ThreadingHTTPServer(("127.0.0.1", 0), Dataset)
        self.state = {"head": ORIGINAL, "private": True, "snapshots": {ORIGINAL: {}},
                      "commits": 0, "head_reads": 0, "added": [], "resolves": Counter(), "commit_lock": threading.Lock()}
        self.server.state = self.state
        self.server.origin = "http://127.0.0.1:%s" % self.server.server_port
        thread = threading.Thread(target=self.server.serve_forever, daemon=True)
        thread.start()
        self.addCleanup(self.server.server_close)
        self.addCleanup(self.server.shutdown)
        self.api = HfApi(endpoint=self.server.origin, token="fixture-token")
        self.files = {"traces/test.jsonl": b'{"type":"session"}\n', "assets/picture.png": b"fixture"}

    def publish(self):
        return sink.publish(self.api, REPO, self.files, CommitOperationAdd)

    def test_native_cli_round_trip(self):
        if not BEAM:
            self.skipTest("pass --beam to exercise the installed binary")
        with tempfile.TemporaryDirectory(prefix="beam-sdk-") as tmp:
            root = Path(tmp)
            env = root / "SDK with spaces"
            venv.EnvBuilder(with_pip=False).create(env)
            python = env / ("Scripts/python.exe" if os.name == "nt" else "bin/python")
            site = Path(subprocess.check_output(
                [python, "-I", "-c", "import sys, sysconfig; sys.stdout.buffer.write(sysconfig.get_path('purelib').encode('utf-8'))"],
                encoding="utf-8").strip())
            # Only the child interpreter uses the fixture origin. It runs Beam's
            # embedded helper and the real SDK with a synthetic login.
            deps = [path for path in sys.path if Path(path).name in ("site-packages", "dist-packages")]
            (site / "sdk.pth").write_text("\n".join([*deps, "import beam_fixture_api", ""]), encoding="utf-8")
            shim = f"""import huggingface_hub
class FixtureApi(huggingface_hub.HfApi):
    def __init__(self, *, endpoint, token):
        assert endpoint == "https://huggingface.co" and token is True
        super().__init__(endpoint={self.server.origin!r}, token="fixture-token")
huggingface_hub.HfApi = FixtureApi
"""
            (site / "beam_fixture_api.py").write_text(shim, encoding="utf-8")
            with patch.dict(os.environ, {"HF_ENDPOINT": "https://huggingface.co", "HF_TOKEN": "fixture-token",
                                         "HF_HOME": str(root / "hf-home")}):
                subprocess.run([python, "-I", "-B", "-c",
                                "from huggingface_hub import HfApi; "
                                "assert HfApi(endpoint='https://huggingface.co', token=True).endpoint == " +
                                repr(self.server.origin)], check=True)
                receipt = fixture.exercise(BEAM, REPO, True, hf_python=python, api=self.api, viewer="parquet")
                second = fixture.exercise(BEAM, REPO, True, hf_python=python, api=self.api, viewer="parquet",
                                          session_id="bc"*16)
            self.assertEqual(receipt["disposition"], "published")
            self.assertEqual(receipt["revision"], PUBLISHED)
            self.assertEqual(self.state["commits"], 2)
            self.assertEqual(self.state["head"], second["revision"])
            snapshot = self.state["snapshots"][second["revision"]]
            self.assertEqual(sum(path.startswith("viewer/") for path in snapshot), 2)
            self.assertEqual(sum(path.startswith("traces/") for path in snapshot), 2)
            if CHECK_VIEWER:
                check_dataset(root, snapshot)

            # A broken SDK install can print a diagnostic before raising.
            (site / "beam_fixture_api.py").unlink()
            (site / "sdk.pth").unlink()
            (site / "huggingface_hub.py").write_text(
                "print('SDK diagnostic')\nraise ImportError('missing dependency')\n", encoding="utf-8")
            sample = Path(__file__).resolve().parents[1] / "packet/example.beam.json"
            error = subprocess.run([BEAM, "sink", "publish", str(sample), "--to", "hf:" + REPO,
                                    "--hf-python", str(python), "--json"], capture_output=True)
            self.assertEqual(json.loads(error.stdout)["error"]["code"], "not_installed")
            self.assertEqual(error.returncode, 3)

    def test_commit_readback_and_replay(self):
        self.assertEqual(self.publish(), {"revision": PUBLISHED, "disposition": "published"})
        self.assertEqual(self.publish()["disposition"], "unchanged")
        self.assertEqual(self.state["snapshots"][PUBLISHED], self.files)
        self.assertEqual(self.state["commits"], 1)

    def test_lost_ack(self):
        self.state["lost_ack"] = 409
        self.assertEqual(self.publish()["disposition"], "reconciled")
        self.assertEqual(self.state["commits"], 1)

    def test_commit_acknowledged_before_failed_readback(self):
        self.state["fail_readback"] = True
        with self.assertRaises(sink.SinkError) as exc:
            self.publish()
        self.assertEqual(exc.exception.code, "needs_reconciliation")
        self.assertEqual(self.publish()["disposition"], "unchanged")
        self.assertEqual(self.state["commits"], 1)

    def test_public_and_missing(self):
        self.state["private"] = False
        with self.assertRaises(sink.SinkError) as exc:
            self.publish()
        self.assertEqual(exc.exception.code, "forbidden")
        with self.assertRaises(Exception):
            sink.publish(self.api, "fixture/absent", self.files, CommitOperationAdd)
        self.assertEqual(self.state["commits"], 0)

    def test_same_size_wrong_bytes(self):
        self.state["snapshots"][ORIGINAL]["assets/picture.png"] = b"wrong!!"
        with self.assertRaises(sink.SinkError) as exc:
            self.publish()
        self.assertEqual(exc.exception.code, "conflict")
        self.assertEqual(self.state["commits"], 0)


    def mixed_sync(self, *, expected_parent_gets=0):
        asset = "assets/picture.png"
        self.state["snapshots"][ORIGINAL][asset] = self.files[asset]
        self.assertEqual(self.publish()["revision"], PUBLISHED)
        self.assertEqual(self.state["added"], ["traces/test.jsonl"])
        gets = self.state["resolves"]
        self.assertEqual(gets["GET", ORIGINAL, asset], expected_parent_gets)
        for path in self.files:
            self.assertEqual(gets["GET", PUBLISHED, path], 1)

    def test_partial_git_sync_downloads_each_object_once(self):
        self.mixed_sync()

    def test_partial_lfs_sync_compares_content_digest(self):
        self.state["lfs"] = "assets/picture.png"
        self.mixed_sync()

    def test_partial_unknown_xet_identity_reads_parent_bytes(self):
        self.state["xet_only"] = "assets/picture.png"
        self.mixed_sync(expected_parent_gets=1)

    def test_directory_at_planned_path(self):
        self.state["folder"] = "assets/picture.png"
        with self.assertRaises(sink.SinkError) as exc:
            self.publish()
        self.assertEqual(exc.exception.code, "conflict")
        self.assertFalse(self.state["added"])

    def test_two_publishers_race_for_the_same_parent(self):
        self.state["commit_barrier"] = threading.Barrier(2)
        def publish():
            client = HfApi(endpoint=self.server.origin, token="fixture-token")
            return sink.publish(client, REPO, self.files, CommitOperationAdd)
        with ThreadPoolExecutor(max_workers=2) as pool:
            futures = [pool.submit(publish) for _ in range(2)]
            results = [future.result(timeout=20) for future in futures]
        self.assertCountEqual([r["disposition"] for r in results], ["published", "reconciled"])
        self.assertTrue(all(r["revision"] == PUBLISHED for r in results))
        self.assertEqual(self.state["commits"], 1)
        self.assertEqual(self.state["snapshots"][PUBLISHED], self.files)

    def test_distinct_trace_plans_survive_parent_race_and_replay(self):
        self.state["commit_barrier"] = threading.Barrier(2)
        plans = [{f"traces/{key}.jsonl": key.encode(), f"viewer/{key}.parquet": key.encode()} for key in ("a", "b")]
        def publish(files):
            client = HfApi(endpoint=self.server.origin, token="fixture-token")
            try:
                return sink.publish(client, REPO, files, CommitOperationAdd)["disposition"]
            except sink.SinkError as exc:
                return exc.code
        with ThreadPoolExecutor(max_workers=2) as pool:
            outcomes = list(pool.map(publish, plans))
        self.assertCountEqual(outcomes, ["published", "needs_reconciliation"])
        del self.state["commit_barrier"]
        self.assertEqual(publish(plans[outcomes.index("needs_reconciliation")]), "published")
        self.assertEqual([publish(files) for files in plans], ["unchanged", "unchanged"])
        self.assertEqual(self.state["commits"], 2)
        self.assertEqual(self.state["snapshots"][self.state["head"]], plans[0] | plans[1])

    def test_concurrent_identical_publish(self):
        self.state["concurrent"] = dict(self.files)
        self.assertEqual(self.publish(), {"revision": LATER, "disposition": "reconciled"})
        self.assertEqual(self.state["commits"], 0)

    def test_concurrent_unrelated_publish(self):
        self.state["concurrent"] = {"other.jsonl": b"another session"}
        with self.assertRaises(sink.SinkError) as exc:
            self.publish()
        self.assertEqual(exc.exception.code, "needs_reconciliation")
        self.assertEqual(self.state["commits"], 0)

    def test_commit_readback_survives_branch_advance(self):
        self.state["advance_after_commit"] = True
        self.assertEqual(self.publish(), {"revision": PUBLISHED, "disposition": "published"})
        for path in self.files:
            self.assertEqual(self.state["resolves"]["GET", PUBLISHED, path], 1)

    def test_visibility_lost_after_write(self):
        self.state["public_after_commit"] = True
        with self.assertRaises(sink.SinkError) as exc:
            self.publish()
        self.assertEqual(exc.exception.code, "needs_reconciliation")
        self.assertEqual(self.state["commits"], 1)
        self.assertFalse(self.state["resolves"])

    def test_corrupt_readback_after_write(self):
        self.state["corrupt_after_commit"] = True
        with self.assertRaises(sink.SinkError) as exc:
            self.publish()
        self.assertEqual(exc.exception.code, "needs_reconciliation")
        self.assertEqual(self.state["commits"], 1)

    def test_timeout_after_write(self):
        self.state["lost_ack"] = 408
        self.assertEqual(self.publish()["disposition"], "reconciled")
        self.assertEqual(self.state["commits"], 1)


if __name__ == "__main__":
    parser = argparse.ArgumentParser(add_help=False)
    parser.add_argument("--beam")
    parser.add_argument("--check-viewer", action="store_true")
    opts, rest = parser.parse_known_args()
    BEAM = opts.beam
    CHECK_VIEWER = opts.check_viewer
    unittest.main(argv=[sys.argv[0], *rest])
