"""A person reading and saving while the version is changed.

    load.py LABEL CLUSTER    runs until ev/LABEL.stop exists, then writes ev/load-LABEL.{tsv,txt}

A read (the list of clusters, a new connection each) every 0.2 s; a save (one fragment of a draft of
its own, with the revision it read, over a kept connection) every 1 s; the Deployment's ready replicas
every 1 s. A save with no answer is counted apart from a refused one, and the draft is read afterwards
to say whether it was stored. Before the loop a read without a token is sent: it must count as failed.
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
unanswered = []
token = api.mint()


def note(kind, status, took, extra=""):
    with lock:
        rows.append((time.time(), kind, str(status), took, extra))


def attempt(kind, fn, extra=""):
    start = time.time()
    try:
        status, head, data = fn()
    except Exception as e:  # the kind of failure is the result
        note(kind, type(e).__name__, time.time() - start, extra)
        return None, None, None
    note(kind, status, time.time() - start, extra)
    return status, head, data


def one(path, tok):
    c = api.connect()
    try:
        return api.send(c, "GET", path, tok)
    finally:
        c.close()


def refresh():
    global token
    while not os.path.exists(stop):
        token = api.mint()
        time.sleep(60)


def read():
    while not os.path.exists(stop):
        t = time.time()
        attempt("read", lambda: one("/api/v1/clusters", token))
        time.sleep(max(0, 0.2 - (time.time() - t)))


def write():
    status, head, d = api.call("POST", "/api/v1/drafts", {"cluster": cluster, "title": f"load {label}"})
    assert status == 201, (status, d)
    draft, etag, n, conn, lost = d["id"], head.get("etag"), 0, None, None
    pathlib.Path(EV, f"{label}.draft").write_text(draft + "\n")
    while not os.path.exists(stop):
        t = time.time()
        conn = conn or api.connect()
        if etag is None:
            status, head, data = attempt("draft-read", functools.partial(api.send, conn, "GET", f"/api/v1/drafts/{draft}", token))
            if status == 200:
                etag = head.get("etag")
                if lost is not None:
                    unanswered.append((lost, f'vm.bwsynth: \\"{lost}\\"' in data.decode() or f'vm.bwsynth: "{lost}"' in data.decode()))
                    pathlib.Path(EV, f"{label}.lost-{lost}.json").write_bytes(data)
                    lost = None
            elif status is None:
                conn.close()
                conn = None
        if etag is not None:
            n += 1
            doc = f"apiVersion: v1alpha1\nkind: SysctlConfig\nparams:\n  vm.bwsynth: \"{n}\"\n"
            status, head, data = attempt("save", functools.partial(
                api.send, conn, "PUT", f"/api/v1/drafts/{draft}/fragments/load", token,
                {"layer": "site", "document": doc}, {"If-Match": etag}), str(n))
            if status == 200:
                etag = head.get("etag")
            else:
                etag = None
                if status is None:
                    lost = n
                    conn.close()
                    conn = None
                else:
                    note("save-body", data[:300].decode(errors="replace").replace("\t", " ").replace("\n", " "), 0, str(n))
        time.sleep(max(0, 1 - (time.time() - t)))


def ready():
    while not os.path.exists(stop):
        r = subprocess.run(["kubectl", "--kubeconfig", api.E + "/kubeconfig", "-n", "bronzeward", "get",
                            "deployments,pods", "-o", "json"], check=False, capture_output=True, text=True)
        if r.returncode:
            note("ready", "unknown", 0)
        else:
            items = json.loads(r.stdout)["items"]
            s = next(i for i in items if i["kind"] == "Deployment" and i["metadata"]["name"] == "bronzeward").get("status", {})
            pods = []
            for p in items:
                if p["kind"] != "Pod" or p["metadata"].get("labels", {}).get("app.kubernetes.io/name") != "bronzeward":
                    continue
                ok = any(c["type"] == "Ready" and c["status"] == "True" for c in p.get("status", {}).get("conditions", []))
                state = "terminating" if p["metadata"].get("deletionTimestamp") else ("ready" if ok else "not-ready")
                pods.append(p["metadata"]["name"].removeprefix("bronzeward-") + "=" + state)
            note("ready", f'{s.get("readyReplicas", 0)}/{s.get("replicas", 0)}', 0, " ".join(sorted(pods)))
        time.sleep(1)


attempt("control-no-token", lambda: one("/api/v1/clusters", None))
threads = [threading.Thread(target=f, daemon=True) for f in (read, write, ready)]
threading.Thread(target=refresh, daemon=True).start()
for t in threads:
    t.start()
for t in threads:
    t.join()


def stamp(t):
    return time.strftime("%H:%M:%S", time.gmtime(t)) + f".{int(t * 10) % 10}"


with open(EV + f"/load-{label}.tsv", "w") as f:
    for t, kind, status, took, extra in rows:
        f.write(f"{stamp(t)}\t{kind}\t{status}\t{took:.3f}\t{extra}\n")
out = [f"window {stamp(rows[0][0])} to {stamp(rows[-1][0])} UTC"]
for kind in ("control-no-token", "read", "save", "draft-read"):
    mine = [r for r in rows if r[1] == kind]
    good = [r for r in mine if r[2] in ("200", "201")]
    refused = collections.Counter(r[2] for r in mine if r[2].isdigit() and r[2] not in ("200", "201"))
    none = collections.Counter(r[2] for r in mine if not r[2].isdigit())
    gap = max((b[0] - a[0] for a, b in itertools.pairwise(good)), default=0)
    slow = max((r[3] for r in mine), default=0)
    out.append(f"{kind}: {len(mine)} requests, {sum(refused.values())} refused {dict(refused)}, "
               f"{sum(none.values())} with no answer {dict(none)}, "
               f"longest time between two successes {gap:.1f} s, slowest {slow:.1f} s")
for n, stored in unanswered:
    out.append(f"save {n} got no answer; read afterwards: {'stored' if stored else 'not stored'}")
states = collections.Counter(r[2] for r in rows if r[1] == "ready")
out.append(f"ready/replicas of the Deployment, one sample a second: {dict(states)}")
text = "\n".join(out) + "\n"
pathlib.Path(EV, f"load-{label}.txt").write_text(text)
print(text)
