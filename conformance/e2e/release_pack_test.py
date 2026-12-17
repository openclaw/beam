"""Exercise the release packer with synthetic GoReleaser build metadata."""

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


class ReleasePackTest(unittest.TestCase):
    def test_all_platforms_reproduce_and_fail_atomically(self):
        with tempfile.TemporaryDirectory(prefix="Beam packing ") as directory:
            root = Path(directory)
            script = Path(__file__).resolve().parents[2] / "scripts" / "package-platforms.py"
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
            self.assertEqual(len(list(out.iterdir())), 22)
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
