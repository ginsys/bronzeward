# Hosting: TLS, routing and the web files

One origin serves both the web interface and the API
([client contracts §10.1](../../spec/client-contracts.md#101-hosting-and-origin), decision D1 (a)).
The component that terminates TLS routes `/api/v1/` and `/livez` to the server and serves every
other path from the web files. The server listens on plain HTTP, serves no files and sends no CORS
header, and the API never accepts a cookie. The reference terminator is Caddy, at the image
`CADDY_IMAGE` in [`packaging/versions.env`](../../../packaging/versions.env), pinned by digest.

Host names on this page are synthetic: `bronzeward.example.com` for the site and
`idp.example.com` for the identity provider. On Kubernetes, the
[ResourceSet](kubernetes.md) arranges this inside the pod and its route.

## The web archive

A release's `bronzeward-web_<version>.tar.gz` holds:

| File | What it is |
|---|---|
| `dist/` | The web interface's static files. |
| `headers.json` | The response headers every page must carry ([§10.2](../../spec/client-contracts.md#102-script-and-content-policy)). |
| `Caddyfile` | The reference configuration, rendered from `headers.json`. Render it again rather than edit it. |
| `bronzeward-client.example.json` | The client-configuration file to copy and fill in (below). |
| `LICENSE`, `THIRD_PARTY_NOTICES.txt` | The licence (Apache-2.0) and the notices of what the files include. |
| `web-assets.txt` | The files of `dist/assets/` this release built. |
| `THIRD_PARTY_NOTICES.previous.txt` | The notices of the files carried from the previous release. Present only when `dist/` holds some. |

`dist/assets/` also holds the previous release's files, so that a page of that release that is
already open can load them from this one
([client contracts §7](../../spec/client-contracts.md#7-compatibility-and-versioning) item 6).
They are taken from that release's published archive. Serve the whole `dist/`, not a mix of two
archives.

No release is published yet. To build the same archive from a checkout, run
`BW_VERSION=v0.0.0-dev mise run package`, which writes it to `dist/`.

## Caddy

The `Caddyfile` reads every deployment value from the environment, so one rendering serves every
deployment:

| Variable | Value |
|---|---|
| `BW_SITE_ADDRESS` | The site, as `https://bronzeward.example.com`. Caddy obtains and renews its certificate. |
| `BW_SERVER` | The server's `listen` address, as `127.0.0.1:8080`. |
| `BW_WEB_ROOT` | The directory holding the archive's `dist/` files. |
| `BW_ISSUER_ORIGIN` | The identity provider's issuer origin, as `https://idp.example.com`. |
| `BW_PROVIDER_ORIGINS` | The issuer's origin, plus the origins of the token and revocation endpoints its discovery document names, separated by spaces. |

```sh
tar -xzf bronzeward-web_<version>.tar.gz
cd bronzeward-web_<version>
install -m 644 bronzeward-client.example.json dist/bronzeward-client.json   # then fill it in
BW_SITE_ADDRESS=https://bronzeward.example.com BW_SERVER=127.0.0.1:8080 BW_WEB_ROOT="$PWD/dist" \
  BW_ISSUER_ORIGIN=https://idp.example.com BW_PROVIDER_ORIGINS=https://idp.example.com \
  caddy run --config Caddyfile --adapter caddyfile
```

Read the provider origins from the issuer's discovery document
(`https://idp.example.com/.well-known/openid-configuration`, members `issuer`, `token_endpoint`
and `revocation_endpoint`). Where all three share one origin, that origin is the whole list. A
missing origin makes the browser refuse sign-in or sign-out under the page's `connect-src`.

`mise run hosting` serves a built archive through this `Caddyfile` in the pinned image
([`scripts/test/hosting-test.py`](../../../scripts/test/hosting-test.py)). It checks every page's
headers against `headers.json`, with and without a `Range` header. It checks that `/livez` and
`/api/v1/` reach the server, that a client route or a missing file answers with the application,
and that a missing file under `/assets/` answers `404`. A deployment that runs another Caddy
release, or edits the file, runs a configuration this repository has not tested.

## Container images

A release also puts two images on `ghcr.io/ginsys`, for `linux/amd64` and `linux/arm64`
([ginsys/bronzeward#1609](https://github.com/ginsys/bronzeward/issues/1609)). They are built from
the release's archives, and the release's `images.txt` names each one by digest. No release is
published yet, so no image is either.

| Image | What it holds |
|---|---|
| `ghcr.io/ginsys/bronzeward` | The server, as `/bronzeward`, on a minimal base with CA certificates. |
| `ghcr.io/ginsys/bronzeward-web` | Caddy, the web files and a `Caddyfile` for a pod that also runs the server. |

Both run as user 65532 and hold `/LICENSE` and `/THIRD_PARTY_NOTICES.txt`. The web image also holds
`/THIRD_PARTY_NOTICES.previous.txt` when its web files include the previous release's. Both work
with every capability dropped and a read-only root filesystem.

The web image's `Caddyfile` differs from the one above. It expects:

| What | Where |
|---|---|
| HTTPS | Port 8443, for any host name. |
| The certificate and its key | `/tls/tls.crt` and `/tls/tls.key`. |
| The client-configuration file | `/srv/bronzeward/bronzeward-client.json`. |
| The server | `127.0.0.1:8080`, in the same network namespace. |
| `BW_ISSUER_ORIGIN`, `BW_PROVIDER_ORIGINS` | As above. |

Caddy does not notice a renewed certificate file by itself, so the container loads its
configuration again every hour. `BW_RELOAD_SECONDS` sets another interval.

`mise run package` and then `mise run images`, both with `BW_VERSION=v0.0.0-dev`, build the images
from a checkout and check them; nothing is pushed.

## Another terminator

Any TLS terminator works if it does what the `Caddyfile` does:

1. Terminate TLS for the site, with TLS 1.2 or later and a certificate the operators' browsers and
   CLI trust ([§6](../../spec/client-contracts.md#6-tls-trust)). A private CA is added per CLI
   context with `--certificate-authority`, never by turning verification off. No option turns it
   off.
2. Route `/api/v1/*` and `/livez` to the server, unchanged, and send nothing else there.
3. Serve every other path from `dist/`, answering a path with no file with `dist/index.html`,
   except under `/assets/`: there a path with no file is `404`, never the application.
4. Send every header in `headers.json` on every response from the web files, with `{issuerOrigin}`
   and `{providerOrigins}` replaced as above. Serve whole files only: ignore a `Range` header, as the
   `Caddyfile` does, because Caddy sends a refused range's answer without these headers.
5. Add no cookie, CORS header or authentication of its own.

## The client-configuration file

`bronzeward-client.json` at the web root names the identity provider for both clients
([§5](../../spec/client-contracts.md#5-endpoint-discovery-and-context-selection) item 4). It holds
no secret: both clients are public, and the file is read before anyone signs in.

```json
{
  "issuer": "https://idp.example.com",
  "audience": "<the server's auth.oidc.audience>",
  "cliClientId": "<the CLI client's ID>",
  "webClientId": "<the web client's ID>",
  "scopes": "<optional: scopes requested after openid offline_access>",
  "ingestWaitSeconds": "<optional, web only: a number of seconds>"
}
```

`ingestWaitSeconds` is how long the web interface waits for a write that the server still reports as
in progress, before it tells the person the outcome is unknown. Leave it out for the default of 120
seconds. A longer claim lease that the server serves raises the wait to the lease. The CLI keeps its
own `--ingest-wait` and ignores this member. Write it as a JSON number, not a string.

Leave `scopes` out when the provider needs none, and never list `openid` or `offline_access`
in it. The web interface also asks for `profile` by itself when the provider lists it, to read the
signed-in person's name from the provider's userinfo for the page header, so `profile` need not be listed.
The web interface reads the file from its own origin. The CLI imports it with
`bronzewardctl context add <name> --from https://bronzeward.example.com`, which stores the CLI
client's ID. The [identity-provider page](identity-provider.md) gives Zitadel's values.

The issuer must be `https`, or `http` to a loopback address. The server's own rule for its
issuer also allows the hosts listed in `auth.oidc.plainHTTPHosts`
([`examples/bronzeward.yaml`](../../../examples/bronzeward.yaml)). The clients have no such list.

## Check it

```sh
curl -sI https://bronzeward.example.com/ | grep -i content-security-policy   # the header set
curl -s -o /dev/null -w '%{http_code}\n' https://bronzeward.example.com/livez  # 204
curl -s https://bronzeward.example.com/bronzeward-client.json                 # the file above
```
