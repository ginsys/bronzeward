//go:build resourceset

package resourceset_test

import (
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func refused(t *testing.T, values map[string]any, want string) {
	t.Helper()
	file, err := filled()
	if err != nil {
		t.Fatal(err)
	}
	_, err = render(t, file, "bronzeward", values)
	switch {
	case err == nil:
		t.Errorf("rendered; want a refusal holding %q", want)
	case !strings.Contains(err.Error(), want):
		t.Errorf("want %q in:\n%v", want, err)
	}
}

func TestRefused(t *testing.T) {
	type refusal struct {
		set  map[string]any
		want string
	}
	cases := []refusal{
		// Unknown parameters, at each level.
		{map[string]any{"replica": 2}, "unknown parameter replica"},
		{map[string]any{"database.hosts": "x"}, "unknown parameter database.hosts"},
		{map[string]any{"secretStore.seal.kind": "x"}, "unknown parameter secretStore.seal.kind"},
		{map[string]any{"execution.planDefaults.expires": "1h"}, "unknown parameter execution.planDefaults.expires"},
		{map[string]any{"roles.owner": []any{}}, "unknown parameter roles.owner"},
		{map[string]any{"roles.viewer": []any{map[string]any{"group": "g", "cluster": true}}}, "roles.viewer: unknown key cluster"},
		{map[string]any{"roles.viewer": []any{map[string]any{"group": "a\nb", "installation": true}}}, "roles.viewer: want names without line breaks"},
		{map[string]any{"deniedSubjects": []any{map[string]any{"subject": "1"}}}, "deniedSubjects: unknown key subject"},
		{map[string]any{"resources.server": map[string]any{"request": map[string]any{}}}, "resources.server: unknown key request"},
		{map[string]any{"database": "x", "database.host": nil, "database.passwordSecret": nil}, "database: want a map"},

		// Values the design does not support.
		{map[string]any{"database.type": "sqlite"}, "database.type sqlite: deferred until dispatch safety is evidenced"},
		{map[string]any{"database.type": "mysql"}, "database.type mysql: not supported"},
		{map[string]any{"database.type": "mariadb"}, "database.type mariadb: not supported"},
		{map[string]any{"database.type": "oracle"}, "database.type: want one of postgresql"},
		{map[string]any{"database.sslMode": "prefer"}, "database.sslMode: want one of disable, require, verify-ca, verify-full"},
		{map[string]any{"database.provisioning": "managed"}, "database.provisioning: want one of external, in-cluster"},
		{map[string]any{"secretStore.type": "vault"}, "secretStore.type: want one of openbao"},
		{map[string]any{"secretStore.provisioning": "managed"}, "secretStore.provisioning: want one of"},
		{map[string]any{"secretStore.setup": "auto"}, "secretStore.setup: want one of manual, job"},
		{map[string]any{"secretStore.setup": "job", "secretStore.rootTokenSecret": "t"}, "secretStore.setup job: only with secretStore.provisioning in-cluster"},
		{map[string]any{"exposure.type": "nodeport"}, "exposure.type: want one of none, httproute, ingress"},
		{map[string]any{"secretStore.seal.type": "gpg"}, "secretStore.seal.type: want one of shamir, static, transit"},

		// Types.
		{map[string]any{"oidc.audience": 123456789012345678}, "oidc.audience: want a string"},
		{map[string]any{"oidc.issuer": true}, "oidc.issuer: want a string"},
		{map[string]any{"oidc.cliClientId": 7}, "oidc.cliClientId: want a string"},
		{map[string]any{"oidc.webClientId": 7}, "oidc.webClientId: want a string"},
		{map[string]any{"secretStore.signer": "false"}, "secretStore.signer: want true or false"},
		{map[string]any{"replicas": "2"}, "replicas: want a whole number"},
		{map[string]any{"replicas": 1.5}, "replicas: want a whole number"},
		{map[string]any{"replicas": 0}, "replicas: want at least 1"},
		{map[string]any{"database.port": 70000}, "database.port: want 1 to 65535"},
		{map[string]any{"roles.admin": "bw-recovery"}, "roles.admin: want a list"},
		{merge(ingress, map[string]any{"exposure.annotations": map[string]any{"a": 1}}), "exposure.annotations: want strings"},

		// URLs, host names, names.
		{map[string]any{"oidc.issuer": "http://idp.example.com"}, "oidc.issuer: want an https URL"},
		{map[string]any{"oidc.issuer": "https://user:pw@idp.example.com"}, "oidc.issuer: want an https URL"},
		{map[string]any{"oidc.issuer": "https://idp.example.com?x=1"}, "oidc.issuer: want an https URL"},
		{map[string]any{"secretStore.address": "https://token@openbao:8200"}, "secretStore.address: want an http or https URL"},
		{map[string]any{"source.url": "https://example.com/x"}, "source.url: want an oci URL"},
		{map[string]any{"oidc.providerOrigins": "https://a.example.com/path"}, "oidc.providerOrigins: want https origins"},
		{map[string]any{"oidc.providerOrigins": "https://a.example.com  https://b.example.com"}, "oidc.providerOrigins: want https origins"},
		{map[string]any{"oidc.providerOrigins": "https://a.example.com\"\n}"}, "oidc.providerOrigins: want https origins"},
		{map[string]any{"hostname": "Bronzeward.example.com"}, "hostname: want a host name"},
		{map[string]any{"hostname": "a b"}, "hostname: want a host name"},
		{map[string]any{"database.host": "user@postgres"}, "database.host: want a host name"},
		{map[string]any{"database.host": "postgres:5432"}, "database.host: want a host name"},
		{map[string]any{"database.name": "a/b"}, "database.name: want letters"},
		{map[string]any{"database.user": ""}, "database.user: want letters"},
		{map[string]any{"database.passwordSecret": "My_Secret"}, "database.passwordSecret: want a Kubernetes object name"},
		{map[string]any{"images.server": "a b"}, "images.server: want an image reference"},
		{map[string]any{"secretStore.plainHTTPHosts": []any{"a/b"}}, "secretStore.plainHTTPHosts: want host names"},
		{map[string]any{"secretStore.plainHTTPHosts": []any{"openbao.vault."}}, "secretStore.plainHTTPHosts: want host names"},
		{map[string]any{"secretStore.keys.baseline": "a/b"}, "secretStore.keys.baseline: want a Transit key name"},
		{map[string]any{"secretStore.keys.baseline": "bw-digest"}, "secretStore.keys: the four names must differ"},
		{map[string]any{"secretStore.auth.audience": "@/etc/passwd"}, "secretStore.auth.audience: want"},
		{map[string]any{"secretStore.auth.audience": "-"}, "secretStore.auth.audience: want"},
		{map[string]any{"execution.maxTransportDeadline": "1.5h"}, "execution.maxTransportDeadline: want whole hours, minutes and seconds"},
		{map[string]any{"execution.maxTransportDeadline": "0s"}, "execution.maxTransportDeadline: want whole hours, minutes and seconds"},
		{map[string]any{"execution.maxTransportDeadline": "500ms"}, "execution.maxTransportDeadline: want whole hours, minutes and seconds"},
		{map[string]any{"execution.maxTransportDeadline": "00h00m00s"}, "execution.maxTransportDeadline: want whole hours, minutes and seconds"},

		// Half a pair, or a parameter the other choice owns.
		{merge(inClusterDB, map[string]any{"database.backup.objectStore": "s"}), "database.backup: give both objectStore and schedule, or neither"},
		{merge(inClusterDB, map[string]any{"database.backup.schedule": "0 0 2 * * *"}), "database.backup: give both objectStore and schedule, or neither"},
		{map[string]any{"database.backup.objectStore": "s", "database.backup.schedule": "0 0 2 * * *"}, "database.backup: only with database.provisioning in-cluster"},
	}
	// A value of a choice not made would do nothing.
	unused := func(with map[string]any, name string, value any, want string) {
		cases = append(cases, refusal{merge(with, map[string]any{name: value}), name + ": " + want})
	}
	for _, name := range []string{"database.host", "database.port", "database.name", "database.user", "database.passwordSecret"} {
		var value any = "x"
		if name == "database.port" {
			value = 5432
		}
		unused(inClusterDB, name, value, "not with database.provisioning in-cluster")
	}
	unused(nil, "database.instances", 2, "only with database.provisioning in-cluster")
	unused(nil, "database.storage.size", "20Gi", "only with database.provisioning in-cluster")
	unused(nil, "database.storage.class", "fast", "only with database.provisioning in-cluster")
	unused(nil, "images.postgres", "x", "only with database.provisioning in-cluster")
	unused(inClusterStore, "secretStore.address", "https://openbao:8200", "not with secretStore.provisioning in-cluster")
	unused(inClusterStore, "secretStore.plainHTTPHosts", []any{"openbao"}, "only with secretStore.provisioning external")
	unused(nil, "secretStore.tlsSecret", "x", "only with secretStore.provisioning in-cluster")
	unused(nil, "secretStore.storage.size", "20Gi", "only with secretStore.provisioning in-cluster")
	unused(nil, "secretStore.storage.class", "fast", "only with secretStore.provisioning in-cluster")
	unused(nil, "secretStore.seal.type", "static", "only with secretStore.provisioning in-cluster")
	unused(nil, "images.openbao", "x", "only with secretStore.provisioning in-cluster")
	unused(inClusterStore, "secretStore.seal.keySecret", "x", "only with secretStore.seal.type static")
	unused(nil, "secretStore.rootTokenSecret", "x", "only with secretStore.provisioning in-cluster")
	static := merge(inClusterStore, map[string]any{"secretStore.seal.type": "static", "secretStore.seal.keySecret": "k"})
	for _, p := range []struct {
		name  string
		value any
	}{
		{"secretStore.seal.settings", map[string]any{"address": "https://openbao.example.com"}},
		{"secretStore.seal.credentialsSecret", "c"},
		{"secretStore.seal.caSecret", "c"},
	} {
		unused(nil, p.name, p.value, "only with secretStore.provisioning in-cluster")
		unused(inClusterStore, p.name, p.value, "only with secretStore.seal.type transit")
		unused(static, p.name, p.value, "only with secretStore.seal.type transit")
	}
	unused(transit, "secretStore.seal.keySecret", "x", "only with secretStore.seal.type static")

	// Only the five settings, each a string that cannot end the string it is written into.
	setting := func(name string, value any) map[string]any {
		return merge(transit, map[string]any{"secretStore.seal.settings": merge(transitSettings, map[string]any{name: value})})
	}
	for _, name := range []string{"token", "tls_client_key"} {
		cases = append(cases, refusal{setting(name, "x"), "secretStore.seal.settings." + name + ": a credential, never a setting"})
	}
	for _, name := range []string{"tls_client_cert", "tls_skip_verify", "disable_renewal", "tls_ca_cert", "tls_ca_path", "disabled", "purpose", "key_id_prefix", "pin"} {
		cases = append(cases, refusal{setting(name, "x"), "secretStore.seal.settings." + name + ": not supported"})
	}
	for _, name := range []string{"address", "key_name", "mount_path", "namespace", "tls_server_name"} {
		for _, hostile := range []string{`a"b`, `a\b`, `a${b}`, "a\nb", "a b", `a#b`} {
			value := hostile
			if name == "address" {
				value = "https://" + hostile
			}
			cases = append(cases, refusal{setting(name, value), "secretStore.seal.settings." + name + ": want "})
		}
		cases = append(cases, refusal{setting(name, 7), "secretStore.seal.settings." + name + ": want a string"})
	}
	for _, address := range []string{"http://openbao.example.com", "openbao.example.com:8200", "https://openbao.example.com/v1", "https://u@openbao.example.com"} {
		cases = append(cases, refusal{setting("address", address), "secretStore.seal.settings.address: want an https URL"})
	}
	for _, name := range []string{"address", "key_name", "mount_path"} {
		settings := merge(transitSettings)
		delete(settings, name)
		cases = append(cases, refusal{merge(transit, map[string]any{"secretStore.seal.settings": settings}),
			"secretStore.seal.settings." + name + " is required"})
	}
	cases = append(cases,
		refusal{merge(transit, map[string]any{"secretStore.seal.settings": "address"}), "secretStore.seal.settings: want a map"},
		refusal{merge(transit, map[string]any{"secretStore.seal.credentialsSecret": "My_Secret"}), "secretStore.seal.credentialsSecret: want a Kubernetes object name"},
		refusal{merge(transit, map[string]any{"secretStore.seal.caSecret": "My_Secret"}), "secretStore.seal.caSecret: want a Kubernetes object name"},
	)
	for _, name := range []string{"exposure.gateway.name", "exposure.gateway.namespace", "exposure.gateway.sectionName"} {
		unused(ingress, name, "x", "only with exposure.type httproute")
	}
	unused(nil, "internalTLSCAConfigMap", "x", "only with exposure.type httproute")
	unused(ingress, "internalTLSCAConfigMap", "x", "only with exposure.type httproute")
	unused(httpRoute, "exposure.ingressClassName", "x", "only with exposure.type ingress")
	unused(httpRoute, "exposure.annotations", map[string]any{"a": "b"}, "only with exposure.type ingress")
	unused(nil, "exposure.tlsSecret", "x", "only with exposure.type ingress")

	// Types inside lists and maps.
	entry := func(e map[string]any) map[string]any { return map[string]any{"roles.viewer": []any{e}} }
	cases = append(cases,
		refusal{entry(map[string]any{"group": "g", "installation": "true"}), "roles.viewer: installation: want true or false"},
		refusal{entry(map[string]any{"group": 7, "installation": true}), "roles.viewer: group: want a string"},
		refusal{entry(map[string]any{"group": "g", "clusters": "a"}), "roles.viewer: clusters: want a list of names"},
		refusal{entry(map[string]any{"group": "g", "clusters": []any{7}}), "roles.viewer: clusters: want a list of names"},
		refusal{map[string]any{"deniedSubjects": []any{map[string]any{"iss": "x", "sub": 1}}}, "deniedSubjects: sub: want a string"},
		refusal{map[string]any{"resources.server": map[string]any{"requests": "100m"}}, "resources.server.requests: want a map"},
		refusal{map[string]any{"resources.web": map[string]any{"limits": map[string]any{"cpu": true}}}, "resources.web.limits.cpu: want a quantity"},
		refusal{map[string]any{"secretStore.plainHTTPHosts": []any{123}}, "secretStore.plainHTTPHosts: want host names"},

		// Addresses no program accepts.
		refusal{map[string]any{"database.host": "a..b"}, "database.host: want a host name"},
		refusal{map[string]any{"hostname": "a..example.com"}, "hostname: want a host name"},
		refusal{map[string]any{"oidc.issuer": "https://idp..example.com"}, "oidc.issuer: want an https URL"},
		refusal{map[string]any{"secretStore.address": "https://openbao:70000"}, "secretStore.address: want an http or https URL"},
		refusal{map[string]any{"secretStore.address": "https://openbao:8200/v1"}, "secretStore.address: want an http or https URL"},

		refusal{map[string]any{"secretStore.type": "age"}, "secretStore.type age: a local age store is not selected"},
		refusal{map[string]any{"secretStore.type": "sops"}, "secretStore.type sops: import and export only, not a provider"},
	)
	for _, name := range []string{"kustomize.toolkit.fluxcd.io/prune", "fluxcd.controlplane.io/reconcile", "reconcile.fluxcd.io/requestedAt"} {
		cases = append(cases, refusal{merge(ingress, map[string]any{"exposure.annotations": map[string]any{name: "disabled"}}),
			"exposure.annotations: " + name + " is Flux's"})
	}

	// Each value that goes into another language, with each character that could end it there.
	restricted := []string{
		"secretStore.keys.artifact", "secretStore.auth.mount", "secretStore.auth.audience", "secretStore.namespace",
		"database.host", "database.name", "database.user", "oidc.issuer", "oidc.providerOrigins", "secretStore.address",
		"source.url", "hostname", "internalTLSSecret", "caBundleSecret",
	}
	for _, name := range restricted {
		for _, hostile := range []string{`a"b`, `a'b`, `a$(id)b`, "a\nb", `a: b`, `a#b`} {
			value := hostile
			switch name {
			case "oidc.issuer", "oidc.providerOrigins", "secretStore.address":
				value = "https://" + hostile
			case "source.url":
				value = "oci://" + hostile
			}
			cases = append(cases, refusal{map[string]any{name: value}, name + ": "})
		}
	}
	for _, seal := range []string{"awskms", "azurekeyvault", "gcpckms", "alicloudkms", "ocikms", "ovhcloud", "tcloudpublic", "kmip", "pkcs11"} {
		cases = append(cases, refusal{merge(inClusterStore, map[string]any{"secretStore.seal.type": seal}),
			"secretStore.seal.type " + seal + ": planned (ginsys/bronzeward#1613)"})
	}
	for _, c := range cases {
		t.Run(c.want, func(t *testing.T) { refused(t, nest(params(c.set)), c.want) })
	}

	// Each required value, in the branch that needs it.
	required := []struct {
		name string
		with map[string]any
	}{
		{"hostname", nil}, {"internalTLSSecret", nil}, {"oidc.issuer", nil}, {"oidc.audience", nil},
		{"oidc.cliClientId", nil}, {"oidc.webClientId", nil},
		{"database.host", nil}, {"database.passwordSecret", nil}, {"secretStore.address", nil},
		{"secretStore.tlsSecret", inClusterStore},
		{"secretStore.seal.keySecret", merge(inClusterStore, map[string]any{"secretStore.seal.type": "static"})},
		{"secretStore.seal.credentialsSecret", transit},
		{"secretStore.rootTokenSecret", merge(inClusterStore, map[string]any{"secretStore.setup": "job"})},
		{"internalTLSCAConfigMap", httpRoute},
		{"exposure.gateway.name", httpRoute}, {"exposure.gateway.namespace", httpRoute}, {"exposure.gateway.sectionName", httpRoute},
		{"exposure.tlsSecret", ingress},
	}
	for _, c := range required {
		t.Run("without "+c.name, func(t *testing.T) {
			p := params(c.with)
			delete(p, c.name)
			refused(t, nest(p), c.name+" is required")
		})
	}
	t.Run("without roles", func(t *testing.T) {
		refused(t, nest(params(nil, "roles.viewer", "roles.admin")), "roles is required")
	})
	t.Run("a dot written into a name", func(t *testing.T) {
		values := nest(params(nil))
		values["database.sslMode"] = "disable"
		refused(t, values, "database.sslMode: a dot is a level, write it nested")
	})
	// A null at the top level never reaches the template: operator 0.65.0 fails on it by itself.
	t.Run("a parameter with no value", func(t *testing.T) {
		values := nest(params(nil))
		values["database"].(map[string]any)["port"] = nil
		refused(t, values, "database.port: no value")
	})
}

// The committed file is the template: it renders nothing until the release script fills it.
func TestUnfilled(t *testing.T) {
	_, err := render(t, repo("deploy", "kubernetes", "install", "resourceset.yaml"), "bronzeward", nest(minimal()))
	if err == nil || !strings.Contains(err.Error(), "fill-resourceset.py") {
		t.Errorf("want a refusal naming fill-resourceset.py, got %v", err)
	}
}

func TestFillRefuses(t *testing.T) {
	good := map[string]string{"--tag": release, "--server-image": serverImage, "--web-image": webImage}
	for flag, value := range map[string]string{"--tag": "latest", "--server-image": "ghcr.io/ginsys/bronzeward:latest", "--web-image": "x\"y@sha256:00"} {
		out := filepath.Join(t.TempDir(), "out.yaml")
		args := []string{"-I", repo("scripts", "release", "fill-resourceset.py"), "--output", out}
		for f, v := range good {
			if f == flag {
				v = value
			}
			args = append(args, f, v)
		}
		b, err := exec.Command("python3", args...).CombinedOutput()
		if err == nil || !strings.Contains(string(b), "fill-resourceset: ") {
			t.Errorf("%s %q: %v %s", flag, value, err, b)
		}
	}
}
