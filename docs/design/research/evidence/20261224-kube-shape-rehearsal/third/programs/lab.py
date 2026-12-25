"""Shared reads and requests of the rehearsal lab. Every key and name here is synthetic."""
import http.client
import json
import os
import re
import socket
import ssl
import subprocess
import time
import uuid

W = os.path.dirname(os.path.abspath(__file__))
REPO = "REPO"
KC = W + "/state/kubeconfig"
GATEWAY_IP = "10.74.0.200"
HOST = "bronzeward.rehearsal.test"
ISSUER = "https://10.74.0.100:8443"
# How the gateway's Envoy lists its clusters, run in each of the pods the selector names. Read on the
# running cluster before first use.
ENVOY_SELECTOR = os.environ.get("ENVOY_SELECTOR", "k8s-app=cilium")
ENVOY_CONTAINER = os.environ.get("ENVOY_CONTAINER", "cilium-agent")
ENVOY_CMD = os.environ.get("ENVOY_CMD", "cilium-dbg envoy admin clusters").split()


def k(*args, data=None):
    r = subprocess.run(["kubectl", "--kubeconfig", KC, *args], input=data, capture_output=True, text=True, cwd=REPO)
    if r.returncode:
        raise RuntimeError(f"kubectl {' '.join(args)}: {r.stderr.strip()}")
    return r.stdout


def pods():
    """The Bronzeward pods, {ip: name}."""
    items = json.loads(k("-n", "bronzeward", "get", "pods", "-l", "app.kubernetes.io/name=bronzeward", "-o", "json"))["items"]
    return {p["status"]["podIP"]: p["metadata"]["name"] for p in items
            if p["status"].get("phase") == "Running" and not p["metadata"].get("deletionTimestamp")}


def envoys():
    return k("-n", "kube-system", "get", "pods", "-l", ENVOY_SELECTOR, "-o", "name").split()


_envoys = None


def counters(metric="rq_total"):
    """{pod ip: value}, summed over every node's gateway Envoy."""
    global _envoys
    _envoys = _envoys or envoys()
    total = {}
    pattern = re.compile(r"^([^\n]*?)::(10\.[0-9.]+):(\d+)::" + metric + r"::(\d+)$", re.M)
    for e in _envoys:
        out = k("-n", "kube-system", "exec", e, "-c", ENVOY_CONTAINER, "--", *ENVOY_CMD)
        for name, ip, _port, value in pattern.findall(out):
            if "bronzeward" in name:
                total[ip] = total.get(ip, 0) + int(value)
    return total


def mint(defect=""):
    args = [W + "/bin/oidc", "mint", "-key", W + "/secrets/oidc.key", "-issuer", ISSUER, "-human", "h-all"]
    if defect:
        args += ["-defect", defect]
    return subprocess.run(args, capture_output=True, text=True, check=True).stdout.strip()


def connect(host=HOST, timeout=30):
    ctx = ssl.create_default_context(cafile=W + "/pki/ca.crt")
    # The lab's authority has no key-usage extension, which only Python's strict mode refuses.
    ctx.verify_flags &= ~ssl.VERIFY_X509_STRICT
    c = http.client.HTTPSConnection(host, 443, context=ctx, timeout=timeout)
    c._create_connection = lambda _a, t=None, s=None: socket.create_connection((GATEWAY_IP, 443), t, s)
    return c


def request(method, path, token=None, body=None, headers=None, host=HOST):
    h = dict(headers or {})
    if token:
        h["Authorization"] = "Bearer " + token
    if body is not None:
        h["Content-Type"] = "application/json"
        body = json.dumps(body).encode()
    if method == "POST":
        h.setdefault("Idempotency-Key", "rehearsal-" + uuid.uuid4().hex)
    c = connect(host)
    try:
        c.request(method, path, body=body, headers=h)
        r = c.getresponse()
        data = r.read()
        return r.status, {n.lower(): v for n, v in r.getheaders()}, data
    finally:
        c.close()


def cli(*args):
    """The released client, in a container on the cluster's network, where the host name resolves."""
    cmd = ["docker", "run", "--rm", "--network", "rehearsal", "--add-host", f"{HOST}:{GATEWAY_IP}",
           "-e", "HOME=/ctl", "-e", "XDG_CONFIG_HOME=/ctl/config", "-e", "XDG_DATA_HOME=/ctl/data",
           "-e", "XDG_CACHE_HOME=/ctl/cache", "--user", f"{os.getuid()}:{os.getgid()}", "-v", W + "/ctl:/ctl", "-v", W + "/bin/bronzewardctl:/bronzewardctl:ro",
           "-v", W + "/pki/ca.crt:/ca.crt:ro",
           re.search(r"^CADDY_IMAGE=(.*)$", open(REPO + "/packaging/versions.env").read(), re.M).group(1),
           "/bronzewardctl", *args]
    r = subprocess.run(cmd, capture_output=True, text=True, timeout=90)
    return r.returncode, r.stdout + r.stderr


def stamp():
    return time.strftime("%H:%M:%S", time.gmtime())
