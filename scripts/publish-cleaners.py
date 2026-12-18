#!/usr/bin/env python3
"""Publish the verified cleaner packages to npm. Safe to rerun after a partial failure."""

import argparse
import base64
import hashlib
import json
from pathlib import Path
import subprocess


def published_integrity(spec):
    result = subprocess.run(["npm", "view", spec, "dist.integrity", "--json"], capture_output=True, text=True)
    if result.returncode:
        if "E404" in result.stdout + result.stderr:
            return None
        raise RuntimeError(f"could not look up {spec}: {result.stderr.strip()}")
    return json.loads(result.stdout) if result.stdout.strip() else None


def publish(assets):
    index = json.loads((assets / "cleaners.json").read_bytes())
    version = index["version"]
    pending = []
    for entry in index["platforms"].values():
        package = entry["npm"]
        archive = assets / package["archive"]
        integrity = "sha512-" + base64.b64encode(hashlib.sha512(archive.read_bytes()).digest()).decode("ascii")
        if integrity != package["integrity"]:
            raise ValueError(f"integrity mismatch for {archive.name}")
        spec = f"{package['package']}@{version}"
        existing = published_integrity(spec)
        if existing is None:
            pending.append((spec, archive))
        elif existing == integrity:
            print(f"{spec} is already published")
        else:
            raise ValueError(f"{spec} is already published with different bytes")
    tag = "next" if "-" in version else "latest"
    for spec, archive in pending:
        subprocess.run(["npm", "publish", str(archive.resolve()), "--access", "public", "--provenance", "--tag", tag],
                       check=True)
        print(f"published {spec}")


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("assets", type=Path)
    publish(parser.parse_args().assets)
