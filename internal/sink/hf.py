"""Embedded Hugging Face Dataset sink. stdin contains the plan then its exact files."""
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


def verify(api, repo, revision, files):
    # Stat at an immutable revision before downloading. Compare actual bytes;
    # Hub blob IDs can be Git object IDs or refer to LFS content.
    entries = api.get_paths_info(repo, list(files), revision=revision, repo_type="dataset")
    missing = set(files)
    with tempfile.TemporaryDirectory(prefix="beam-hf-readback-") as cache:
        for entry in entries:
            if entry.path not in missing or getattr(entry, "size", None) != len(files[entry.path]):
                raise SinkError("conflict")
            filename = api.hf_hub_download(repo, entry.path, revision=revision, repo_type="dataset",
                                           cache_dir=cache, force_download=True)
            with open(filename, "rb") as content:
                if content.read(len(files[entry.path]) + 1) != files[entry.path]:
                    raise SinkError("conflict")
            missing.remove(entry.path)
    return missing


def confirm_write(api, repo, files, revision=None):
    # Once a write was attempted, a failed read cannot establish that nothing
    # was stored. Reconcile at the returned commit, or at a fresh private head.
    try:
        head = private_head(api, repo)
        revision = revision or head
        if not re.fullmatch("[0-9a-f]{40}", revision) or verify(api, repo, revision, files):
            raise SinkError("needs_reconciliation")
        private_head(api, repo)
        return revision
    except SinkError:
        raise
    except Exception as exc:
        raise SinkError("needs_reconciliation") from exc


def publish(api, repo, files, addition):
    parent = private_head(api, repo)
    missing = verify(api, repo, parent, files)
    if not missing:
        private_head(api, repo)
        return {"revision": parent, "disposition": "unchanged"}
    # Never create a destination. A concurrent writer must either have
    # published these exact files or leave the operation for reconciliation.
    if private_head(api, repo) != parent:
        raise SinkError("needs_reconciliation")
    try:
        commit = api.create_commit(repo, repo_type="dataset", revision="main", parent_commit=parent,
                                   commit_message="Publish reviewed Beam artifacts",
                                   operations=[addition(path_in_repo=k, path_or_fileobj=v)
                                               for k, v in files.items() if k in missing])
    except Exception as exc:
        status = getattr(getattr(exc, "response", None), "status_code", None)
        if status in (401, 403, 404, 429) or (status is not None and status < 500 and status not in (409, 412)):
            raise
        return {"revision": confirm_write(api, repo, files), "disposition": "reconciled"}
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
        print(json.dumps(main()))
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
