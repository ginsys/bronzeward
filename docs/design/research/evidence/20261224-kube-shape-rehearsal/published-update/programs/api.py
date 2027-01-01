"""Requests of the lab's own programs. Every key and name here is synthetic."""
import http.client
import json
import os
import socket
import ssl
import subprocess
import uuid

E = os.path.dirname(os.path.abspath(__file__))
HOST = "bronzeward.bronzeward.svc"
NODE = ("10.77.0.3", 30443)
ISSUER = "https://10.77.0.100:8443"


def mint(human="h-all"):
    args = [E + "/idp/oidc", "mint", "-key", E + "/idp/oidc.key", "-issuer", ISSUER, "-human", human]
    return subprocess.run(args, capture_output=True, text=True, check=True).stdout.strip()


def connect(timeout=30):
    ctx = ssl.create_default_context(cafile=E + "/pki/ca.crt")
    c = http.client.HTTPSConnection(HOST, 443, context=ctx, timeout=timeout)
    c._create_connection = lambda _a, t=None, s=None: socket.create_connection(NODE, t, s)
    return c


def send(c, method, path, token=None, body=None, headers=None):
    h = dict(headers or {})
    if token:
        h["Authorization"] = "Bearer " + token
    if body is not None:
        h["Content-Type"] = "application/json"
        body = json.dumps(body).encode()
    if method != "GET":
        h.setdefault("Idempotency-Key", "w337-" + uuid.uuid4().hex)
    c.request(method, path, body=body, headers=h)
    r = c.getresponse()
    data = r.read()
    return r.status, {n.lower(): v for n, v in r.getheaders()}, data


def call(method, path, body=None, headers=None, human="h-all"):
    c = connect()
    try:
        status, head, data = send(c, method, path, mint(human), body, headers)
    finally:
        c.close()
    try:
        data = json.loads(data)
    except ValueError:
        data = data.decode(errors="replace")
    return status, head, data
