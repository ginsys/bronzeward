#!/usr/bin/env python3
"""Print the signature identity the installation example verifies (ginsys/bronzeward#1611).

Reads the one OCIRepository of the Markdown page's YAML blocks and prints its issuer pattern, then
its subject pattern, one per line. The release verifies what it signed with these two, so the
published example is checked against the real signature. Only the single-quoted form is read; any
other shape is refused.

Usage: page-identity.py PAGE
"""

import pathlib
import re
import sys


def fail(message):
    print(f"page-identity: {message}", file=sys.stderr)
    sys.exit(1)


def main():
    if len(sys.argv) != 2:
        fail("usage: page-identity.py PAGE")
    text = pathlib.Path(sys.argv[1]).read_text(encoding="utf-8")
    documents = [
        document
        for block in re.findall(r"^```yaml\n(.*?)^```$", text, re.MULTILINE | re.DOTALL)
        for document in re.split(r"^---[ \t]*$", block, flags=re.MULTILINE)
        if re.search(r"^kind: OCIRepository[ \t]*$", document, re.MULTILINE)
    ]
    if len(documents) != 1:
        fail(f"{len(documents)} OCIRepository documents in the page's YAML blocks, want one")
    if not re.search(r"^\s*matchOIDCIdentity:[ \t]*$", documents[0], re.MULTILINE):
        fail("the OCIRepository has no matchOIDCIdentity")
    values = []
    for key in ("issuer", "subject"):
        lines = re.findall(rf"^\s*(?:- )?{key}:(.*)$", documents[0], re.MULTILINE)
        if len(lines) != 1:
            fail(f"{len(lines)} {key} lines in the OCIRepository, want one")
        value = re.fullmatch(r"[ \t]*'([^']+)'[ \t]*(?:#.*)?", lines[0])
        if not value:
            fail(f"the {key} is not a single-quoted pattern: {lines[0].strip()!r}")
        values.append(value.group(1))
    print("\n".join(values))


if __name__ == "__main__":
    main()
