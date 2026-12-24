#!/usr/bin/env python3
"""What the slow initialisation test reads (scripts/test/slow-init-cluster.sh, ginsys/bronzeward#1610).

watch KUBECONFIG OUT            write every change of state of the two installations, until killed
hold EVENTS                     0 the hold may end, 1 not yet, 2 it failed
ready EVENTS NAMESPACE          0 every object of the installation is ready, else 1
report EVENTS OUT T_APPLY NAMESPACE=T_SETUP...
restarts                        pods (stdin, JSON): one line for each container
requested                       objects (stdin, JSON): those carrying a reconcile request
marker NAME AUDIT...            the user who created marker ConfigMap NAME, from the audit log
audit DECLARED T0 T1 BEFORE AFTER AUDIT...
                                the writes between T0 and T1 by the user of marker BEFORE; 1 if one is
                                not declared, 3 if the log does not hold both markers (unknown)
events | operator               selected lines of Kubernetes events or the operator's log (stdin)
scan SECRETS FILE...            count secret values, OpenBao tokens, and this computer's home path,
                                user and host name in the files; 1 if any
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
        spec = obj.get("spec", {})
        images = {c["name"]: c["image"] for c in spec.get("initContainers", []) + spec.get("containers", [])}
        out["pull"] = " ".join(
            images.get(c["name"], c.get("image", "?"))
            for c in status.get("initContainerStatuses", []) + status.get("containerStatuses", [])
            if c.get("state", {}).get("waiting", {}).get("reason") in ("ErrImagePull", "ImagePullBackOff")
        )
    if kind == "StatefulSet":
        out["replicas"] = f"ready={status.get('readyReplicas', 0)}"
    if kind == "Job":
        out["pods"] = " ".join(f"{k}={status.get(k, 0)}" for k in ("active", "ready", "succeeded", "failed"))
    return out


def watch(kubeconfig, out):
    with open(out, "a", encoding="utf-8") as log:
        follow(kubeconfig, log)


def follow(kubeconfig, log):
    lock, last = threading.Lock(), {}

    def handle(event):
        obj = event["object"]
        meta = obj.get("metadata", {})
        if meta.get("namespace") not in NAMESPACES:
            return
        head = f"{meta['namespace']}/{obj['kind']}/{meta['name']}"
        with lock:
            found = states(obj)
            if event["type"] == "DELETED":
                found = {k.rsplit("/", 1)[1]: "deleted" for k in last if k.startswith(head + "/")}
            for aspect, value in found.items():
                key = f"{head}/{aspect}"
                if last.get(key) != value:
                    last[key] = value
                    log.write(json.dumps({"t": round(time.time(), 1), "key": key, "value": value}) + "\n")
                    log.flush()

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
                    handle(event)
            p.wait()
            time.sleep(2)

    threads = [threading.Thread(target=one, args=(kind,), daemon=True) for kind in KINDS]
    for t in threads:
        t.start()
    for t in threads:
        t.join()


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
    failing = {}  # the pods that cannot pull now: since when, and which images
    for e in events:
        if not e["key"].endswith("/pull"):
            continue
        if e["value"] in ("", "deleted"):
            failing.pop(e["key"], None)
        else:
            failing[e["key"]] = (failing.get(e["key"], (e["t"],))[0], e["value"])
    for key, (since, images) in failing.items():
        # The run's own registry has no passing fault; one on the internet gets 3 minutes.
        if any(i.startswith("bw.local/") for i in images.split()) or now - since >= 180:
            print(f"image pull failed: {key}: {images}")
            return 2
    starts = [created(events, ns) for ns in NAMESPACES]
    if None in starts:
        if events and now - events[0]["t"] > 600:
            print("no Deployment after 10 minutes")
            return 2
        return 1
    missing = []
    for ns in NAMESPACES:
        for key, pattern in (
            (f"{ns}/Kustomization/bronzeward-app/Ready", r"False\|HealthCheckFailed\|"),
            (f"{ns}/ResourceSet/bronzeward/Ready", r'False\|[^|]*\|.*step "apply" health check failed'),
            (f"{ns}/Deployment/bronzeward/Progressing", r"False\|ProgressDeadlineExceeded\|"),
        ):
            if first(events, key, pattern) is None:
                missing.append(key)
    held = now - max(starts)
    if not missing and held >= 21 * 60:
        return 0
    if missing and held >= 25 * 60:
        print("not read after 25 minutes: " + ", ".join(missing))
        return 2
    return 1


def ready(path, namespace):
    state = current(load(path))
    wanted = [f"{namespace}/Deployment/bronzeward/Available", f"{namespace}/ResourceSet/bronzeward/Ready"]
    names = ["install", "vault", "database", "app", "route"]
    if any(k.startswith(f"{namespace}/Kustomization/bronzeward-setup/") for k in state):
        names.append("setup")
    wanted += [f"{namespace}/Kustomization/bronzeward-{n}/Ready" for n in names]
    waiting = [k for k in wanted if not state.get(k, "").startswith("True|")]
    if waiting:
        print("waiting: " + ", ".join(waiting))
    return 1 if waiting else 0


def report(path, out, applied, setups):
    events, out = load(path), pathlib.Path(out)
    applied = float(applied)
    setups = {ns: float(t) for ns, t in (s.split("=") for s in setups)}
    starts = {ns: created(events, ns) for ns in NAMESPACES}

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
    for (key, value), (seen, until, times) in rows.items():
        start = starts[key.split("/")[0]]
        since = f"{seen - start:.0f}" if start else ""
        last = "end" if until is None else f"{until - applied:.0f}"
        lines.append(f"{key}\t{seen - applied:.0f}\t{last}\t{times}\t{since}\t{value}")
    (out / "states.tsv").write_text("\n".join(lines) + "\n", encoding="utf-8")

    # What a person sees 9, 10 and 20 minutes after the Deployment was created.
    lines = ["object/aspect\tminutes\tstatus|reason|message"]
    for ns in NAMESPACES:
        at = {}  # key: {value: the minutes it was seen at}
        for minute in (9, 10, 20):
            for key, value in current([e for e in events if e["t"] <= starts[ns] + minute * 60]).items():
                if key.startswith(ns + "/") and value:
                    at.setdefault(key, {}).setdefault(value, []).append(str(minute))
        lines += [f"{key}\t{','.join(minutes)}\t{value}" for key in sorted(at) for value, minutes in at[key].items()]
    (out / "at.tsv").write_text("\n".join(lines) + "\n", encoding="utf-8")

    # How long after the set-up each object was ready.
    rows = ["object/aspect\tready_s_after_setup"]
    for ns, t in setups.items():
        keys = sorted({e["key"] for e in events if e["key"].startswith(ns + "/")})
        for key in keys:
            if not key.endswith(("/Ready", "/Available", "/Complete")):
                continue
            if current([e for e in events if e["t"] <= t]).get(key, "").startswith("True|"):
                continue
            at = first(events, key, r"True\|", t)
            rows.append(f"{key}\t{'never' if at is None else f'{at - t:.0f}'}")
    (out / "ready.tsv").write_text("\n".join(rows) + "\n", encoding="utf-8")


def restarts():
    for pod in json.load(sys.stdin)["items"]:
        meta, status = pod["metadata"], pod["status"]
        if meta["name"].startswith("bronzeward") and "-db-" not in meta["name"] and "setup" not in meta["name"]:
            for c in status.get("initContainerStatuses", []) + status.get("containerStatuses", []):
                print(meta["namespace"], meta["name"], meta["uid"], c["name"], c["restartCount"])


def requested():
    for obj in json.load(sys.stdin)["items"]:
        meta = obj["metadata"]
        if "reconcile.fluxcd.io/requestedAt" in meta.get("annotations", {}):
            print(obj["kind"], meta["namespace"], meta["name"])


def audit_events(paths):
    seen = {}
    for path in paths:
        for line in pathlib.Path(path).read_text(encoding="utf-8").splitlines():
            try:
                e = json.loads(line)
            except ValueError:
                continue  # the line being written
            seen[e["auditID"]] = e  # one request is logged once per stage
    return sorted(seen.values(), key=stamp)


def stamp(event):
    return datetime.datetime.fromisoformat(event["requestReceivedTimestamp"]).timestamp()


def marked(events, name):
    for e in events:
        ref = e.get("objectRef", {})
        if e["verb"] == "create" and ref.get("resource") == "configmaps" and ref.get("name") == name:
            return e["user"]["username"]
    return None


def marker(name, paths):
    user = marked(audit_events(paths), name)
    print(user or f"the audit log does not hold marker {name}")
    return 0 if user else 3


def audit(declared, t0, t1, before, after, paths):
    events = audit_events(paths)
    user = marked(events, before)
    if not user or marked(events, after) != user:
        print(f"unknown: the audit log does not hold markers {before} and {after}")
        return 3
    allowed = [json.loads(line) for line in pathlib.Path(declared).read_text(encoding="utf-8").splitlines()]
    status = 0
    print(f"# writes by {user} from {float(t0):.0f} to {float(t1):.0f}; covered by markers {before} and {after}")
    print("# not counted: every other user's writes, the controllers' own among them")
    for e in events:
        ref = e.get("objectRef", {})
        sub = ref.get("subresource", "")
        write = e["verb"] in ("create", "update", "patch", "delete", "deletecollection")
        # A request that failed authentication names no user: it is not the administrator's write.
        if e["user"].get("username") != user or not (write or sub in ("exec", "attach", "portforward")):
            continue
        t = stamp(e)
        if not float(t0) <= t <= float(t1) or ref.get("name") in (before, after):
            continue
        where = (ref.get("namespace", ""), ref.get("resource", ""), sub)
        ok = any(
            (d["ns"], d["resource"], d["subresource"]) == where
            and ref.get("name", "") in ("", d["name"])
            and d["start"] - 3 <= t <= d["end"] + 3
            for d in allowed
        )
        status = status if ok else 1
        print(f"{'declared' if ok else 'UNDECLARED'}\t{t:.0f}\t{e['verb']}\t{'/'.join(where)}\t{ref.get('name', '')}\t{e.get('userAgent', '')[:60]}")
    return status


def cluster_events():
    for e in json.load(sys.stdin)["items"]:
        obj = e["involvedObject"]
        if obj.get("namespace") in NAMESPACES and e.get("type") == "Warning":
            when = e.get("lastTimestamp") or e.get("eventTime")
            print(when, e.get("count", 1), f"{obj['namespace']}/{obj['kind']}/{obj['name']}", e.get("reason"), short(e.get("message", "")), sep="\t")


def operator_log():
    seen = {}  # (namespace, level, message, error): [first, last, times]
    for line in sys.stdin:
        try:
            e = json.loads(line)
        except ValueError:
            continue
        if e.get("controller") == "resourceset":  # it logs no controllerKind
            what = (e.get("namespace"), e.get("level"), short(e.get("msg", "")), short(e.get("error", "")))
            row = seen.setdefault(what, [e.get("ts"), None, 0])
            row[1] = e.get("ts")
            row[2] += 1
    for what, row in seen.items():
        print(*row, *what, sep="\t")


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
        watch(*args)
    elif command == "hold":
        return hold(*args)
    elif command == "ready":
        return ready(*args)
    elif command == "report":
        report(args[0], args[1], args[2], args[3:])
    elif command == "restarts":
        restarts()
    elif command == "requested":
        requested()
    elif command == "marker":
        return marker(args[0], args[1:])
    elif command == "audit":
        return audit(*args[:5], args[5:])
    elif command == "events":
        cluster_events()
    elif command == "operator":
        operator_log()
    elif command == "scan":
        return scan(args[0], args[1:])
    else:
        raise SystemExit(f"unknown command {command}")
    return 0


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
