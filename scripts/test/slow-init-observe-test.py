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
        assert e.code == 2, e.code  # never 1, which the hold reads as "not yet"
    else:
        raise AssertionError(f"{nothing!r} passed")

def request(second, resource, name, sub="", namespace="bronzeward"):
    return {
        "auditID": f"{second}",
        "requestReceivedTimestamp": f"2026-12-24T12:00:{second:02d}Z",
        "verb": "create",
        "user": {"username": "admin"},
        "objectRef": {"namespace": namespace, "resource": resource, "subresource": sub, "name": name},
    }


def audit(requests, declarations):
    with tempfile.TemporaryDirectory() as tmp:
        log, declared = pathlib.Path(tmp, "audit.log"), pathlib.Path(tmp, "declared.jsonl")
        log.write_text("".join(json.dumps(r) + "\n" for r in requests))
        start = observe.stamp(request(10, "pods", "bao"))
        declared.write_text("".join(json.dumps({"ns": "bronzeward", "resource": r, "subresource": s, "name": n, "start": start, "end": start + 1}) + "\n" for r, s, n in declarations))
        out = io.StringIO()
        with contextlib.redirect_stdout(out):
            status = observe.audit(declared, "from", "to", [log])
    return status, out.getvalue()


opening, closing = request(0, "configmaps", "from", namespace="default"), request(20, "configmaps", "to", namespace="default")
exec_ = ("pods", "exec", "bao")
assert audit([opening, request(10, "pods", "bao", "exec"), closing], [exec_])[0] == 0

# One declaration is one write: a second exec on the same pod is somebody else's.
status, out = audit([opening, request(10, "pods", "bao", "exec"), request(11, "pods", "bao", "exec"), closing], [exec_])
assert status == 1 and out.count("\nUNDECLARED") == 1, out

# A declared write that the log does not hold means the log is not complete.
status, out = audit([opening, closing], [exec_])
assert status == 1 and "\nMISSING" in out, out

# Only a marker's own create is left out, not another object of its name.
status, out = audit([opening, request(10, "secrets", "to"), closing], [])
assert status == 1 and out.count("\nUNDECLARED") == 1, out

print("ok - slow-init observe")
