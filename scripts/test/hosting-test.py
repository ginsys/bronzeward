#!/usr/bin/env python3
"""Serve a release web tarball through its rendered Caddyfile and check what Caddy answers
(ginsys/bronzeward#401, #262 P5; client contracts §10.1-§10.2).

Usage: hosting-test.py <directory holding one bronzeward-web_*.tar.gz>

The pinned Caddy image (packaging/versions.env) runs the archive's Caddyfile on a private Docker
network, with a second Caddy standing in for the Bronzeward server. Every page path must answer
with exactly web/headers.json's set, its placeholders filled with the test's values, and the
application as fallback; /api/v1/ and /livez must reach the server.

The same checks then run on the web container's variant (render-caddy.py --pod, with
packaging/web-entrypoint.sh; ginsys/bronzeward#1609): HTTPS on 8443 with a certificate from files,
any host name, as a non-root user on a read-only root filesystem, and a replaced certificate served
without a restart. Needs Docker and openssl.
"""

import glob
import http.client
import json
import os
import shutil
import ssl
import subprocess
import sys
import tarfile
import tempfile
import time
import urllib.error
import urllib.request

ROOT = os.path.dirname(os.path.dirname(os.path.dirname(os.path.abspath(__file__))))
ISSUER = "https://idp.example.invalid"
PROVIDERS = "https://idp.example.invalid https://token.example.invalid"
UPSTREAM_MARK = "X-Bw-Test-Upstream"
# The connection was closed without an answer.
CLOSED = (http.client.RemoteDisconnected, ConnectionResetError, ssl.SSLEOFError)


class Answer(http.client.HTTPResponse):
    def begin(self):
        if not self.fp.peek(1):  # raises, or finds the end, where the connection was closed without an answer
            raise http.client.RemoteDisconnected("closed without an answer")
        try:
            super().begin()
        except CLOSED as e:
            raise http.client.HTTPException(f"the answer broke off inside its headers: {type(e).__name__}") from e


class Connection(http.client.HTTPSConnection):
    response_class = Answer


class Handler(urllib.request.HTTPSHandler):
    def __init__(self, tls):
        super().__init__()
        self.tls = tls

    def https_open(self, req):
        for last in (False, True):
            try:
                return self.do_open(Connection, req, context=self.tls)
            except OSError as e:
                # A reload closes connections it has not answered yet: ask once more, for nothing else.
                cause = e.reason if isinstance(e, urllib.error.URLError) else e
                if last or not isinstance(cause, CLOSED):
                    raise
                print(f"hosting-test: GET {req.selector} again: {type(cause).__name__}", file=sys.stderr)


def pin(name):
    with open(os.path.join(ROOT, "packaging", "versions.env"), encoding="utf-8") as f:
        for line in f:
            if line.startswith(name + "="):
                return line.split("=", 1)[1].strip()
    raise SystemExit(f"hosting-test: no {name} in packaging/versions.env")


def docker(*args):
    return subprocess.run(["docker", *args], check=True, capture_output=True, text=True).stdout.strip()


def fetch(base, path, headers=None):
    ctx = ssl.create_default_context()
    ctx.check_hostname, ctx.verify_mode = False, ssl.CERT_NONE  # Caddy's internal CA, for localhost
    req = urllib.request.Request(base + path, headers=headers or {})
    try:
        with urllib.request.build_opener(Handler(ctx)).open(req, timeout=5) as r:
            return r.status, r.headers, r.read()
    except urllib.error.HTTPError as e:
        return e.code, e.headers, e.read()


def read(path):
    with open(path, "rb") as f:
        return f.read()


def check(base, web, expected):
    failures = []
    index = read(os.path.join(web, "dist", "index.html"))
    asset = "/" + os.path.relpath(glob.glob(os.path.join(web, "dist", "assets", "*.js"))[0], os.path.join(web, "dist"))
    pages = {
        "/": index,
        "/index.html": index,
        asset: read(os.path.join(web, "dist", asset.lstrip("/"))),
        "/bronzeward-client.json": read(os.path.join(web, "bronzeward-client.example.json")),
        "/machines/m1/history": index,  # a client route: the application
        "/api/v1": index,  # not under /api/v1/
        "/livez/x": index,
    }
    for path, body in pages.items():
        for extra in ({}, {"Range": "bytes=0-0"}):
            status, got, data = fetch(base, path, extra)
            where = f"GET {path}" + (" with a Range" if extra else "")
            if status != 200 or data != body:
                failures.append(f"{where}: {status}, {len(data)} bytes, not the expected {len(body)}")
            for name, value in expected.items():
                if got.get(name) != value:
                    failures.append(f"{where}: {name} is {got.get(name)!r}, want {value!r}")
            if got.get(UPSTREAM_MARK):
                failures.append(f"{where}: answered by the server, not the web files")
    # A file of another release is missing, never the application (client contracts §7 item 6.3).
    for path in ("/assets/missing.js", "/assets/"):
        status, got, data = fetch(base, path)
        if status != 404 or data == index:
            failures.append(f"GET {path}: {status}, {len(data)} bytes, not a 404")
        for name, value in expected.items():
            if got.get(name) != value:
                failures.append(f"GET {path}: {name} is {got.get(name)!r}, want {value!r}")
    for path in ("/livez", "/api/v1/server", "/api/v1/machines?limit=1"):
        status, got, _ = fetch(base, path)
        if got.get(UPSTREAM_MARK) != "server":
            failures.append(f"GET {path}: {status}, not routed to the server")
    return failures


def certificate(directory, name):
    """Write a new self-signed tls.crt and tls.key, replacing any there, and return the certificate."""
    crt, key = os.path.join(directory, "tls.crt"), os.path.join(directory, "tls.key")
    subprocess.run(["openssl", "req", "-x509", "-newkey", "ec", "-pkeyopt", "ec_paramgen_curve:prime256v1", "-nodes",
                    "-days", "1", "-subj", f"/CN={name}", "-addext", f"subjectAltName=DNS:{name}",
                    "-keyout", key + ".new", "-out", crt + ".new"], check=True, capture_output=True)
    for path in (crt, key):
        os.chmod(path + ".new", 0o644)  # the container's user reads it
        os.replace(path + ".new", path)
    return read(crt).decode().strip()


def served(port):
    return ssl.get_server_certificate(("127.0.0.1", port), timeout=5).strip()


def wait_for(base):
    for _ in range(60):
        try:
            fetch(base, "/")
            return
        except (OSError, ssl.SSLError, http.client.HTTPException):
            time.sleep(0.5)


def check_pod(image, web, expected, run_args, command):
    """Run the web container's variant and return its failures. run_args adds `docker run` options
    (the mounts, for an image that does not hold the files yet); command follows the image name."""
    work = tempfile.mkdtemp(prefix="bw-pod-")
    name = f"bw-pod-test-{os.getpid()}"
    try:
        os.chmod(work, 0o755)
        first = certificate(work, "first.example.invalid")
        client = os.path.join(web, "bronzeward-client.example.json")
        docker("run", "-d", "--name", name + "-web", "-p", "127.0.0.1::8443", "--user", "65532:65532", "--read-only",
               "-v", f"{work}:/tls:ro", "-v", f"{client}:/srv/bronzeward/bronzeward-client.json:ro",
               "-e", f"BW_ISSUER_ORIGIN={ISSUER}", "-e", f"BW_PROVIDER_ORIGINS={PROVIDERS}", "-e", "BW_RELOAD_SECONDS=1",
               *run_args, image, *command)
        # In the web container's network namespace, on loopback only, as the pod's server container.
        docker("run", "-d", "--name", name + "-server", "--network", f"container:{name}-web", pin("CADDY_IMAGE"),
               "caddy", "respond", "--listen", "127.0.0.1:8080", "--header", f"{UPSTREAM_MARK}: server", "server")
        port = int(docker("port", name + "-web", "8443/tcp").splitlines()[0].rsplit(":", 1)[1])
        base = f"https://localhost:{port}"
        wait_for(base)
        failures = check(base, web, expected)
        # Any host name: neither the request's nor the certificate's, and no SNI (an IP address).
        status, got, _ = fetch(f"https://127.0.0.1:{port}", "/livez", {"Host": "other.example.invalid"})
        if got.get(UPSTREAM_MARK) != "server":
            failures.append(f"GET /livez for another host name: {status}, not routed to the server")
        if served(port) != first:
            failures.append("the served certificate is not the mounted one")
        started = docker("inspect", "-f", "{{.State.StartedAt}} {{.RestartCount}}", name + "-web")
        second = certificate(work, "second.example.invalid")
        deadline = time.monotonic() + 30
        while (now := served(port)) != second and time.monotonic() < deadline:
            time.sleep(0.5)
        if now != second:
            failures.append("a replaced certificate is not served after 30 s")
        if docker("inspect", "-f", "{{.State.StartedAt}} {{.RestartCount}}", name + "-web") != started:
            failures.append("the web container restarted")
        if failures:
            print(docker("logs", name + "-web"), file=sys.stderr)
        return failures
    except (OSError, ssl.SSLError, http.client.HTTPException, subprocess.CalledProcessError) as e:
        logs = subprocess.run(["docker", "logs", name + "-web"], check=False, capture_output=True, text=True)
        print(logs.stdout + logs.stderr, file=sys.stderr)
        return [f"the web container could not be checked: {e} {getattr(e, 'stderr', '') or ''}"]
    finally:
        subprocess.run(["docker", "rm", "-f", name + "-server", name + "-web"], check=False, capture_output=True)
        shutil.rmtree(work, ignore_errors=True)


def pod_mounts(web, work):
    """What the web image holds, mounted into the pinned Caddy image instead."""
    caddyfile = os.path.join(work, "Caddyfile.pod")
    with open(caddyfile, "wb") as f:
        subprocess.run([sys.executable, os.path.join(ROOT, "scripts", "release", "render-caddy.py"), "--pod",
                        os.path.join(web, "headers.json")], check=True, stdout=f)
    os.chmod(caddyfile, 0o644)
    return ["-v", f"{caddyfile}:/etc/caddy/Caddyfile:ro", "-v", f"{os.path.join(web, 'dist')}:/srv/bronzeward:ro",
            "-v", f"{os.path.join(ROOT, 'packaging', 'web-entrypoint.sh')}:/web-entrypoint.sh:ro"]


def expected_headers():
    with open(os.path.join(ROOT, "web", "headers.json"), encoding="utf-8") as f:
        return {k: v.replace("{providerOrigins}", PROVIDERS).replace("{issuerOrigin}", ISSUER) for k, v in json.load(f).items()}


def unpack(directory, work):
    """Unpack the one web tarball in directory into work and return its directory, or None."""
    tarballs = glob.glob(os.path.join(directory, "bronzeward-web_*.tar.gz"))
    if len(tarballs) != 1:
        print(f"hosting-test: want one bronzeward-web_*.tar.gz in {directory}, found {len(tarballs)}", file=sys.stderr)
        return None
    with tarfile.open(tarballs[0]) as t:
        t.extractall(work, filter="data")
    os.chmod(work, 0o755)
    return glob.glob(os.path.join(work, "bronzeward-web_*"))[0]


def main(argv):
    if len(argv) != 2:
        print(__doc__, file=sys.stderr)
        return 2
    expected = expected_headers()
    image = pin("CADDY_IMAGE")
    work = tempfile.mkdtemp(prefix="w3-hosting-")
    name = f"bw-hosting-test-{os.getpid()}"
    try:
        web = unpack(argv[1], work)
        if web is None:
            return 1
        shutil.copy(os.path.join(web, "bronzeward-client.example.json"), os.path.join(web, "dist", "bronzeward-client.json"))
        docker("network", "create", name)
        docker("run", "-d", "--name", name + "-server", "--network", name, image,
               "caddy", "respond", "--listen", ":8080", "--header", f"{UPSTREAM_MARK}: server", "server")
        docker("run", "-d", "--name", name + "-web", "--network", name, "-p", "127.0.0.1::443",
               "-v", f"{web}:/srv:ro",
               "-e", "BW_SITE_ADDRESS=https://localhost", "-e", f"BW_SERVER={name}-server:8080",
               "-e", "BW_WEB_ROOT=/srv/dist", "-e", f"BW_ISSUER_ORIGIN={ISSUER}", "-e", f"BW_PROVIDER_ORIGINS={PROVIDERS}",
               image, "caddy", "run", "--config", "/srv/Caddyfile", "--adapter", "caddyfile")
        port = docker("port", name + "-web", "443/tcp").splitlines()[0].rsplit(":", 1)[1]
        base = f"https://localhost:{port}"
        wait_for(base)
        failures = check(base, web, expected)
        if failures:
            print(docker("logs", name + "-web"), file=sys.stderr)
        failures += [f"pod: {f}" for f in check_pod(image, web, expected, pod_mounts(web, work), ["sh", "/web-entrypoint.sh"])]
        for f in failures:
            print("FAIL:", f, file=sys.stderr)
        print(f"hosting-test: {image.split('@')[0]}: {'failed' if failures else 'every page has the header set; /api/v1/ and /livez reach the server; the pod variant serves a replaced certificate'}")
        return 1 if failures else 0
    finally:
        # Best effort: what was never created has nothing to remove.
        subprocess.run(["docker", "rm", "-f", name + "-web", name + "-server"], check=False, capture_output=True)
        subprocess.run(["docker", "network", "rm", name], check=False, capture_output=True)
        shutil.rmtree(work, ignore_errors=True)


if __name__ == "__main__":
    sys.exit(main(sys.argv))
