Added

- The setting `health.listen` starts a listener for probes: `/livez`, and `/readyz`, which answers 503 while the database does not serve this binary and, with pod sign-in, until each identity has signed in once. The Kubernetes ResourceSet sets it to `:8082`. A listener that fails stops the server as a signal does, and `serve` exits with an error. Refs ginsys/bronzeward#1597.
