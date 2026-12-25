"""B: the same requests through a route on the gateway and straight to the Service; every difference listed.

    route-compare.py <label> <route host> <service port>
The Service side runs in the pod default/rehearsal-curl, with the lab's CA in /tmp/ca.crt.
Exit 1 where the route adds a cookie, a CORS header or authentication, or answers differently.
"""
import re
import subprocess
import sys

import lab

label, host, port = sys.argv[1], sys.argv[2], sys.argv[3]
SERVICE = "bronzeward.bronzeward.svc"
token = lab.mint()
requests = [
    ("static page", "GET", "/", False, []),
    ("read with a token", "GET", "/api/v1/identity", True, []),
    ("read with no token", "GET", "/api/v1/identity", False, []),
    ("list with a token", "GET", "/api/v1/clusters", True, []),
    ("CORS preflight", "OPTIONS", "/api/v1/identity", False,
     ["Origin: https://elsewhere.example", "Access-Control-Request-Method: GET",
      "Access-Control-Request-Headers: authorization"]),
    ("cross-origin read with a token", "GET", "/api/v1/identity", True, ["Origin: https://elsewhere.example"]),
]


def parse(raw):
    head, _, body = raw.partition("\r\n\r\n")
    lines = head.split("\r\n")
    headers = {}
    for line in lines[1:]:
        name, _, value = line.partition(":")
        headers.setdefault(name.strip().lower(), []).append(value.strip())
    body = re.sub(r"req_[0-9a-z]{26}", "req_…", body)
    return lines[0].split(" ")[1], headers, body


def curl(through_route, method, path, auth, extra):
    args = ["curl", "-sS", "-i", "--http1.1", "--max-time", "20", "-X", method]
    for h in extra:
        args += ["-H", h]
    if auth:
        args += ["-H", "Authorization: Bearer " + token]
    if through_route:
        args += ["--cacert", lab.W + "/pki/ca.crt", "--resolve", f"{host}:443:{lab.GATEWAY_IP}", f"https://{host}{path}"]
        r = subprocess.run(args, capture_output=True, check=True)
        return parse(r.stdout.decode("utf-8", "replace"))
    args += ["--cacert", "/tmp/ca.crt", f"https://{SERVICE}:{port}{path}"]
    r = subprocess.run(["kubectl", "--kubeconfig", lab.KC, "-n", "default", "exec", "rehearsal-curl", "--", *args],
                       capture_output=True, check=True, cwd=lab.REPO)
    return parse(r.stdout.decode("utf-8", "replace"))


report, failures = [], []
for name, method, path, auth, extra in requests:
    s_status, s_head, s_body = curl(False, method, path, auth, extra)
    g_status, g_head, g_body = curl(True, method, path, auth, extra)
    report.append(f"## {name}: {method} {path}")
    report.append(f"status: Service {s_status}, route {g_status}; body: {'the same' if s_body == g_body else 'DIFFERENT'}")
    if s_status != g_status or s_body != g_body:
        failures.append(f"{name}: a different answer")
        report.append(f"Service body: {s_body[:200]!r}\nroute body: {g_body[:200]!r}")
    for h in sorted(set(s_head) | set(g_head)):
        a, b = s_head.get(h), g_head.get(h)
        if a == b:
            report.append(f"same      {h}")
            continue
        if h in ("date", "bronzeward-request-id") and a and b:
            report.append(f"per-reply {h}")
            continue
        what = "added" if a is None else "removed" if b is None else "changed"
        report.append(f"{what:9} {h}: Service {a}, route {b}")
        if h == "set-cookie" or h.startswith("access-control-") or h in ("www-authenticate", "authorization"):
            failures.append(f"{name}: the route {what} {h}")
report.append("")
report.append("FAIL:\n" + "\n".join(failures) if failures else
              "PASS: no cookie, CORS header or authentication added, and the same answers")
text = "\n".join(report) + "\n"
with open(f"{lab.W}/ev/compare-{label}.txt", "w") as f:
    f.write(text)
print(text)
sys.exit(1 if failures else 0)
