"""Print only the audience, authorized party and scope claims of the lab's synthetic tokens.

No token and no signature is printed. Usage: aud.py <token.json>...
"""

import base64
import json
import sys


def claims(value):
    parts = value.split(".")
    if len(parts) != 3:
        return None
    body = parts[1] + "=" * (-len(parts[1]) % 4)
    return json.loads(base64.urlsafe_b64decode(body))


def walk(node, path=""):
    if isinstance(node, dict):
        for key, value in node.items():
            walk(value, f"{path}.{key}" if path else key)
    elif isinstance(node, str) and (read := claims(node)):
        kept = {k: read.get(k) for k in ("aud", "azp", "client_id", "scope")}
        print(f"  {path}: {json.dumps(kept)}")


for name in sys.argv[1:]:
    print(name.split("/")[-2])
    with open(name) as handle:
        walk(json.load(handle))
