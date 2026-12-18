"""Exercise the release packer and npm publisher with synthetic build metadata."""

import base64
import gzip
import hashlib
import json
import os
from pathlib import Path
import shutil
import subprocess
import sys
import tarfile
import tempfile
import unittest
import zipfile


SCRIPTS = Path(__file__).resolve().parents[2] / "scripts"

# Answers `npm view` from a JSON registry and records `npm publish`.
FAKE_NPM = """#!{python}
import json, pathlib, sys
state = pathlib.Path({state!r})
registry = json.loads(state.read_text())
command, target, *options = sys.argv[1:]
if command == "view":
    if target == registry.get("offline"):
        sys.exit("npm error code ECONNRESET")
    if target not in registry["published"]:
        sys.exit("npm error code E404")
    print(json.dumps(registry["published"][target]))
else:
    registry["calls"].append([pathlib.Path(target).name, *options])
    state.write_text(json.dumps(registry))
"""


class ReleasePackTest(unittest.TestCase):
    @unittest.skipIf(os.name == "nt", "the stand-in npm is a POSIX script")
    def test_publisher_resumes_and_refuses_changed_bytes(self):
        with tempfile.TemporaryDirectory(prefix="Beam publishing ") as directory:
            root = Path(directory)
            state, npm = root / "registry.json", root / "bin" / "npm"
            npm.parent.mkdir()
            npm.write_text(FAKE_NPM.format(python=sys.executable, state=str(state)))
            npm.chmod(0o755)
            packages = {}
            for target in ("linux-x64", "darwin-arm64"):
                archive = root / f"{target}.tgz"
                archive.write_bytes(target.encode())
                integrity = "sha512-" + base64.b64encode(hashlib.sha512(target.encode()).digest()).decode()
                packages[target] = {"npm": {"package": f"@openclaw/beam-clean-{target}", "archive": archive.name,
                                            "integrity": integrity}}

            def publish(version, published, offline=None):
                (root / "cleaners.json").write_text(json.dumps({"version": version, "platforms": packages}))
                state.write_text(json.dumps({"published": published, "offline": offline, "calls": []}))
                result = subprocess.run([sys.executable, "-I", "-B", SCRIPTS / "publish-cleaners.py", root],
                                        env={**os.environ, "PATH": f"{npm.parent}{os.pathsep}{os.environ['PATH']}"},
                                        capture_output=True, text=True)
                return result, json.loads(state.read_text())["calls"]

            done = {"@openclaw/beam-clean-linux-x64@1.2.3": packages["linux-x64"]["npm"]["integrity"]}
            result, calls = publish("1.2.3", done)
            self.assertEqual(result.returncode, 0, result.stderr)
            self.assertEqual(calls, [["darwin-arm64.tgz", "--access", "public", "--provenance", "--tag", "latest"]])
            result, calls = publish("1.2.3-rc.1", {})
            self.assertEqual([call[-1] for call in calls], ["next", "next"])
            result, calls = publish("1.2.3", {"@openclaw/beam-clean-darwin-arm64@1.2.3": "sha512-other"})
            self.assertIn("different bytes", result.stderr)
            self.assertEqual(calls, [])
            result, calls = publish("1.2.3", {}, offline="@openclaw/beam-clean-linux-x64@1.2.3")
            self.assertNotEqual(result.returncode, 0)
            self.assertEqual(calls, [])

    def test_all_platforms_reproduce_and_fail_atomically(self):
        with tempfile.TemporaryDirectory(prefix="Beam packing ") as directory:
            root = Path(directory)
            script = SCRIPTS / "package-platforms.py"
            entrypoint = root / "scripts" / script.name
            entrypoint.parent.mkdir()
            shutil.copyfile(script, entrypoint)
            docs = ["LICENSE", "README.md", "THIRD-PARTY-NOTICES.txt", "integrations/skill/SKILL.md"]
            for doc in [*docs, "CLEANER-NOTICE.txt"]:
                path = root / doc
                path.parent.mkdir(parents=True, exist_ok=True)
                path.write_bytes(doc.encode())

            dist = root / "dist"
            records = []
            for system in ("darwin", "linux", "windows"):
                for arch in ("amd64", "arm64"):
                    for tool in ("beam", "beam-clean"):
                        name = tool + (".exe" if system == "windows" else "")
                        path = dist / (system + "_" + arch) / name
                        path.parent.mkdir(parents=True, exist_ok=True)
                        path.write_bytes((system + arch + tool).encode() * 124)
                        records.append({"type": "Binary", "path": str(path.relative_to(root)),
                                        "goos": system, "goarch": arch, "extra": {"ID": tool}})
            metadata = dist / "artifacts.json"
            metadata.write_text(json.dumps(records))

            def run(out, check=True):
                return subprocess.run([sys.executable, "-I", "-B", entrypoint, dist, "1.2.3", out],
                                      cwd=entrypoint.parent, capture_output=True, check=check)

            out = root / "assets"
            run(out)
            self.assertEqual(len(list(out.iterdir())), 28)
            for line in (out / "SHA256SUMS").read_text().splitlines():
                digest, name = line.split()
                self.assertEqual(digest, hashlib.sha256((out / name).read_bytes()).hexdigest())
            with tarfile.open(out / "beam_1.2.3_linux_amd64.tar.gz") as a:
                self.assertEqual(set(a.getnames()), {"beam", *docs})
                self.assertEqual(a.getmember("beam").mode, 0o755)
                self.assertEqual(a.extractfile("beam").read(), b"linuxamd64beam" * 124)
            with zipfile.ZipFile(out / "beam_1.2.3_windows_arm64.zip") as a:
                self.assertEqual(set(a.namelist()), {"beam.exe", *docs})
                self.assertEqual(a.read("beam.exe"), b"windowsarm64beam" * 124)
                self.assertEqual(a.getinfo("beam.exe").external_attr >> 16, 0o100755)
            self.assertEqual(gzip.decompress((out / "beam-clean_1.2.3_darwin_arm64.gz").read_bytes()),
                             b"darwinarm64beam-clean" * 124)
            with tarfile.open(out / "beam-clean-npm-win32-x64-1.2.3.tgz") as a:
                self.assertEqual(set(a.getnames()), {"package/" + name for name in
                                 ("package.json", "bin/beam-clean.exe", "LICENSE", "CLEANER-NOTICE.txt")})
                self.assertEqual(a.getmember("package/bin/beam-clean.exe").mode, 0o755)
                self.assertEqual(a.extractfile("package/bin/beam-clean.exe").read(), b"windowsamd64beam-clean" * 124)

            for record in records:
                os.utime(root / record["path"], (100, 100))
            metadata.write_text(json.dumps(records[::-1]))
            second = root / "second"
            run(second)
            self.assertEqual({p.name: p.read_bytes() for p in out.iterdir()},
                             {p.name: p.read_bytes() for p in second.iterdir()})
            metadata.write_text(json.dumps(records[:-1]))
            rejected = root / "incomplete"
            self.assertNotEqual(run(rejected, check=False).returncode, 0)
            self.assertFalse(rejected.exists())


if __name__ == "__main__":
    unittest.main()
