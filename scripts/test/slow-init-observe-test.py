#!/usr/bin/env python3
"""The two rules of scripts/test/slow-init/observe.py that no cluster is needed for, on recorded input."""

import contextlib
import importlib.util
import io
import json
import pathlib
import subprocess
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

# A read that fails or finds nothing ends the hold as failed (2), never as "not yet" (1).
with tempfile.TemporaryDirectory() as tmp:
    empty = pathlib.Path(tmp, "empty.jsonl")
    empty.write_text("")
    for states_file in (empty, pathlib.Path(tmp, "absent.jsonl")):
        got = subprocess.run([sys.executable, "-I", str(path), "hold", str(states_file)], capture_output=True, check=False).returncode
        assert got == 2, (states_file.name, got)


# A pod read that lacks the server or OpenBao is no observation of the installation.
def pods(*containers):
    items = [{"metadata": {"namespace": "bronzeward", "name": f"bronzeward-{c}", "uid": c}, "status": {"containerStatuses": [{"name": c, "restartCount": 0}]}} for c in containers]
    return subprocess.run([sys.executable, "-I", str(path), "restarts"], input=json.dumps({"items": items}), text=True, capture_output=True, check=False).returncode


assert pods("server", "openbao") == 0
for lone in ("server", "openbao"):
    assert pods(lone) == 2, lone

# An audit log file that reads empty is a failed read.
with tempfile.TemporaryDirectory() as tmp:
    log = pathlib.Path(tmp, "audit.log")
    log.write_text("")
    try:
        observe.audit_events([log])
    except SystemExit as e:
        assert e.code == 2, e.code
    else:
        raise AssertionError("an empty audit log was read as no request")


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
