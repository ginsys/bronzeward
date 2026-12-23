Added
- A release builds two container images, `bronzeward` (the server) and `bronzeward-web` (Caddy and
  the web interface, which serves a renewed certificate without a restart), for linux/amd64 and
  linux/arm64, and lists them by digest in `images.txt`. Fixes ginsys/bronzeward#1609.
