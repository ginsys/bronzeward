#!/usr/bin/env python3
"""Fill the ResourceSet template with what a release knows.

Writes deploy/kubernetes/install/resourceset.yaml with the release tag, the two image references, the
OpenBao setup script and policies (from options/openbao-setup and fixtures/openbao/policies) and the
included OpenBao's configuration (from options/openbao). The repository holds no second copy of any
of them. The policies' key names and the configuration's namespace become placeholders that the
template replaces with the operator's values.

Usage: fill-resourceset.py --tag v0.N.0-alpha.M --server-image REF@sha256:... \\
           --web-image REF@sha256:... --output FILE
"""

import argparse
import json
import pathlib
import re
import sys

ROOT = pathlib.Path(__file__).resolve().parents[2]
TEMPLATE = ROOT / "deploy/kubernetes/install/resourceset.yaml"
SETUP = ROOT / "deploy/kubernetes/options/openbao-setup/setup.sh"
CONFIG = ROOT / "deploy/kubernetes/options/openbao/config.yaml"
POLICIES = ROOT / "fixtures/openbao/policies"
IDENTITIES = ("ingestion", "compiler", "metadata", "executor", "signer", "presence", "orphan-report")
KEYS = ("baseline", "staging", "digest", "artifact")


def fail(message):
    print(f"fill-resourceset: {message}", file=sys.stderr)
    sys.exit(1)


def literal(text):
    """A string literal of the template language: JSON's escapes are all Go's too."""
    return json.dumps(text, ensure_ascii=False)


def policy(identity):
    text = (POLICIES / f"bw-{identity}.hcl").read_text(encoding="utf-8")
    for key in KEYS:
        text = re.sub(rf'"(transit/(?:encrypt|decrypt|hmac)/)bw-{key}"', rf'"\1@{key}@"', text)
    left = re.search(r'^path "transit/(?!keys/\*")[^"@]*"', text, re.MULTILINE)
    if left:
        fail(f"bw-{identity}.hcl names a Transit path no parameter covers: {left.group(0)}")
    return text


def openbao_config():
    lines = CONFIG.read_text(encoding="utf-8").split("\n")
    start = lines.index("  config.hcl: |") + 1
    block = []
    for line in lines[start:]:
        if line and not line.startswith("    "):
            break
        block.append(line[4:])
    text = "\n".join(block).rstrip("\n") + "\n"
    name = "bronzeward-openbao.bronzeward.svc"
    if name not in text:
        fail(f"{CONFIG.name} no longer names {name}")
    return text.replace(name, "bronzeward-openbao.@namespace@.svc")


def main():
    parser = argparse.ArgumentParser(description=__doc__.split("\n")[0])
    parser.add_argument("--tag", required=True)
    parser.add_argument("--server-image", required=True)
    parser.add_argument("--web-image", required=True)
    parser.add_argument("--output", required=True, type=pathlib.Path)
    args = parser.parse_args()

    if not re.fullmatch(r"v[0-9]+\.[0-9]+\.[0-9]+(-[a-z]+\.[0-9]+)?", args.tag):
        fail(f"--tag {args.tag!r} is not a release tag")
    for image in (args.server_image, args.web_image):
        if not re.fullmatch(r"[A-Za-z0-9][A-Za-z0-9._:/-]*@sha256:[0-9a-f]{64}", image):
            fail(f"image {image!r} is not a reference with a sha256 digest")

    files = {"setup.sh": SETUP.read_text(encoding="utf-8")}
    files.update({f"bw-{identity}.hcl": policy(identity) for identity in IDENTITIES})
    values = {
        "release": [f"<<- $release := {literal(args.tag)} >>"],
        "settle-release": [f"<<- $release := {literal(args.tag)} >>"],
        "images": [
            f"<<- $images := dict \"server\" {literal(args.server_image)} \"web\" {literal(args.web_image)} >>"
        ],
        "setup-files": ["<<- $files := dict >>"]
        + [f"<<- $_ := set $files {literal(name)} {literal(text)} >>" for name, text in files.items()],
        "openbao-config": [f"<<- $hcl := {literal(openbao_config())} >>"],
    }

    out = []
    seen = []
    for line in TEMPLATE.read_text(encoding="utf-8").split("\n"):
        marker = re.search(r"<</\* bw:([a-z-]+) \*/>>$", line)
        if not marker:
            out.append(line)
            continue
        name = marker.group(1)
        indent = line[: len(line) - len(line.lstrip())]
        seen.append(name)
        out.extend(indent + statement for statement in values.get(name, []))
    if sorted(seen) != sorted(values):
        fail(f"{TEMPLATE.name} has the markers {sorted(seen)}, want each of {sorted(values)} once")
    args.output.write_text("\n".join(out), encoding="utf-8")


if __name__ == "__main__":
    main()
