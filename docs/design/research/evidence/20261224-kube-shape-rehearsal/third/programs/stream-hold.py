"""B: hold an event stream of a paused import open through a route, and record when and why it ends.

    stream-hold.py <label> <host> <hold seconds>
"""
import base64
import json
import sys
import time

import lab

label, host, hold = sys.argv[1], sys.argv[2], int(sys.argv[3])
path = f"{lab.W}/ev/stream-{label}.txt"
log = open(path, "w")


def out(line):
    print(line, flush=True)
    log.write(line + "\n")
    log.flush()


token = lab.mint("over-lifetime")
claims = json.loads(base64.urlsafe_b64decode(token.split(".")[1] + "=="))
out(f"token: issued {claims['iat']}, expires {claims['exp']} ({claims['exp'] - claims['iat']} s)")


def api(method, p, body=None, headers=None):
    status, head, data = lab.request(method, p, token, body, headers)
    if status >= 300:
        raise SystemExit(f"{method} {p}: {status} {data.decode()[:400]}")
    return head, json.loads(data)


doc = open(lab.W + "/secrets/doc/worker.yaml").read()  # no CA key, so no first key is needed
cluster_id = [l.split()[1].strip('"') for l in doc.splitlines() if l.startswith("clusterID: ")][0]
doc = doc.replace(cluster_id, cluster_id[:-4] + "AAA=")  # this script's cluster record has its own ID
_, items = api("GET", "/api/v1/clusters")
found = [c for c in items.get("items", []) if c.get("name") == "rehearsal-hold"]
if found:
    cluster = found[0]["id"]
    _, ms = api("GET", f"/api/v1/machines?cluster={cluster}")
    machine = ms["items"][0]["id"]
else:
    _, c = api("POST", "/api/v1/clusters", {"name": "rehearsal-hold", "endpoint": "https://10.99.1.1:6443",
                                            "contract": "v1.14", "talosClusterId": cluster_id[:-4] + "AAA="})
    cluster = c.get("id") or c.get("cluster")
    _, m = api("POST", "/api/v1/machines", {"cluster": cluster, "talosNodeId": "rehearsal-hold", "platform": "metal",
                                            "talosEndpoint": "10.99.1.2", "name": "rehearsal-hold"})
    machine = m.get("id") or m.get("machine")
_, d = api("POST", "/api/v1/drafts", {"cluster": cluster, "title": "rehearsal " + label})
draft = d.get("id") or d.get("draft")
head, _ = api("GET", f"/api/v1/drafts/{draft}")
_, a = api("POST", "/api/v1/ingestions", {"kind": "import", "machine": machine, "draft": draft, "source": "document",
                                          "staging": "encrypted", "review": True, "document": doc},
           {"If-Match": head["etag"]})
for _ in range(30):
    _, b = api("GET", f"/api/v1/ingestions/{a['ingestion']}")
    if b.get("state") == "paused":
        break
    time.sleep(1)
out(f"import {a['ingestion']}: {json.dumps({x: b.get(x) for x in ('state', 'expiresAt', 'absoluteExpiry')})}")

conn = lab.connect(host, timeout=60)
conn.request("GET", f"/api/v1/operations/{a['operation']}/events",
             headers={"Accept": "text/event-stream", "Authorization": "Bearer " + token})
r = conn.getresponse()
start = time.monotonic()
out(f"{lab.stamp()} opened through {host}: {r.status} {dict(r.getheaders())}")
beats, ended = 0, None
try:
    while time.monotonic() - start < hold:
        raw = r.readline()
        if not raw:
            ended = "the connection ended"
            break
        line = raw.decode().rstrip("\n")
        if line == ": keep-alive":
            beats += 1
            if beats % 8 == 1:
                out(f"{lab.stamp()} +{time.monotonic() - start:.0f} s keep-alive {beats}")
        elif line:
            out(f"{lab.stamp()} +{time.monotonic() - start:.0f} s {line[:200]}")
except Exception as e:
    ended = repr(e)
seconds = time.monotonic() - start
out(f"{lab.stamp()} +{seconds:.0f} s " + (f"ENDED BY THE OTHER SIDE: {ended}" if ended else "still open; closed by this reader")
    + f"; {beats} keep-alives")
conn.close()
_, op = api("GET", f"/api/v1/operations/{a['operation']}")
_, b = api("GET", f"/api/v1/ingestions/{a['ingestion']}")
out(f"afterwards: operation {op.get('state')}, import {b.get('state')}, token expires in {claims['exp'] - time.time():.0f} s")
