# The release's two container images (ginsys/bronzeward#1609). scripts/release/images.sh builds
# them from a context it unpacks from the release archives, with the base images pinned in
# packaging/versions.env. No step runs on the target platform, so no emulation is needed.
ARG SERVER_BASE_IMAGE
ARG CADDY_IMAGE

# bronzeward: the server binary. docs/spec/kubernetes-deployment.md §3.
FROM ${SERVER_BASE_IMAGE} AS server
ARG TARGETARCH
COPY --chmod=0755 server/${TARGETARCH}/bronzeward /bronzeward
COPY --chmod=0644 server/${TARGETARCH}/LICENSE server/${TARGETARCH}/THIRD_PARTY_NOTICES.txt /
USER 65532:65532
ENTRYPOINT ["/bronzeward"]

# The pinned Caddy binary carries a file capability (to bind ports below 1024), which stops it
# starting when every capability is dropped. A plain copy leaves it behind.
FROM ${CADDY_IMAGE} AS caddy
FROM --platform=$BUILDPLATFORM ${CADDY_IMAGE} AS caddy-plain
COPY --from=caddy /usr/bin/caddy /tmp/caddy
RUN cp /tmp/caddy /caddy

# Each platform's Caddy binary, from which images.sh writes the web image's notices.
FROM scratch AS caddy-binary
COPY --from=caddy /usr/bin/caddy /caddy

# bronzeward-web: Caddy, the console's files and the pod's configuration.
FROM ${CADDY_IMAGE} AS web
COPY --from=caddy-plain /caddy /usr/bin/caddy
COPY web/dist /srv/bronzeward
COPY --chmod=0644 web/Caddyfile /etc/caddy/Caddyfile
COPY --chmod=0755 web/web-entrypoint.sh /usr/local/bin/web-entrypoint
# The wildcard takes THIRD_PARTY_NOTICES.previous.txt too, where the context has one.
COPY --chmod=0644 web/LICENSE web/THIRD_PARTY_NOTICES*.txt /
USER 65532:65532
EXPOSE 8443
ENTRYPOINT ["/usr/local/bin/web-entrypoint"]
CMD []
