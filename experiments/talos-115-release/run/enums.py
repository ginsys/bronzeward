#!/usr/bin/env python3
"""Usage: run/enums.py <v1.14 machinery module directory> <v1.15 machinery module directory>

List the values v1.15 allows in an existing place that v1.14 did not, and the reverse, from two
sources in the modules: the enum lists of the published configuration schema (per definition and
property) and the name tables of the generated enum types. A decode check that reads keys does not
see these. Neither source holds the values a hand-written Validate function accepts.
"""

import json
import pathlib
import re
import sys


def schema(module):
    path = module / "config/schemas/config.schema.json"
    out = {}
    for name, definition in json.loads(path.read_text(encoding="utf-8"))["$defs"].items():
        for prop, shape in definition.get("properties", {}).items():
            values = shape.get("enum") or shape.get("items", {}).get("enum")
            if values is not None:
                out[f"{name}.{prop}"] = set(values)
    return out


def enumers(module):
    out = {}
    for path in module.rglob("*.go"):
        if "enumer" not in path.name:
            continue
        text = path.read_text(encoding="utf-8")
        for match in re.finditer(r'const _(\w+?)Name = "((?:[^"\\]|\\.)*)"', text):
            type_name, names = match.group(1), match.group(2)
            if type_name.endswith("Lower"):
                continue
            slices = re.findall(rf"_{type_name}Name\[(\d+):(\d+)\]:", text)
            values = {names[int(a) : int(b)] for a, b in slices}
            out[f"{path.parent.relative_to(module)}.{type_name}"] = values
    return out


def compare(source, old, new):
    print(f"{source} places v1.14={len(old)} v1.15={len(new)}")
    for place in sorted(old.keys() & new.keys()):
        for value in sorted(new[place] - old[place], key=str):
            print(f"{source} added {place} {value}")
        for value in sorted(old[place] - new[place], key=str):
            print(f"{source} removed {place} {value}")


def main():
    if len(sys.argv) != 3:
        sys.exit(__doc__)
    old, new = (pathlib.Path(a) for a in sys.argv[1:])
    compare("schema", schema(old), schema(new))
    compare("enum", enumers(old), enumers(new))


if __name__ == "__main__":
    main()
