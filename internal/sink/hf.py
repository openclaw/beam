"""Embedded Hugging Face Dataset sink. stdin contains the plan then its exact files."""
from contextlib import redirect_stdout
import hashlib
import json
import os
import re
import sys
import tempfile


class SinkError(Exception):
    def __init__(self, code):
        self.code = code


def private_head(api, repo):
    info = api.dataset_info(repo, revision="main", expand=["private", "sha"])
    if info.private is not True or info.id != repo:
        raise SinkError("forbidden")
    if not isinstance(info.sha, str) or not re.fullmatch("[0-9a-f]{40}", info.sha):
        raise SinkError("unsupported_version")
    return info.sha


def same_object(entry, data):
    # Git blobs hash the object header and content. LFS/Xet-backed files can
    # expose the content SHA-256 as LFS metadata; a Xet hash is a different ID.
    if entry.lfs is not None:
        return entry.lfs.sha256 == hashlib.sha256(data).hexdigest()
    if entry.xet_hash or not re.fullmatch("[0-9a-f]{40}", entry.blob_id or ""):
        return None
    digest = hashlib.sha1(f"blob {len(data)}\0".encode(), usedforsecurity=False)
    digest.update(data)
    return digest.hexdigest() == entry.blob_id


def check_bytes(filename, expected):
    view = memoryview(expected)
    with open(filename, "rb") as content:
        for offset in range(0, len(view), 256 * 1024):
            chunk = view[offset:offset + 256 * 1024]
            if content.read(len(chunk)) != chunk:
                raise SinkError("conflict")
        if content.read(1):
            raise SinkError("conflict")


def verify(api, repo, revision, files, *, preflight=False):
    entries = api.get_paths_info(repo, list(files), revision=revision, repo_type="dataset")
    missing = set(files)
    for entry in entries:
        if entry.path not in missing or getattr(entry, "size", None) != len(files[entry.path]):
            raise SinkError("conflict")
        missing.remove(entry.path)

    with tempfile.TemporaryDirectory(prefix="beam-hf-") as cache:
        for entry in entries:
            data = files[entry.path]
            # For a partial plan the commit will receive a full byte readback.
            # Compare supported object IDs here to avoid downloading it twice.
            if preflight and missing:
                matches = same_object(entry, data)
                if matches is False:
                    raise SinkError("conflict")
                if matches is True:
                    continue
            filename = api.hf_hub_download(repo, entry.path, revision=revision, repo_type="dataset",
                                           cache_dir=cache, force_download=True)
            check_bytes(filename, data)
    return missing


def confirm_write(api, repo, files, revision=None):
    # After a write attempt, an unavailable or inconsistent readback cannot
    # establish whether the data landed. Never resubmit the write here.
    try:
        head = private_head(api, repo)
        if revision is None:
            revision = head
        if not isinstance(revision, str) or not re.fullmatch("[0-9a-f]{40}", revision):
            raise SinkError("needs_reconciliation")
        if verify(api, repo, revision, files):
            raise SinkError("needs_reconciliation")
        private_head(api, repo)
        return revision
    except Exception as exc:
        raise SinkError("needs_reconciliation") from exc


def publish(api, repo, files, addition):
    parent = private_head(api, repo)
    missing = verify(api, repo, parent, files, preflight=True)
    head = private_head(api, repo)
    if not missing:
        return {"revision": parent, "disposition": "unchanged"}
    if head != parent:
        # Another publisher may have finished this plan during preflight.
        return {"revision": confirm_write(api, repo, files, head), "disposition": "reconciled"}
    try:
        commit = api.create_commit(repo, repo_type="dataset", revision="main", parent_commit=parent,
                                   commit_message="Publish reviewed Beam artifacts",
                                   operations=[addition(path_in_repo=k, path_or_fileobj=v)
                                               for k, v in files.items() if k in missing])
    except Exception as exc:
        status = getattr(getattr(exc, "response", None), "status_code", None)
        if status is not None and 400 <= status < 500 and status not in (408, 409, 412):
            raise
        return {"revision": confirm_write(api, repo, files), "disposition": "reconciled"}
    if not commit.oid:
        raise SinkError("needs_reconciliation")
    return {"revision": confirm_write(api, repo, files, commit.oid), "disposition": "published"}


def main():
    from huggingface_hub import CommitOperationAdd, HfApi

    plan = json.loads(sys.stdin.buffer.readline())
    files = {}
    for spec in plan["files"]:
        data = sys.stdin.buffer.read(spec["bytes"])
        if len(data) != spec["bytes"] or "sha256:" + hashlib.sha256(data).hexdigest() != spec["digest"]:
            raise SinkError("source_changed")
        files[spec["path"]] = data
    if sys.stdin.buffer.read(1):
        raise SinkError("source_changed")
    # The user's HF login belongs to the official origin. Never derive a
    # credential destination from a reviewed packet or a configurable mirror.
    if os.environ.get("HF_ENDPOINT", "https://huggingface.co").rstrip("/") != "https://huggingface.co":
        raise SinkError("unsupported_version")
    api = HfApi(endpoint="https://huggingface.co", token=True)
    return publish(api, plan["destination"], files, CommitOperationAdd)


if __name__ == "__main__":
    try:
        # SDK lazy imports can print diagnostics before raising ImportError.
        # Reserve stdout for one machine-readable acknowledgement.
        with redirect_stdout(sys.stderr):
            result = main()
        print(json.dumps(result))
    except ImportError:
        print(json.dumps({"error": "not_installed"}))
    except SinkError as exc:
        print(json.dumps({"error": exc.code}))
    except Exception as exc:
        # Hub diagnostics can include local paths and credentials. Return the
        # machine outcome only; a caller can retry after checking its HF login.
        status = getattr(getattr(exc, "response", None), "status_code", None)
        errors = {400: "invalid_input", 401: "authentication_required", 403: "forbidden",
                  404: "unavailable", 409: "needs_reconciliation", 412: "needs_reconciliation", 429: "rate_limited"}
        code = "authentication_required" if type(exc).__name__ == "LocalTokenNotFoundError" else errors.get(status, "transport_failure")
        print(json.dumps({"error": code}))
