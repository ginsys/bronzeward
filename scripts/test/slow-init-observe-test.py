#!/usr/bin/env python3
"""The two rules of scripts/test/slow-init/observe.py that no cluster is needed for, on recorded input."""

import importlib.util
import pathlib
import sys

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

print("ok - slow-init observe")
