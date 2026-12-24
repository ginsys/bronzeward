"""Copy machinery v1.14.9's loader and validation into a module of another path, beside v1.15.0.

Usage: copy.py <package list> <v1.14.9 module dir> <v1.15.0 module dir> <new directory>
               [--share <package>]... [--copy-api]

A package named by --share, and every package under api/ without --copy-api, is not copied: the
copy imports the v1.15.0 one.
"""

import argparse
import os
import pathlib
import re
import shutil

OLD = "github.com/siderolabs/talos/pkg/machinery"
NEW = "example.test/m114"
# Writable copies of files the module cache holds read-only.
WRITE = 0o600


def copy_package(src, out, pattern, swap):
    out.mkdir(parents=True, exist_ok=True)
    files = lines = 0
    for entry in sorted(src.iterdir()):
        if entry.is_file() and not entry.name.endswith("_test.go"):
            data = entry.read_bytes()
            if entry.suffix == ".go":
                data = pattern.sub(swap, data.decode()).encode()
                files += 1
                lines += data.count(b"\n")
            (out / entry.name).write_bytes(data)
        # Embedded data sits in directories without Go files.
        elif entry.is_dir() and entry.name != "testdata" and not any(entry.rglob("*.go")):
            shutil.copytree(entry, out / entry.name, copy_function=shutil.copyfile)
            os.chmod(out / entry.name, 0o700)
    return files, lines


def write_module(src, newer, out):
    mod = (newer / "go.mod").read_text().replace(f"module {OLD}", f"module {NEW}", 1)
    # A dependency only the older library has keeps its old version.
    required = re.compile(r"^\t(\S+) (v\S+)", re.MULTILINE)
    have = {name for name, _ in required.findall(mod)}
    only_old = [(n, v) for n, v in required.findall((src / "go.mod").read_text()) if n not in have]
    mod += f"\nrequire {OLD} v1.15.0\n" + "".join(f"require {n} {v}\n" for n, v in only_old)
    (out / "go.mod").write_text(mod)
    shutil.copyfile(newer / "go.sum", out / "go.sum")
    os.chmod(out / "go.sum", WRITE)
    print("requirements only v1.14.9 has:", ", ".join(f"{n} {v}" for n, v in only_old))


def main():
    parser = argparse.ArgumentParser()
    for name in ("listing", "src", "newer", "dst"):
        parser.add_argument(name, type=pathlib.Path)
    parser.add_argument("--share", action="append", default=[])
    parser.add_argument("--copy-api", action="store_true")
    args = parser.parse_args()

    packages = [
        p
        for p in args.listing.read_text().split()
        if p not in args.share and (args.copy_api or not p.startswith("api/"))
    ]
    wanted = set(packages)
    pattern = re.compile('"' + re.escape(OLD) + '/([^"]+)"')

    def swap(match):
        return f'"{NEW}/{match[1]}"' if match[1] in wanted else match[0]

    out = args.dst / "m114"
    files = lines = 0
    for package in packages:
        added_files, added_lines = copy_package(args.src / package, out / package, pattern, swap)
        files += added_files
        lines += added_lines
    shutil.copyfile(args.src / "LICENSE", out / "LICENSE")
    write_module(args.src, args.newer, out)
    headed = sum("Mozilla Public" in p.read_text() for p in out.rglob("*.go"))
    print(f"packages={len(packages)} go-files={files} lines={lines} files-with-mpl-header={headed}")


if __name__ == "__main__":
    main()
