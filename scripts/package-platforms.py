#!/usr/bin/env python3
"""Pack the GoReleaser binaries into native, npm and standalone cleaner downloads."""

import argparse
import base64
from contextlib import contextmanager
import gzip
import hashlib
import io
import json
from pathlib import Path
import re
import shutil
import tarfile
import tempfile
import zipfile

PLATFORMS = {"darwin": "darwin", "linux": "linux", "windows": "win32"}
ARCHITECTURES = {"amd64": "x64", "arm64": "arm64"}
NATIVE_DOCS = ("LICENSE", "README.md", "THIRD-PARTY-NOTICES.txt", "integrations/skill/SKILL.md")


def digest(path, algorithm="sha256"):
    with path.open("rb") as data:
        return hashlib.file_digest(data, algorithm).digest()


def npm_integrity(path):
    return "sha512-" + base64.b64encode(digest(path, "sha512")).decode("ascii")


@contextmanager
def gzip_output(path):
    # A fixed gzip header keeps checkout paths and build times out of the digest.
    with path.open("wb") as out, gzip.GzipFile(filename="", fileobj=out, mode="wb", compresslevel=9, mtime=0) as compressed:
        yield compressed


def native_inputs(dist):
    binaries = {}
    expected = {(os, arch, tool) for os in PLATFORMS for arch in ARCHITECTURES for tool in ("beam", "beam-clean")}
    for item in json.loads((dist / "artifacts.json").read_bytes()):
        if item["type"] != "Binary":
            continue
        key = item["goos"], item["goarch"], item["extra"]["ID"]
        path = Path(item["path"])
        if not path.is_absolute():
            # GoReleaser records paths relative to its build checkout.
            path = dist / path.relative_to("dist")
        path = path.resolve(strict=True)
        if key not in expected or key in binaries or not path.is_file() or not path.is_relative_to(dist.resolve()):
            raise ValueError(f"unexpected or duplicate binary {key}")
        binaries[key] = path
    if missing := expected - binaries.keys():
        raise ValueError(f"missing release binaries: {sorted(missing)}")
    return binaries


def tar_archive(path, entries):
    with gzip_output(path) as compressed, tarfile.open(mode="w|", fileobj=compressed, format=tarfile.USTAR_FORMAT) as archive:
        for name, data, mode in entries:
            member = tarfile.TarInfo(name)
            member.mode = mode
            if isinstance(data, Path):
                member.size = data.stat().st_size
                with data.open("rb") as src:
                    archive.addfile(member, src)
            else:
                member.size = len(data)
                archive.addfile(member, io.BytesIO(data))


def zip_archive(path, entries):
    with zipfile.ZipFile(path, "w") as archive:
        for name, data, mode in entries:
            member = zipfile.ZipInfo(name)
            member.create_system = 3
            member.external_attr = (0o100000 | mode) << 16
            member.compress_type = zipfile.ZIP_DEFLATED
            member.compress_level = 9
            with data.open("rb") as src, archive.open(member, "w") as dest:
                shutil.copyfileobj(src, dest)


def pack(dist, version, out):
    binaries = native_inputs(dist)
    source = Path(__file__).resolve().parents[1]
    docs = [(name, source / name, 0o644) for name in NATIVE_DOCS]
    shutil.copyfile(source / "CLEANER-NOTICE.txt", out / "CLEANER-NOTICE.txt")
    packages, cleaners = {}, {}
    for go_os, platform in PLATFORMS.items():
        for go_arch, arch in ARCHITECTURES.items():
            extension, executable = ("zip", "beam.exe") if go_os == "windows" else ("tar.gz", "beam")
            binary = binaries[go_os, go_arch, "beam"]
            native = out / f"beam_{version}_{go_os}_{go_arch}.{extension}"
            entries = [*docs, (executable, binary, 0o755)]
            if go_os == "windows":
                zip_archive(native, entries)
            else:
                tar_archive(native, entries)

            wrapper = out / f"beam-npm-{platform}-{arch}-{version}.tgz"
            package_name = f"@openclaw/beam-{platform}-{arch}"
            bin_path = "bin/" + executable
            metadata = {
                "name": package_name, "version": version, "description": "Platform binary for the Beam session portability CLI.",
                "license": "MIT", "os": [platform], "cpu": [arch], "bin": {"beam": bin_path},
                "files": ["bin", "LICENSE", "THIRD-PARTY-NOTICES.txt"],
            }
            tar_archive(wrapper, [
                ("package/package.json", (json.dumps(metadata, indent=2) + "\n").encode(), 0o644),
                ("package/" + bin_path, binary, 0o755),
                ("package/LICENSE", source / "LICENSE", 0o644),
                ("package/THIRD-PARTY-NOTICES.txt", source / "THIRD-PARTY-NOTICES.txt", 0o644),
            ])
            packages[f"{platform}-{arch}"] = {
                "package": package_name, "archive": wrapper.name, "sha256": digest(wrapper).hex(),
                "integrity": npm_integrity(wrapper),
                "executable": bin_path, "executableSha256": digest(binary).hex(),
            }

            cleaner = binaries[go_os, go_arch, "beam-clean"]
            archive = out / f"beam-clean_{version}_{go_os}_{go_arch}.gz"
            with cleaner.open("rb") as src, gzip_output(archive) as dest:
                shutil.copyfileobj(src, dest)
            cleaner_npm = out / f"beam-clean-npm-{platform}-{arch}-{version}.tgz"
            cleaner_name = f"@openclaw/beam-clean-{platform}-{arch}"
            cleaner_path = "bin/beam-clean" + (".exe" if go_os == "windows" else "")
            metadata = {
                "name": cleaner_name, "version": version,
                "description": f"Offline Beam cleaner for {platform} {arch}, used by OpenClaw.",
                "license": "MIT", "repository": {"type": "git", "url": "git+https://github.com/openclaw/beam.git"},
                "os": [platform], "cpu": [arch], "bin": {"beam-clean": cleaner_path},
                "files": ["bin", "LICENSE", "CLEANER-NOTICE.txt"],
            }
            tar_archive(cleaner_npm, [
                ("package/package.json", (json.dumps(metadata, indent=2) + "\n").encode(), 0o644),
                ("package/" + cleaner_path, cleaner, 0o755),
                ("package/LICENSE", source / "LICENSE", 0o644),
                ("package/CLEANER-NOTICE.txt", source / "CLEANER-NOTICE.txt", 0o644),
            ])
            cleaners[f"{platform}-{arch}"] = {
                "archive": archive.name, "bytes": archive.stat().st_size, "sha256": digest(archive).hex(),
                "executableBytes": cleaner.stat().st_size, "executableSha256": digest(cleaner).hex(),
                "npm": {
                    "package": cleaner_name, "archive": cleaner_npm.name,
                    "integrity": npm_integrity(cleaner_npm), "executable": cleaner_path,
                },
            }
            print(f"{platform}-{arch}: {binary.stat().st_size} executable bytes, {native.stat().st_size} native archive bytes")

    for name, index in (("platforms", {"version": version, "platforms": packages}),
                        ("cleaners", {"version": version, "protocol": 1, "platforms": cleaners})):
        (out / (name + ".json")).write_bytes((json.dumps(index, indent=2) + "\n").encode())
    sums = "".join(f"{digest(path).hex()}  {path.name}\n" for path in sorted(out.iterdir()))
    (out / "SHA256SUMS").write_bytes(sums.encode())


def package(dist, version, destination):
    if not re.fullmatch(r"\d+\.\d+\.\d+(?:-[\w.-]+)?", version):
        raise ValueError("expected a release version, without leading v")
    # Publish one complete set. A failed pack must never leave stale archives
    # beside the next run's checksum file.
    destination.parent.mkdir(parents=True, exist_ok=True)
    if destination.exists() and any(destination.iterdir()):
        raise ValueError("release destination must be empty")
    with tempfile.TemporaryDirectory(dir=destination.parent) as directory:
        stage = Path(directory) / "assets"
        stage.mkdir()
        pack(dist, version, stage)
        if destination.is_dir():
            destination.rmdir()
        stage.rename(destination)


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("dist", type=Path)
    parser.add_argument("version")
    parser.add_argument("destination", type=Path)
    args = parser.parse_args()
    package(args.dist, args.version, args.destination)
