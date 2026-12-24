"""The first words of every refusal a node gave to a dry run, up to the document kind.

Usage: run/refusal-shapes.py <evidence file>...

Names, line numbers and values are left out. Each shape carries how many refusals had it.
"""

import collections
import pathlib
import re
import sys

PREFIX = "rpc error: code = "
# "<code> desc = " and then either the document or the validation summary and the document's kind.
SHAPE = re.compile(
    r"(?P<head>\w+ desc = )"
    r"(?:(?P<decode>error decoding document )(?P<path>\S+)"
    r"|(?P<summary>\d+ errors? occurred:)\s+\* (?P<document>[\w.]+))"
)


def shape(rest):
    match = SHAPE.match(rest)
    if match is None:
        sys.exit("a refusal of another form; widen SHAPE")
    if match["decode"]:
        # "version/kind/name": the name is left out. The evidence masks a long path as "<long>".
        parts = match["path"].split("/")
        kept = parts[:-1] if len(parts) > 1 else ["<long>"]
        return f"{PREFIX}{match['head']}{match['decode']}{'/'.join(kept)}/"
    end = rest[match.end() :][:1]  # "/" before a document's name, ":" for a document without one
    return f"{PREFIX}{match['head']}{match['summary']} * {match['document']}{end}"


def main():
    counts = collections.Counter()
    for name in sys.argv[1:]:
        for line in pathlib.Path(name).read_text().splitlines():
            if PREFIX in line:
                counts[shape(line.split(PREFIX, 1)[1])] += 1
    print(f"refusals={sum(counts.values())} shapes={len(counts)}")
    for text, count in sorted(counts.items()):
        print(f"{count:3} {text}")


if __name__ == "__main__":
    main()
