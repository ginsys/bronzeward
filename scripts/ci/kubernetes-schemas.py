#!/usr/bin/env python3
"""Write the schemas that manifests-check.sh validates Kubernetes' own kinds against.

Usage: kubernetes-schemas.py [commit of yannh/kubernetes-json-schema, default its master]
"""

import hashlib
import json
import pathlib
import shutil
import sys
import urllib.request

SOURCE = "yannh/kubernetes-json-schema"
# One file for each kind the manifests hold, under the name kubeconform asks for.
SCHEMAS = (
    "clusterrolebinding-rbac-v1",
    "configmap-v1",
    "deployment-apps-v1",
    "ingress-networking-v1",
    "job-batch-v1",
    "poddisruptionbudget-policy-v1",
    "role-rbac-v1",
    "rolebinding-rbac-v1",
    "service-v1",
    "serviceaccount-v1",
    "statefulset-apps-v1",
)
README = """\
Schemas from {source} at {commit}, directory {directory}, Apache-2.0
(Copyright 2017 Gareth Rushgrove, Yanh Hamon), generated from Kubernetes' OpenAPI description; the
descriptions are removed here. Written by `python3 scripts/ci/kubernetes-schemas.py [commit]`: a new
Kubernetes version changes the whole set, and the review input limit may then ask for another route.
"""


def bare(node):
    """Drop every description that annotates a schema. A property of that name is an object, and stays."""
    if isinstance(node, list):
        return [bare(item) for item in node]
    if not isinstance(node, dict):
        return node
    return {k: bare(v) for k, v in node.items() if not (k == "description" and isinstance(v, str))}


def get(url, accept="*/*"):
    request = urllib.request.Request(url, headers={"Accept": accept})
    with urllib.request.urlopen(request, timeout=120) as response:
        return response.read()


def main(commit=None):
    repo = pathlib.Path(__file__).resolve().parents[2]
    versions = (repo / "fixtures/versions.env").read_text(encoding="utf-8").splitlines()
    version = next(line.partition("=")[2] for line in versions if line.startswith("KUBERNETES_VERSION="))
    if commit is None:
        head = f"https://api.github.com/repos/{SOURCE}/commits/master"
        commit = get(head, "application/vnd.github.sha").decode()
    directory = f"v{version}-standalone-strict"
    base = f"https://raw.githubusercontent.com/{SOURCE}/{commit}/{directory}"
    # Every file is fetched before anything is replaced.
    files = {
        f"{name}.json": (json.dumps(bare(json.loads(get(f"{base}/{name}.json"))), indent=0) + "\n").encode()
        for name in SCHEMAS
    }

    schemas = repo / "scripts/ci/kubernetes-schemas"
    schemas.mkdir(exist_ok=True)
    for old in schemas.iterdir():
        if old.is_dir():
            shutil.rmtree(old)
    target = schemas / version
    target.mkdir()
    for name, content in files.items():
        (target / name).write_bytes(content)
    sums = "".join(f"{hashlib.sha256(files[name]).hexdigest()}  {name}\n" for name in sorted(files))
    (target / "SHA256SUMS").write_text(sums, encoding="utf-8")
    readme = README.format(source=SOURCE, commit=commit, directory=directory)
    (schemas / "README.md").write_text(readme, encoding="utf-8")


if __name__ == "__main__":
    main(*sys.argv[1:])
