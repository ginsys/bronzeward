"""C: read what the included OpenBao holds, so it can be compared across removal and restart.

    openbao-read.py prepare             write the synthetic marker and ciphertext
    openbao-read.py marker <name>       write one more marker (the control)
    openbao-read.py read <label>        write ev/openbao-<label>.json
The root token goes to the pod on standard input only.
"""
import base64
import hashlib
import json
import sys

import lab

POD = "bronzeward-openbao-0"
TEXT = "rehearsal synthetic text"
with open(lab.W + "/secrets/init.json") as f:
    ROOT = json.load(f)["root_token"]


def bao(namespace, *args, ok=(0,)):
    script = 'read -r BAO_TOKEN; export BAO_TOKEN; BAO_NAMESPACE="$1"; export BAO_NAMESPACE; shift; exec bao "$@"'
    try:
        return lab.k("-n", "bronzeward", "exec", "-i", POD, "--", "sh", "-c", script, "sh", namespace, *args,
                     data=ROOT + "\n")
    except RuntimeError as e:
        if 2 in ok and ("No value found" in str(e) or "exit code 2" in str(e)):
            return None
        raise


def js(namespace, *args, ok=(0,)):
    out = bao(namespace, *args, ok=ok)
    return json.loads(out) if out else None


def mounts(namespace):
    return js(namespace, "secrets", "list", "-format=json")


def where():
    """The namespace, its KV v2 mount and its Transit mount."""
    for ns in js("", "namespace", "list", "-format=json", ok=(0, 2)) or [""]:
        m = mounts(ns)
        kv = [p for p, v in m.items() if v["type"] == "kv"]
        transit = [p for p, v in m.items() if v["type"] == "transit"]
        if kv and transit:
            return ns, kv[0].rstrip("/"), transit[0].rstrip("/")
    raise SystemExit("no namespace holds both a KV and a Transit mount")


def walk(ns, mount, prefix=""):
    for name in js(ns, "kv", "list", "-format=json", "-mount=" + mount, prefix or "/", ok=(0, 2)) or []:
        if name.endswith("/"):
            yield from walk(ns, mount, prefix + name)
        else:
            yield prefix + name


def read(label):
    state = {}
    status = js("", "status", "-format=json")
    state["status"] = {x: status.get(x) for x in ("cluster_id", "cluster_name", "initialized", "sealed", "version")}
    spaces = js("", "namespace", "list", "-format=json", ok=(0, 2)) or []
    state["namespaces"] = spaces
    for ns in ["", *spaces]:
        s = state[f"namespace '{ns}'"] = {}
        for kind, command in (("mounts", "secrets"), ("auth", "auth")):
            s[kind] = {p: [v["type"], v.get("uuid")] for p, v in js(ns, command, "list", "-format=json").items()}
        s["policies"] = {}
        for name in js(ns, "policy", "list", "-format=json"):
            if name != "root":
                text = js(ns, "read", "-format=json", "sys/policies/acl/" + name)["data"]["policy"]
                s["policies"][name] = "sha256 " + hashlib.sha256(text.encode()).hexdigest()
        for path, v in s["mounts"].items():
            mount = path.rstrip("/")
            if v[0] == "transit":
                for key in (js(ns, "list", "-format=json", mount + "/keys", ok=(0, 2)) or []):
                    d = js(ns, "read", "-format=json", f"{mount}/keys/{key}")["data"]
                    s[f"transit {mount}/{key}"] = {"type": d["type"], "latest_version": d["latest_version"],
                                                   "versions": d["keys"]}
            if v[0] == "kv":
                for secret in walk(ns, mount):
                    d = js(ns, "kv", "metadata", "get", "-format=json", "-mount=" + mount, secret)["data"]
                    s[f"kv {mount}/{secret}"] = {"current_version": d["current_version"], "created": d["created_time"]}
    ns, kv, transit = where()
    state["marker"] = js(ns, "kv", "get", "-format=json", "-mount=" + kv, "rehearsal-marker")["data"]["data"]["value"]
    with open(lab.W + "/ev/ciphertext.txt") as f:
        cipher = f.read().strip()
    plain = js(ns, "write", "-format=json", f"{transit}/decrypt/bw-baseline", "ciphertext=" + cipher)["data"]["plaintext"]
    state["decrypted"] = base64.b64decode(plain).decode()
    with open(f"{lab.W}/ev/openbao-{label}.json", "w") as f:
        json.dump(state, f, indent=1, sort_keys=True)
        f.write("\n")
    kinds = [k for s in state.values() if isinstance(s, dict) for k in s if k.startswith(("kv ", "transit "))]
    print(f"{label}: {len(kinds)} keys and secrets; marker {state['marker']!r}; decrypted {state['decrypted']!r}")


if sys.argv[1] == "prepare":
    ns, kv, transit = where()
    bao(ns, "kv", "put", "-mount=" + kv, "rehearsal-marker", "value=rehearsal synthetic marker")
    out = js(ns, "write", "-format=json", f"{transit}/encrypt/bw-baseline",
             "plaintext=" + base64.b64encode(TEXT.encode()).decode())
    with open(lab.W + "/ev/ciphertext.txt", "w") as f:
        f.write(out["data"]["ciphertext"] + "\n")
    print(f"namespace '{ns}', KV {kv}, Transit {transit}: marker and ciphertext written")
elif sys.argv[1] == "marker":
    ns, kv, _ = where()
    bao(ns, "kv", "put", "-mount=" + kv, sys.argv[2], "value=rehearsal synthetic control")
    print("written " + sys.argv[2])
else:
    read(sys.argv[2])
