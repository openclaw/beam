"""Exercise the official Hub SDK against a private Dataset HTTP fixture."""
import base64
import hashlib
import importlib.util
import json
import threading
import unittest
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path
from urllib.parse import parse_qs, urlsplit

from huggingface_hub import CommitOperationAdd, HfApi

spec = importlib.util.spec_from_file_location("beam_hf", Path(__file__).resolve().parents[2] / "internal/sink/hf.py")
sink = importlib.util.module_from_spec(spec)
spec.loader.exec_module(sink)
REPO = "fixture/reviews"
ORIGINAL, PUBLISHED = "1" * 40, "2" * 40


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
            self.reply(200, {"id": REPO, "sha": state["head"], "private": state["private"]})
            return
        prefix = f"/datasets/{REPO}/resolve/{state['head']}/"
        if url.startswith(prefix) and url[len(prefix):] in state["files"]:
            content = state["files"][url[len(prefix):]]
            oid = hashlib.sha1(f"blob {len(content)}\0".encode() + content).hexdigest()
            self.reply(200, content, **{"X-Repo-Commit": state["head"], "ETag": oid})
            return
        self.reply(404, {})
    do_HEAD = do_GET

    def do_POST(self):
        state = self.server.state
        url = urlsplit(self.path).path
        data = self.rfile.read(int(self.headers["Content-Length"]))
        prefix = "/api/datasets/" + REPO
        if url == prefix + "/paths-info/" + state["head"]:
            if state["commits"] and state.pop("fail_readback", False):
                self.reply(404, {"error": "revision temporarily unavailable"})
                return
            paths = parse_qs(data.decode()).get("paths", [])
            self.reply(200, [{"type": "file", "path": p, "size": len(state["files"][p]), "oid": "a"*40}
                             for p in paths if p in state["files"]])
        elif url == prefix + "/preupload/main":
            self.reply(200, {"files": [{"path": f["path"], "uploadMode": "regular", "shouldIgnore": False}
                                       for f in json.loads(data)["files"]]})
        elif url == prefix + "/commit/main":
            header, *adds = map(json.loads, data.splitlines())
            if header["value"]["parentCommit"] != state["head"]:
                self.reply(412, {})
                return
            for operation in adds:
                f = operation["value"]
                state["files"][f["path"]] = base64.b64decode(f["content"])
            state["commits"] += 1
            state["head"] = PUBLISHED
            if state.pop("lost_ack", False):
                self.reply(409, {"error": "commit acknowledgement unavailable"})
            else:
                self.reply(200, {"commitOid": PUBLISHED, "commitUrl": self.server.origin + "/datasets/"+REPO+"/commit/"+PUBLISHED})
        else:
            self.reply(404, {})


class HFSinkTest(unittest.TestCase):
    def setUp(self):
        self.server = ThreadingHTTPServer(("127.0.0.1", 0), Dataset)
        self.state = {"head": ORIGINAL, "private": True, "files": {}, "commits": 0}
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

    def test_commit_readback_and_replay(self):
        self.assertEqual(self.publish(), {"revision": PUBLISHED, "disposition": "published"})
        self.assertEqual(self.publish()["disposition"], "unchanged")
        self.assertEqual(self.state["files"], self.files)
        self.assertEqual(self.state["commits"], 1)

    def test_lost_ack(self):
        self.state["lost_ack"] = True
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
        self.state["files"]["assets/picture.png"] = b"wrong!!"
        with self.assertRaises(sink.SinkError) as exc:
            self.publish()
        self.assertEqual(exc.exception.code, "conflict")
        self.assertEqual(self.state["commits"], 0)


if __name__ == "__main__":
    unittest.main()
