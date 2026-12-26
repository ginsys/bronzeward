"""probe.py TIMEOUT WIDTH TALOSCTL TALOSCONFIG

Look at 10.99.0.1 to 10.99.0.254, port 50000, WIDTH at once: TCP connect and TLS
handshake, each with TIMEOUT seconds, then one `version` read on each address
that answered. Prints one line with the time of the whole.
"""

import collections
import concurrent.futures
import json
import socket
import ssl
import subprocess
import sys
import time

# Only in the network lib.sh made, before any socket is opened: a loopback and a
# dummy link, so that nothing sent here can leave the computer.
links = json.loads(subprocess.check_output(["ip", "-j", "-d", "link", "show"]))
kinds = {link["ifname"]: link.get("linkinfo", {}).get("info_kind") for link in links}
if set(kinds) != {"lo", "d0"} or kinds["d0"] != "dummy":
    sys.exit("not in the isolated network of lib.sh, stopping")

timeout, width = float(sys.argv[1]), int(sys.argv[2])
talosctl, talosconfig = sys.argv[3], sys.argv[4]

context = ssl.create_default_context()
context.check_hostname = False
context.verify_mode = ssl.CERT_NONE


def look(host):
    address = f"10.99.0.{host}"
    try:
        plain = socket.create_connection((address, 50000), timeout=timeout)
    except TimeoutError:
        return "silent", address
    except OSError as error:
        return type(error).__name__, address
    try:
        with plain, context.wrap_socket(plain):
            return "answered", address
    except OSError as error:
        return f"connected-no-tls-{type(error).__name__}", address


start = time.monotonic()
with concurrent.futures.ThreadPoolExecutor(max_workers=width) as pool:
    results = list(pool.map(look, range(1, 255)))
reads = 0
for outcome, address in results:
    if outcome != "answered":
        continue
    subprocess.run(
        [talosctl, "--talosconfig", talosconfig, "--nodes", address, "version", "--insecure"],
        check=True,
        capture_output=True,
        timeout=30,
    )
    reads += 1
elapsed = time.monotonic() - start

counts = collections.Counter(outcome for outcome, _ in results)
summary = " ".join(f"{name}={counts[name]}" for name in sorted(counts))
print(f"timeout={timeout} at-once={width} seconds={elapsed:.2f} {summary} version-reads={reads}")
if counts != {"answered": 1, "silent": 253}:
    sys.exit("expected one answer and 253 silent addresses, stopping")
