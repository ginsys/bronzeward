"""A: sign in, write and follow events through the route, each request tied to the pod that answered.

    two-pods.py control   one replica: the same check must fail
    two-pods.py run       two replicas
Exit 0 only where two pods answered and a stream on one pod carried the other pod's write.
"""
import collections
import json
import sys
import threading
import time

import lab

mode = sys.argv[1]
rows = []
seen = collections.Counter()
names = lab.pods()


def out(line):
    print(line, flush=True)
    rows.append(line)


def which(before, after):
    return [names.get(ip, ip) for ip, v in after.items() for _ in range(v - before.get(ip, 0))]


def tied(step, call):
    before = lab.counters()
    result = call()
    answered = which(before, lab.counters())
    seen.update(answered)
    return result, answered


def api(step, method, path, token, body=None, headers=None, expect=(200, 201, 202)):
    (status, head, data), answered = tied(step, lambda: lab.request(method, path, token, body, headers))
    rid = head.get("bronzeward-request-id", "-")
    out(f"{lab.stamp()} | {step} | {method} {path} | {status} | {rid} | {','.join(answered) or 'none'}")
    if status not in expect:
        raise SystemExit(f"{step}: {status} {data.decode(errors='replace')[:400]}")
    return head, json.loads(data) if data else None, rid, answered


def logged_by(rid):
    return [n for n in names.values() if rid in lab.k("-n", "bronzeward", "logs", n, "-c", "server")]


def probe(n, token):
    """A refusal on purpose: the server logs it with its request ID, on the pod that answered."""
    _, _, rid, answered = api("probe: a read that is refused", "GET", f"/api/v1/operations/rehearsal-probe-{mode}-{n}", token,
                              expect=(404,))
    time.sleep(1)
    log = logged_by(rid)
    out(f"{lab.stamp()} | probe: the request ID is in the log of | {','.join(log) or 'no pod'} | counter named {','.join(answered)}")
    if log != answered:
        raise SystemExit("the counter and the pod's log name different pods")


out(f"pods: {', '.join(sorted(names.values()))}")
out("time | step | request | status | request ID | pod whose counter rose (one entry per request)")

# Sign in with the released client, by the device flow.
rc, text = lab.cli("context", "add", "lab", "--from", "https://" + lab.HOST, "--certificate-authority", "/ca.crt",
                   "--oidc-certificate-authority", "/ca.crt", "--oidc-token-file", "/ctl/token")
if rc and "exists" not in text:
    raise SystemExit("context add: " + text)
rc, text = lab.cli("context", "use", "lab")
if rc:
    raise SystemExit("context use: " + text)
(rc, text), answered = tied("sign in", lambda: lab.cli("login", "--device"))
out(f"{lab.stamp()} | sign in: bronzewardctl login --device | exit {rc} | | | {','.join(answered) or 'none'}")
if rc:
    raise SystemExit(text)
for i in range(6):
    (rc, text), answered = tied("whoami", lambda: lab.cli("whoami"))
    out(f"{lab.stamp()} | bronzewardctl whoami | exit {rc} | | | {','.join(answered) or 'none'}")
    if rc:
        raise SystemExit(text)

token = lab.mint()
for i in range(4):
    probe(i, token)


def verdict(cross):
    out("requests per pod: " + ", ".join(f"{n} {seen[n]}" for n in sorted(names.values())))
    two = sum(1 for n in names.values() if seen[n]) >= 2
    good = two and cross
    out("PASS: two pods answered, and a stream on one carried the other's write" if good else
        "FAIL: only one pod answered" if not two else "NOT SHOWN: the stream and the write never fell on different pods")
    open(f"{lab.W}/ev/two-pods-{mode}.txt", "w").write("\n".join(rows) + "\n")
    sys.exit(0 if good else 1)


if mode == "control":
    verdict(False)

# Writes. No machine is contacted: the addresses are made up and the configuration is a document.
doc = open(lab.W + "/secrets/doc/worker.yaml").read()  # no CA key, so no first key is needed
cluster_id = [l.split()[1].strip('"') for l in doc.splitlines() if l.startswith("clusterID: ")][0]
_, c, _, _ = api("write: cluster add", "POST", "/api/v1/clusters", token,
                 {"name": "rehearsal", "endpoint": "https://10.99.0.1:6443", "contract": "v1.14", "talosClusterId": cluster_id})
cluster = c.get("id") or c.get("cluster")
_, m, _, _ = api("write: machine add", "POST", "/api/v1/machines", token,
                 {"cluster": cluster, "talosNodeId": "rehearsal-node", "platform": "metal", "talosEndpoint": "10.99.0.2",
                  "name": "rehearsal-node"})
machine = m.get("id") or m.get("machine")

cross = False
for attempt in range(1, 9):
    token = lab.mint()
    _, d, _, _ = api(f"write: draft create (attempt {attempt})", "POST", "/api/v1/drafts", token,
                     {"cluster": cluster, "title": f"rehearsal {attempt}"})
    draft = d.get("id") or d.get("draft")
    head, _, _, _ = api("read the draft", "GET", f"/api/v1/drafts/{draft}", token)
    _, a, _, _ = api("write: import a document, with operator review", "POST", "/api/v1/ingestions", token,
                     {"kind": "import", "machine": machine, "draft": draft, "source": "document",
                      "staging": "encrypted", "review": True, "document": doc},
                     {"If-Match": head["etag"]})
    ingestion, operation = a["ingestion"], a["operation"]
    for _ in range(30):
        status, _, data = lab.request("GET", f"/api/v1/ingestions/{ingestion}", token)
        if json.loads(data).get("state") == "paused":
            break
        time.sleep(1)
    else:
        raise SystemExit("the import did not pause: " + data.decode())

    before = lab.counters()
    conn = lab.connect(timeout=120)
    conn.request("GET", f"/api/v1/operations/{operation}/events",
                 headers={"Accept": "text/event-stream", "Authorization": "Bearer " + token})
    stream = conn.getresponse()
    stream_pods = which(before, lab.counters())
    seen.update(stream_pods)
    out(f"{lab.stamp()} | follow: the event stream opens | GET /api/v1/operations/{operation}/events | {stream.status} | "
        f"{stream.getheader('Bronzeward-Request-ID')} | {','.join(stream_pods)}")
    events = []

    def read():
        try:
            for raw in stream:
                line = raw.decode().rstrip("\n")
                if line.startswith(("id:", "event:")):
                    events.append((lab.stamp(), line))
        except Exception as e:  # the reason is part of the result
            events.append((lab.stamp(), "read failed: " + repr(e)))
        events.append((lab.stamp(), "stream ended by the server"))

    reader = threading.Thread(target=read, daemon=True)
    reader.start()
    time.sleep(2)
    first = len(events)
    for when, line in events[:first]:
        out(f"{when} |   stream, before the write | {line}")
    _, _, _, write_pods = api("write: import continue, with the stream open", "POST",
                              f"/api/v1/ingestions/{ingestion}/continuations", token, {}, expect=(200, 202))
    reader.join(60)
    for when, line in events[first:]:
        out(f"{when} |   stream, after the write | {line}")
    conn.close()
    if reader.is_alive():
        raise SystemExit("the stream did not end within 60 s of the write")
    if stream_pods and write_pods and set(stream_pods) != set(write_pods) and any(
            l.startswith("event:") for _, l in events[first:]):
        out(f"attempt {attempt}: the stream was served by {stream_pods[0]} and the write by {write_pods[0]}")
        cross = True
        break
    out(f"attempt {attempt}: stream {stream_pods}, write {write_pods}: not two pods")

probe(99, lab.mint())
verdict(cross)
