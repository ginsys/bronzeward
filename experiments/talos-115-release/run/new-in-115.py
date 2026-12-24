#!/usr/bin/env python3
"""Usage: run/new-in-115.py <v1.14.json> <v1.15.json>

List what the v1.15 decode data holds and the v1.14 one does not, and the reverse: document kinds
(kind and apiVersion), then keys of the documents both hold. The files are Bronzeward's generated
decode data (internal/compile/decodeschema), so the list is what the modules' types say, not what
their release notes say. It does not list new values of existing keys (run/enums.py).
"""

import json
import sys


def keys(shape, at, out):
    """Every key path below one shape; "[]" is a list row, "*" a map value."""
    for name, sub in shape.get("fields", {}).items():
        out.add(at + name)
        keys(sub, at + name + ".", out)
    if "elem" in shape:
        step = "[]." if shape["kind"] == "list" else "*."
        keys(shape["elem"], at + step, out)


def read(path):
    with open(path, encoding="utf-8") as f:
        data = json.load(f)
    docs = {}
    for kind, versions in data.items():
        for version, shape in versions.items():
            found = set()
            keys(shape, "", found)
            docs[(kind, version)] = found
    return docs


def main():
    if len(sys.argv) != 3:
        sys.exit(__doc__)
    old, new = read(sys.argv[1]), read(sys.argv[2])
    print(f"documents v1.14={len(old)} v1.15={len(new)}")
    for kind, version in sorted(new.keys() - old.keys()):
        print(f"new-kind {kind} {version}")
    for kind, version in sorted(old.keys() - new.keys()):
        print(f"removed-kind {kind} {version}")
    for doc in sorted(old.keys() & new.keys()):
        for path in sorted(new[doc] - old[doc]):
            print(f"new-key {doc[0]} {path}")
        for path in sorted(old[doc] - new[doc]):
            print(f"removed-key {doc[0]} {path}")


if __name__ == "__main__":
    main()
