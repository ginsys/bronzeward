#!/usr/bin/env python3
"""What the slow initialisation test reads (scripts/test/slow-init-cluster.sh, ginsys/bronzeward#1610).

watch KUBECONFIG OUT            write every change of state of the two installations, until killed
hold EVENTS                     0 the hold may end, 1 not yet, 2 it failed
report EVENTS OUT T_APPLY NAMESPACE=T_SETUP...
restarts                        pods (stdin, JSON): one line for each container
audit DECLARED BEFORE AFTER AUDIT...
                                the writes between marker ConfigMaps BEFORE and AFTER by the user who
                                made them; 1 if one is not declared, 3 if the log does not hold both
                                markers (unknown)
events                          the warnings among the Kubernetes events (stdin, JSON)
scan SECRETS FILE...            count secret values, OpenBao tokens, and this computer's home path,
                                user and host name in the files; 1 if any

A read that observed nothing is a failure (seen), never a pass.
"""

import base64
import codecs
import datetime
import getpass
import json
import pathlib
import re
import socket
import subprocess
import sys
import tempfile
import threading
import time
import traceback

NAMESPACES = ("bronzeward", "bronzeward-job")
KINDS = (
    "ocirepositories.source.toolkit.fluxcd.io",
    "kustomizations.kustomize.toolkit.fluxcd.io",
    "resourcesets.fluxcd.controlplane.io",
    "deployments.apps",
    "statefulsets.apps",
    "jobs.batch",
    "pods",
)
# What has to be reported before the set-up: each is a timeout, not an earlier failure.
FAILURES = (
    ("Kustomization/bronzeward-app/Ready", r"False\|HealthCheckFailed\|.*timeout waiting for"),
    ("ResourceSet/bronzeward/Ready", r'False\|ReconciliationFailed\|.*step "apply" health check failed: timeout waiting for'),
    ("Deployment/bronzeward/Progressing", r"False\|ProgressDeadlineExceeded\|"),
)


def seen(value, what):
    if not value:
        print(f"no observation: {what}", file=sys.stderr)
        raise SystemExit(2)  # never 1, which the hold reads as "not yet"
    return value


def short(text):
    return " ".join(str(text).split())[:600]


def states(obj):
    """The state of one object, as {aspect: value}."""
    kind, status = obj["kind"], obj.get("status", {})
    out = {}
    for c in status.get("conditions", []):
        if kind != "Pod" or c["type"] == "Ready":
            out[c["type"]] = f"{c['status']}|{c.get('reason', '')}|{short(c.get('message', ''))}"
    if kind == "Pod":
        parts = [status.get("phase", "")]
        for c in status.get("initContainerStatuses", []) + status.get("containerStatuses", []):
            waiting = c.get("state", {}).get("waiting", {}).get("reason", "")
            parts.append(f"{c['name']}:ready={c['ready']},restarts={c['restartCount']}" + (f",{waiting}" if waiting else ""))
        out["containers"] = " ".join(parts)
    if kind == "StatefulSet":
        out["replicas"] = f"ready={status.get('readyReplicas', 0)}"
    if kind == "Job":
        out["pods"] = " ".join(f"{k}={status.get(k, 0)}" for k in ("active", "ready", "succeeded", "failed"))
    return out


def changes(last, event):
    """What one watch event changed, as [(key, value)]; last holds every key's value and is updated."""
    obj = event["object"]
    meta = obj.get("metadata", {})
    if meta.get("namespace") not in NAMESPACES:
        return []
    head = f"{meta['namespace']}/{obj['kind']}/{meta['name']}/"
    known = [key[len(head) :] for key in last if key.startswith(head)]
    if event["type"] == "DELETED":
        found = dict.fromkeys(known, "deleted")
    else:
        found = dict.fromkeys(known, "removed") | states(obj)
    out = [(head + aspect, value) for aspect, value in found.items() if last.get(head + aspect) != value]
    last.update(out)
    return out


def watch(kubeconfig, out):
    with open(out, "a", encoding="utf-8") as log:
        lock, last = threading.Lock(), {}

        def one(kind):
            decoder = json.JSONDecoder()
            while True:  # a watch ends on the API server's own time limit: start it again
                text = codecs.getincrementaldecoder("utf-8")()
                buffer = ""
                p = subprocess.Popen(
                    ["kubectl", "--kubeconfig", kubeconfig, "get", kind, "-A", "--watch", "--output-watch-events", "-o", "json"],
                    stdout=subprocess.PIPE,
                )
                while chunk := p.stdout.read1(65536):
                    buffer += text.decode(chunk)
                    while True:
                        buffer = buffer.lstrip()
                        try:
                            event, end = decoder.raw_decode(buffer)
                        except ValueError:
                            break
                        buffer = buffer[end:]
                        with lock:
                            now = round(time.time(), 1)
                            log.writelines(json.dumps({"t": now, "key": key, "value": value}) + "\n" for key, value in changes(last, event))
                            log.flush()
                p.wait()
                time.sleep(2)

        threads = [threading.Thread(target=one, args=(kind,), daemon=True) for kind in KINDS]
        for t in threads:
            t.start()
        while all(t.is_alive() for t in threads):
            time.sleep(5)
    return 1  # one kind is no longer read: the watcher ends, and the script sees that it did


def load(path):
    text = pathlib.Path(path).read_text(encoding="utf-8")
    return [json.loads(line) for line in text.split("\n")[:-1]]  # the last line may be half written


def current(events):
    return {e["key"]: e["value"] for e in events}


def first(events, key, pattern, since=0.0):
    for e in events:
        if e["key"] == key and e["t"] >= since and re.match(pattern, e["value"]):
            return e["t"]
    return None


def created(events, namespace):
    for e in events:
        if e["key"].startswith(f"{namespace}/Deployment/bronzeward/"):
            return e["t"]
    return None


def hold(path):
    events, now = load(path), time.time()
    starts = [seen(created(events, ns), f"the Deployment of {ns}") for ns in NAMESPACES]
    missing = [f"{ns}/{key}" for ns in NAMESPACES for key, pattern in FAILURES if first(events, f"{ns}/{key}", pattern) is None]
    held = now - max(starts)
    if not missing and held >= 21 * 60:
        return 0
    if missing and held >= 25 * 60:
        print("not read after 25 minutes: " + ", ".join(missing))
        return 2
    return 1


def report(path, out, applied, setups):
    events, out = load(path), pathlib.Path(out)
    applied = float(applied)
    setups = {ns: float(t) for ns, t in (s.split("=") for s in setups)}
    starts = {ns: seen(created(events, ns), f"the Deployment of {ns}") for ns in NAMESPACES}
    for kind in ("OCIRepository", "Kustomization", "ResourceSet", "Deployment", "StatefulSet", "Job", "Pod"):
        seen([e for e in events if f"/{kind}/" in e["key"]], f"a {kind}")

    # Every distinct status with its first and last time.
    rows = {}  # (key, value): [first, until, times seen]
    for key in sorted({e["key"] for e in events}):
        own = [e for e in events if e["key"] == key]
        for i, e in enumerate(own):
            if not e["value"]:
                continue
            row = rows.setdefault((key, e["value"]), [e["t"], None, 0])
            row[1] = own[i + 1]["t"] if i + 1 < len(own) else None
            row[2] += 1
    lines = ["object/aspect\tfrom_apply_s\tuntil_apply_s\ttimes_seen\tfrom_deployment_s\tstatus|reason|message"]
    for (key, value), (at, until, times) in rows.items():
        last = "end" if until is None else f"{until - applied:.0f}"
        lines.append(f"{key}\t{at - applied:.0f}\t{last}\t{times}\t{at - starts[key.split('/')[0]]:.0f}\t{value}")
    (out / "states.tsv").write_text("\n".join(lines) + "\n", encoding="utf-8")

    # How long after the set-up each object was ready.
    rows = ["object/aspect\tready_s_after_setup"]
    for ns, t in setups.items():
        seen(first(events, f"{ns}/ResourceSet/bronzeward/Ready", r"True\|", t), f"the ResourceSet of {ns} ready after its set-up")
        for key in sorted({e["key"] for e in events if e["key"].startswith(ns + "/")}):
            if not key.endswith(("/Ready", "/Available", "/Complete")):
                continue
            if current([e for e in events if e["t"] <= t]).get(key, "").startswith("True|"):
                continue
            at = first(events, key, r"True\|", t)
            rows.append(f"{key}\t{'never' if at is None else f'{at - t:.0f}'}")
    (out / "ready.tsv").write_text("\n".join(rows) + "\n", encoding="utf-8")


def restarts():
    rows = []
    for pod in json.load(sys.stdin)["items"]:
        meta, status = pod["metadata"], pod["status"]
        if meta["name"].startswith("bronzeward") and "-db-" not in meta["name"] and "setup" not in meta["name"]:
            for c in status.get("initContainerStatuses", []) + status.get("containerStatuses", []):
                rows.append(f"{meta['namespace']} {meta['name']} {meta['uid']} {c['name']} {c['restartCount']}")
    for name in ("server", "openbao"):
        seen([row for row in rows if row.split()[3] == name], f"the {name} container")
    print("\n".join(rows))


def audit_events(paths):
    by_id = {}
    for path in paths:
        for e in seen(load(path), f"a request in {path}"):  # any other broken line than a half-written last one fails the read
            by_id[e["auditID"]] = e  # one request is logged once per stage
    return sorted(by_id.values(), key=stamp)


def stamp(event):
    return datetime.datetime.fromisoformat(event["requestReceivedTimestamp"]).timestamp()


def is_marker(event, name):
    ref = event.get("objectRef", {})
    return event["verb"] == "create" and (ref.get("namespace"), ref.get("resource"), ref.get("name")) == ("default", "configmaps", name)


def marked(events, name):
    return next((e for e in events if is_marker(e, name)), None)


def audit(declared, before, after, paths):
    events = audit_events(paths)
    opened, closed = marked(events, before), marked(events, after)
    if not opened or not closed or opened["user"]["username"] != closed["user"]["username"]:
        print(f"unknown: the audit log does not hold markers {before} and {after}")
        return 3
    user, t0, t1 = opened["user"]["username"], stamp(opened), stamp(closed)
    allowed = [json.loads(line) for line in pathlib.Path(declared).read_text(encoding="utf-8").splitlines()]
    status = 0
    print(f"# writes by {user} from {t0:.0f} to {t1:.0f}, between markers {before} and {after}")
    print("# not counted: every other user's writes, the controllers' own among them")
    for e in events:
        ref = e.get("objectRef", {})
        sub = ref.get("subresource", "")
        write = e["verb"] in ("create", "update", "patch", "delete", "deletecollection")
        # A request that failed authentication names no user: it is not the administrator's write.
        if e["user"].get("username") != user or not (write or sub in ("exec", "attach", "portforward")):
            continue
        t = stamp(e)
        if not t0 <= t <= t1 or is_marker(e, before) or is_marker(e, after):
            continue
        where = (ref.get("namespace", ""), ref.get("resource", ""), sub)
        match = next(
            (d for d in allowed if (d["ns"], d["resource"], d["subresource"]) == where and ref.get("name", "") in ("", d["name"]) and d["start"] - 3 <= t <= d["end"] + 3),
            None,
        )
        ok = match is not None
        if ok:
            allowed.remove(match)  # one declaration is one write
        else:
            status = 1
        print(f"{'declared' if ok else 'UNDECLARED'}\t{t:.0f}\t{e['verb']}\t{'/'.join(where)}\t{ref.get('name', '')}\t{e.get('userAgent', '')[:60]}")
    for d in allowed:  # a write the script made and the log does not hold: the log is not complete
        print(f"MISSING\t{d['start']:.0f}\t{d['ns']}/{d['resource']}/{d['subresource']}\t{d['name']}")
        status = 1
    return status


def cluster_events():
    rows = []
    for e in json.load(sys.stdin)["items"]:
        obj = e["involvedObject"]
        if obj.get("namespace") in NAMESPACES and e.get("type") == "Warning":
            when = e.get("lastTimestamp") or e.get("eventTime")
            rows.append(f"{when}\t{e.get('count', 1)}\t{obj['namespace']}/{obj['kind']}/{obj['name']}\t{e.get('reason')}\t{short(e.get('message', ''))}")
    print("\n".join(seen(rows, "a warning event of the two installations")))


TOKEN = re.compile(r"(?<![A-Za-z0-9])[sbr]\.[A-Za-z0-9]{24,}")


def local_names():
    """What names this computer or its user: {label: (a sample, the pattern)}."""

    def word(name):
        return name, re.compile(rf"(?<![A-Za-z0-9]){re.escape(name)}(?![A-Za-z0-9])", re.IGNORECASE)

    home = str(pathlib.Path.home())
    return {"home path": (home, re.compile(re.escape(home))), "user name": word(getpass.getuser()), "host name": word(socket.gethostname())}


def hits(values, path):
    """Secret values and tokens in the file, then each local name: {label: count}."""
    text = pathlib.Path(path).read_text(encoding="utf-8", errors="replace")
    found = {"secrets": sum(text.count(v) for v in values) + len(TOKEN.findall(text))}
    return found | {label: len(pattern.findall(text)) for label, (_, pattern) in local_names().items()}


def scan(secrets, files):
    values = set()
    for line in pathlib.Path(secrets).read_text(encoding="utf-8").splitlines():
        line = line.strip()
        if len(line) >= 8 and not line.startswith("-----"):
            values |= {line, base64.b64encode(line.encode()).decode()}
    if not values:
        print("scan: no secret value to look for")
        return 1
    with tempfile.NamedTemporaryFile("w", dir=pathlib.Path(secrets).parent) as planted:
        samples = [next(iter(values)), "s." + "A" * 24, *(sample for sample, _ in local_names().values())]
        planted.write("\n".join(samples) + "\n")
        planted.flush()
        control = hits(values, planted.name)
    total = dict.fromkeys(control, 0)
    for path in files:
        found = hits(values, path)
        total = {label: n + found[label] for label, n in total.items()}
        print(f"scan: {pathlib.Path(path).name}: " + ", ".join(f"{label} {n}" for label, n in found.items()))
    print(f"scan: {len(values)} forms of secret values and the token pattern")
    for label, n in total.items():
        want = 2 if label == "secrets" else 1
        print(f"scan: {label}: planted control {control[label]} (want {want} or more), hits {n}")
    ok = control["secrets"] >= 2 and all(control.values()) and not any(total.values())
    return 0 if ok else 1


def main(argv):
    command, args = argv[0], argv[1:]
    if command == "watch":
        return watch(*args)
    if command == "hold":
        return hold(*args)
    if command == "audit":
        return audit(*args[:3], args[3:])
    if command == "scan":
        return scan(args[0], args[1:])
    if command == "report":
        report(args[0], args[1], args[2], args[3:])
    elif command == "restarts":
        restarts()
    elif command == "events":
        cluster_events()
    else:
        raise SystemExit(f"unknown command {command}")
    return 0


if __name__ == "__main__":
    try:
        status = main(sys.argv[1:])
    except Exception:  # noqa: BLE001 - a read that failed: never Python's own 1, the hold's "not yet"
        traceback.print_exc()
        status = 2
    sys.exit(status)
