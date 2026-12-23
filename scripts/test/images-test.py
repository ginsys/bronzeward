#!/usr/bin/env python3
"""Check the container images scripts/release/images.sh built (ginsys/bronzeward#1609).

Usage: images-test.py <images.sh output directory, built with IMAGES_LOAD=1> <archive directory>

On linux/amd64 and linux/arm64 both images hold a program of that platform, LICENSE and their
archive's files and notices; the web notices name every Go module of that platform's Caddy. Both run
as a numeric non-root user. The server image reports BW_VERSION with every capability dropped and a
read-only root filesystem. The web image passes the pod checks of hosting-test.py, certificate reload
included, under the same restrictions. Needs Docker, go and openssl.
"""

import importlib.util
import json
import os
import re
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


def apply_layer(files, layer):
    """Change files (path to bytes) as one layer does, its whiteouts included."""
    entries = list(layer)
    # A whiteout removes what earlier layers hold, never an entry of its own layer.
    for e in entries:
        directory, _, name = e.name.removeprefix("./").rpartition("/")
        if not name.startswith(".wh."):
            continue
        opaque = name == ".wh..wh..opq"
        gone = directory if opaque else os.path.join(directory, name.removeprefix(".wh."))
        for path in [p for p in files if p.startswith(f"{gone}/") or (not opaque and p == gone)]:
            del files[path]
    for e in entries:
        path = e.name.removeprefix("./")
        if e.isdir() or os.path.basename(path).startswith(".wh."):
            continue
        files.pop(path, None)
        if e.isfile():
            files[path] = layer.extractfile(e).read()


def platforms(oci):
    """Each platform's image configuration and files, from an OCI image archive."""
    found = {}
    with tarfile.open(oci) as image:
        def blob(digest):
            return image.extractfile("blobs/" + digest.replace(":", "/"))

        manifests = json.load(image.extractfile("index.json"))["manifests"]
        if len(manifests) == 1 and "index" in manifests[0]["mediaType"]:
            manifests = json.load(blob(manifests[0]["digest"]))["manifests"]
        for m in manifests:
            manifest = json.load(blob(m["digest"]))
            files = {}
            for layer in manifest["layers"]:
                with tarfile.open(fileobj=blob(layer["digest"]), mode="r:*") as t:
                    apply_layer(files, t)
            name = f"{m['platform']['os']}/{m['platform']['architecture']}"
            found[name] = (json.load(blob(manifest["config"]["digest"])), files)
    return found


def modules(binary, work):
    """The path@version of each Go module a binary links, its replacement where it has one."""
    path = os.path.join(work, "binary")
    with open(path, "wb") as f:
        f.write(binary)
    info = subprocess.run(["go", "version", "-m", path], check=True, capture_output=True, text=True).stdout
    found = []
    for fields in (line.split("\t") for line in info.splitlines()):
        if fields[1:2] == ["dep"]:
            found.append(f"{fields[2]}@{fields[3]}")
        elif fields[1:2] == ["=>"] and found:
            found[-1] = f"{fields[2]}@{fields[3]}"
    return found


def check_image(target, arch, config, files, directory, work):
    """One platform's configuration, and its files against the unpacked archive they come from."""
    failures = []
    if (config.get("os"), config.get("architecture")) != ("linux", arch):
        failures.append(f"the configuration says {config.get('os')}/{config.get('architecture')}")
    user = config.get("config", {}).get("User", "")
    uid = user.split(":")[0]
    if not uid.isdigit() or int(uid) == 0:
        failures.append(f"runs as {user!r}, not a numeric non-root user")
    machine = int.from_bytes(files.get(PROGRAMS[target], b"")[18:20], "little")
    if machine != MACHINES[arch]:
        failures.append(f"the program's ELF machine is {machine}, want {MACHINES[arch]}")
    if files.get("LICENSE") != hosting.read(os.path.join(ROOT, "LICENSE")):
        failures.append("/LICENSE is not the repository's")
    notices = hosting.read(os.path.join(directory, "THIRD_PARTY_NOTICES.txt"))
    got = files.get("THIRD_PARTY_NOTICES.txt", b"")
    if target == "server":
        if files.get("bronzeward") != hosting.read(os.path.join(directory, "bronzeward")):
            failures.append("/bronzeward is not the archive's")
        if got != notices:
            failures.append("the notices are not the archive's")
    else:
        dist = os.path.join(directory, "dist")
        for parent, _, names in os.walk(dist):
            for name in names:
                path = os.path.join(parent, name)
                relative = os.path.relpath(path, dist)
                if files.get(f"srv/bronzeward/{relative}") != hosting.read(path):
                    failures.append(f"the console's {relative} is not the archive's")
        # The previous release's notices ship exactly where its files do: those web-assets.txt does not list.
        own = set(hosting.read(os.path.join(directory, "web-assets.txt")).decode().split())
        carried = any(f"assets/{name}" not in own for name in os.listdir(os.path.join(dist, "assets")))
        previous = "THIRD_PARTY_NOTICES.previous.txt"
        want = hosting.read(os.path.join(directory, previous)) if carried else None
        if files.get(previous) != want:
            failures.append(f"/{previous} is {'not the archive' if carried else 'there with nothing carried'}")
        linked = modules(files.get(PROGRAMS[target], b""), work)
        added = got[len(notices) :]
        # A section is a rule, "path@version: file name", a blank line and that file's text.
        sections = re.findall(rb"={80}\n([^\n]+?): [^\n]+\n\n(.*?)(?=\n={80}\n|\Z)", added, re.DOTALL)
        with_text = {name.decode() for name, text in sections if text.strip()}
        missing = [m for m in linked if m not in with_text]
        if not got.startswith(notices) or not linked or missing:
            failures.append(f"the notices are not the archive's followed by Caddy's; missing {missing}")
    return [f"{target} linux/{arch}: {f}" for f in failures]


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
        for arch in MACHINES:
            with tarfile.open(os.path.join(archives, f"bronzeward_{v}_linux_{arch}.tar.gz")) as t:
                t.extractall(os.path.join(work, arch), filter="data")
        web = hosting.unpack(archives, os.path.join(work, "web"))
        if web is None:
            return 1
        for target in images:
            hosting.docker("load", "-i", os.path.join(out, f"{target}.tar"))
            built = platforms(os.path.join(out, f"{target}.oci.tar"))
            want = [f"linux/{arch}" for arch in MACHINES]
            if sorted(built) != want:
                failures.append(f"{target}: built for {sorted(built)}, want {want}")
            for arch in MACHINES:
                if f"linux/{arch}" in built:
                    directory = web if target == "web" else os.path.join(work, arch)
                    failures += check_image(target, arch, *built[f"linux/{arch}"], directory, work)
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
