"""B's control: a second route, on another host name, that adds what the installed one must not add.

It sets a cookie and a CORS header on every answer, puts a token on every request and cuts a request after
30 seconds. The token is synthetic, lives five minutes and is printed nowhere.
"""
import json

import lab

route = {
    "apiVersion": "gateway.networking.k8s.io/v1",
    "kind": "HTTPRoute",
    "metadata": {"name": "rehearsal-control", "namespace": "bronzeward"},
    "spec": {
        "parentRefs": [{"name": "public", "namespace": "gateway", "sectionName": "https"}],
        "hostnames": ["control.rehearsal.test"],
        "rules": [{
            "backendRefs": [{"name": "bronzeward", "port": 443}],
            "timeouts": {"request": "30s"},
            "filters": [
                {"type": "ResponseHeaderModifier", "responseHeaderModifier": {"add": [
                    {"name": "Set-Cookie", "value": "rehearsal=control"},
                    {"name": "Access-Control-Allow-Origin", "value": "https://elsewhere.example"}]}},
                {"type": "RequestHeaderModifier", "requestHeaderModifier": {"set": [
                    {"name": "Authorization", "value": "Bearer " + lab.mint()}]}},
            ],
        }],
    },
}
print(lab.k("apply", "-f", "-", data=json.dumps(route)))
status = json.loads(lab.k("-n", "bronzeward", "get", "httproute", "rehearsal-control", "-o", "json"))["status"]
for parent in status.get("parents", []):
    print({c["type"]: c["status"] for c in parent["conditions"]})
