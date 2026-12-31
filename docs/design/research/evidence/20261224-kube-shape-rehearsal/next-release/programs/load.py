"""A person reading and writing while something is done to the installation.

    load.py LABEL CLUSTER    runs until ev/LABEL.stop exists, then writes ev/load-LABEL.{tsv,txt}

A read (the list of clusters, a new connection each) every 0.2 s; a write (one fragment saved again in
a draft of its own, over a kept connection) every 1 s; the Deployment's ready replicas every 1 s. Before
the loop, a read without a token is sent: it must be counted as failed.
"""
import collections
import functools
import itertools
import json
import os
import pathlib
import subprocess
import sys
import threading
import time

import api

label, cluster = sys.argv[1], sys.argv[2]
EV = api.E + "/ev"
stop = EV + f"/{label}.stop"
rows, lock = [], threading.Lock()
token = api.mint()


def note(kind, status, took):
    with lock:
        rows.append((time.time(), kind, str(status), took))


def attempt(kind, fn):
    start = time.time()
    try:
        status, head, data = fn()
    except Exception as e:  # the kind of failure is the result
        note(kind, type(e).__name__, time.time() - start)
        return None, None, None
    note(kind, status, time.time() - start)
    return status, head, data


def one(method, path, tok, body=None, headers=None):
    c = api.connect()
    try:
        return api.send(c, method, path, tok, body, headers)
    finally:
        c.close()


def refresh():
    global token
    while not os.path.exists(stop):
        time.sleep(60)
        token = api.mint()


def read():
    while not os.path.exists(stop):
        t = time.time()
        attempt("read", lambda: one("GET", "/api/v1/clusters", token))
        time.sleep(max(0, 0.2 - (time.time() - t)))


def write():
    status, head, d = api.call("POST", "/api/v1/drafts", {"cluster": cluster, "title": f"load {label}"})
    assert status == 201, (status, d)
    draft, etag, n, conn = d["id"], head.get("etag"), 0, None
    with open(EV + f"/{label}.draft", "w") as f:
        f.write(draft + "\n")
    while not os.path.exists(stop):
        t = time.time()
        n += 1
        conn = conn or api.connect()
        if etag is None:
            status, head, _ = attempt("draft-read", functools.partial(api.send, conn, "GET", f"/api/v1/drafts/{draft}", token))
            etag = (head or {}).get("etag") if status == 200 else None
            if status is None:
                conn.close()
                conn = None
        if etag is not None:
            doc = f"apiVersion: v1alpha1\nkind: SysctlConfig\nparams:\n  vm.bwsynth: \"{n}\"\n"
            status, head, data = attempt("write", functools.partial(
                api.send, conn, "PUT", f"/api/v1/drafts/{draft}/fragments/load", token,
                {"layer": "site", "document": doc}, {"If-Match": etag}))
            if status == 200:
                etag = head.get("etag")
            else:
                if status is not None:
                    note("write-body", data[:300].decode(errors="replace").replace("\t", " ").replace("\n", " "), 0)
                etag = None
                if status is None and conn:
                    conn.close()
                    conn = None
        time.sleep(max(0, 1 - (time.time() - t)))


def ready():
    while not os.path.exists(stop):
        r = subprocess.run(["kubectl", "--kubeconfig", api.E + "/kubeconfig", "-n", "bronzeward", "get", "deployment",
                            "bronzeward", "-o", "json"], check=False, capture_output=True, text=True)
        if r.returncode:
            note("ready", "unknown", 0)
        else:
            s = json.loads(r.stdout).get("status", {})
            note("ready", f'{s.get("readyReplicas", 0)}/{s.get("replicas", 0)}', 0)
        time.sleep(1)


attempt("control-no-token", lambda: one("GET", "/api/v1/clusters", None))
threads = [threading.Thread(target=f, daemon=True) for f in (read, write, ready)]
threading.Thread(target=refresh, daemon=True).start()
for t in threads:
    t.start()
for t in threads:
    t.join()


def stamp(t):
    return time.strftime("%H:%M:%S", time.gmtime(t)) + f".{int(t * 10) % 10}"


with open(EV + f"/load-{label}.tsv", "w") as f:
    for t, kind, status, took in rows:
        f.write(f"{stamp(t)}\t{kind}\t{status}\t{took:.3f}\n")
out = [f"window {stamp(rows[0][0])} to {stamp(rows[-1][0])} UTC"]
for kind in ("control-no-token", "read", "write", "draft-read"):
    mine = [r for r in rows if r[1] == kind]
    good = [r for r in mine if r[2] in ("200", "201")]
    bad = collections.Counter(r[2] for r in mine if r[2] not in ("200", "201"))
    gap = max((b[0] - a[0] for a, b in itertools.pairwise(good)), default=0)
    slow = max((r[3] for r in mine), default=0)
    out.append(f"{kind}: {len(mine)} requests, {sum(bad.values())} failed {dict(bad)}, "
               f"longest time between two successes {gap:.1f} s, slowest {slow:.1f} s")
states = collections.Counter(r[2] for r in rows if r[1] == "ready")
out.append(f"ready replicas/replicas, one sample a second: {dict(states)}")
text = "\n".join(out) + "\n"
pathlib.Path(EV, f"load-{label}.txt").write_text(text)
print(text)
