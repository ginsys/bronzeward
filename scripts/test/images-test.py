#!/usr/bin/env python3
"""Check the container images scripts/release/images.sh built (ginsys/bronzeward#1609).

Usage: images-test.py <images.sh output directory, built with IMAGES_LOAD=1> <archive directory>

Both images hold LICENSE and the notices of their archive, run as a numeric non-root user and hold
linux/amd64 and linux/arm64 programs. The server image reports BW_VERSION with every capability
dropped and a read-only root filesystem. The web image passes the pod checks of hosting-test.py,
certificate reload included, under the same restrictions. Needs Docker and openssl.
"""

import importlib.util
import json
import os
import shutil
import subprocess
import sys
import tarfile
import tempfile

ROOT = os.path.dirname(os.path.dirname(os.path.dirname(os.path.abspath(__file__))))
spec = importlib.util.spec_from_file_location("hosting_test", os.path.join(ROOT, "scripts", "test", "hosting-test.py"))
hosting = importlib.util.module_from_spec(spec)
spec.loader.exec_module(hosting)

MACHINES = {"amd64": 62, "arm64": 183}  # ELF e_machine
PROGRAMS = {"server": "bronzeward", "web": "usr/bin/caddy"}


def programs(oci, path):
    """Each platform's machine number of the program at path, from an OCI image archive."""
    found = {}
    with tarfile.open(oci) as image:
        def blob(digest):
            return image.extractfile("blobs/" + digest.replace(":", "/"))

        manifests = json.load(image.extractfile("index.json"))["manifests"]
        if len(manifests) == 1 and "index" in manifests[0]["mediaType"]:
            manifests = json.load(blob(manifests[0]["digest"]))["manifests"]
        for m in manifests:
            for layer in reversed(json.load(blob(m["digest"]))["layers"]):
                with tarfile.open(fileobj=blob(layer["digest"]), mode="r:*") as t:
                    member = next((e for e in t if e.name.lstrip("./") == path and e.isfile()), None)
                    if member is None:
                        continue
                    header = t.extractfile(member).read(20)
                    found[m["platform"]["architecture"]] = int.from_bytes(header[18:20], "little")
                    break
    return found


def copied(image, path, work):
    """The bytes of a file in an image."""
    container = hosting.docker("create", image)
    try:
        target = os.path.join(work, "copied")
        hosting.docker("cp", f"{container}:{path}", target)
        return hosting.read(target)
    finally:
        hosting.docker("rm", container)


def main(argv):
    if len(argv) != 3:
        print(__doc__, file=sys.stderr)
        return 2
    out, archives = argv[1], argv[2]
    version = os.environ["BW_VERSION"]
    v = version.removeprefix("v")
    images = {t: f"bw-images-test/{t}:{v}" for t in ("server", "web")}
    failures = []
    work = tempfile.mkdtemp(prefix="bw-images-")
    try:
        server = os.path.join(work, "server")
        with tarfile.open(os.path.join(archives, f"bronzeward_{v}_linux_amd64.tar.gz")) as t:
            t.extractall(server, filter="data")
        web = hosting.unpack(archives, os.path.join(work, "web"))
        if web is None:
            return 1
        for target, image in images.items():
            hosting.docker("load", "-i", os.path.join(out, f"{target}.tar"))
            user = hosting.docker("inspect", "-f", "{{.Config.User}}", image)
            uid = user.split(":")[0]
            if not uid.isdigit() or int(uid) == 0:
                failures.append(f"{target}: runs as {user!r}, not a numeric non-root user")
            machines = programs(os.path.join(out, f"{target}.oci.tar"), PROGRAMS[target])
            if machines != MACHINES:
                failures.append(f"{target}: the programs' platforms and ELF machines are {machines}, want {MACHINES}")
        for target, directory in (("server", server), ("web", web)):
            if copied(images[target], "/LICENSE", work) != hosting.read(os.path.join(ROOT, "LICENSE")):
                failures.append(f"{target}: /LICENSE is not the repository's")
            notices = hosting.read(os.path.join(directory, "THIRD_PARTY_NOTICES.txt"))
            got = copied(images[target], "/THIRD_PARTY_NOTICES.txt", work)
            if target == "server" and got != notices:
                failures.append("server: the notices are not the archive's")
            if target == "web" and not (got.startswith(notices) and b"github.com/caddyserver/caddy/v2@" in got[len(notices) :]):
                failures.append("web: the notices are not the archive's followed by Caddy's")
        got = hosting.docker("run", "--rm", "--read-only", "--cap-drop", "ALL", images["server"], "version")
        if got != version:
            failures.append(f"server: version reports {got!r}, not {version!r}")
        failures += [f"web: {f}" for f in hosting.check_pod(images["web"], web, hosting.expected_headers(), ["--cap-drop", "ALL"], [])]
    except subprocess.CalledProcessError as e:
        failures.append(f"{e}: {e.stderr}")
    finally:
        subprocess.run(["docker", "image", "rm", *images.values()], check=False, capture_output=True)
        shutil.rmtree(work, ignore_errors=True)
    for f in failures:
        print("FAIL:", f, file=sys.stderr)
    print(f"images-test: {'failed' if failures else 'both images hold their files and run restricted'}")
    return 1 if failures else 0


if __name__ == "__main__":
    sys.exit(main(sys.argv))
