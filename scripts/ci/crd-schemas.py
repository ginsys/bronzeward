#!/usr/bin/env python3
"""Write one JSON schema per served CustomResourceDefinition version, for kubeconform.

An object that lists its properties refuses any other, as kubeconform -strict does for the built-in
kinds. The API server's CEL rules and admission webhooks are not reproduced.

Usage: crd-schemas.py <out dir> <manifest.yaml>...
"""

import json
import pathlib
import sys

import yaml


def strict(schema):
    out = dict(schema)
    if "properties" in out:
        out["properties"] = {name: strict(value) for name, value in out["properties"].items()}
        if not out.get("x-kubernetes-preserve-unknown-fields"):
            out.setdefault("additionalProperties", False)
    if isinstance(out.get("additionalProperties"), dict):
        out["additionalProperties"] = strict(out["additionalProperties"])
    if isinstance(out.get("items"), dict):
        out["items"] = strict(out["items"])
    return out


def main(argv):
    if len(argv) < 3:
        print("usage: crd-schemas.py <out dir> <manifest.yaml>...", file=sys.stderr)
        return 2
    out = pathlib.Path(argv[1])
    for manifest in argv[2:]:
        written = 0
        with open(manifest, encoding="utf-8") as f:
            for doc in yaml.safe_load_all(f):
                if not doc or doc.get("kind") != "CustomResourceDefinition":
                    continue
                spec = doc["spec"]
                for version in spec["versions"]:
                    if not version.get("served"):
                        continue
                    kind = spec["names"]["kind"]
                    name = f"{spec['group']}_{kind.lower()}_{version['name']}.json"
                    schema = strict(version["schema"]["openAPIV3Schema"])
                    # kubeconform looks the schema up in lower case; the API server does not.
                    schema.setdefault("properties", {}).update(
                        kind={"enum": [kind]},
                        apiVersion={"enum": [f"{spec['group']}/{version['name']}"]},
                    )
                    (out / name).write_text(json.dumps(schema), encoding="utf-8")
                    written += 1
        if not written:
            print(f"crd-schemas: no served CustomResourceDefinition in {manifest}", file=sys.stderr)
            return 1
    return 0


if __name__ == "__main__":
    sys.exit(main(sys.argv))
