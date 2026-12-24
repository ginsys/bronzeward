#!/usr/bin/env python3
"""The two rules of scripts/test/slow-init/observe.py that no cluster is needed for, on recorded input."""

import contextlib
import importlib.util
import io
import json
import pathlib
import sys
import tempfile

sys.dont_write_bytecode = True  # a __pycache__ beside observe.py fails the manifest check
path = pathlib.Path(__file__).resolve().parent / "slow-init" / "observe.py"
spec = importlib.util.spec_from_file_location("observe", path)
observe = importlib.util.module_from_spec(spec)
spec.loader.exec_module(observe)


def kustomization(*conditions):
    return {
        "type": "MODIFIED",
        "object": {
            "kind": "Kustomization",
            "metadata": {"namespace": "bronzeward", "name": "bronzeward-app"},
            "status": {"conditions": [{"type": t, "status": "True", "reason": "Progressing"} for t in conditions]},
        },
    }


# A condition that the object dropped is shown as removed, not with its last value.
last = {}
observe.changes(last, kustomization("Ready", "Reconciling"))
got = observe.changes(last, kustomization("Ready"))
assert got == [("bronzeward/Kustomization/bronzeward-app/Reconciling", "removed")], got

# No observation is a failure: the one path every read goes through.
for nothing in ([], None, ""):
    try:
        observe.seen(nothing, "a read with no result")
    except SystemExit as e:
        assert "no observation: a read with no result" in str(e), e
    else:
        raise AssertionError(f"{nothing!r} passed")

# One declaration is one write: a second exec on the same pod is somebody else's.
def request(second, resource, name, sub=""):
    return {
        "auditID": f"{second}",
        "requestReceivedTimestamp": f"2026-12-24T12:00:{second:02d}Z",
        "verb": "create",
        "user": {"username": "admin"},
        "objectRef": {"namespace": "bronzeward", "resource": resource, "subresource": sub, "name": name},
    }


with tempfile.TemporaryDirectory() as tmp:
    log, declared = pathlib.Path(tmp, "audit.log"), pathlib.Path(tmp, "declared.jsonl")
    requests = [request(0, "configmaps", "from"), request(10, "pods", "bao", "exec"), request(11, "pods", "bao", "exec"), request(20, "configmaps", "to")]
    log.write_text("".join(json.dumps(r) + "\n" for r in requests))
    start = observe.stamp(requests[1])
    declared.write_text(json.dumps({"ns": "bronzeward", "resource": "pods", "subresource": "exec", "name": "bao", "start": start, "end": start + 1}) + "\n")
    out = io.StringIO()
    with contextlib.redirect_stdout(out):
        status = observe.audit(declared, "from", "to", [log])
    assert status == 1 and out.getvalue().count("\nUNDECLARED") == 1, out.getvalue()

print("ok - slow-init observe")
