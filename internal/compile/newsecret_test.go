package compile

import (
	"fmt"
	"strings"
	"testing"
)

// Fields that contract v1.14 does not have and that the pinned library marks secret: each is taken
// out of the text at save, and a v1.14 cluster refuses the document that holds it, naming no value
// (compilation.md §10.2).
func TestCompileRefusesANewerSecretField(t *testing.T) {
	const value = "qzx-newer-field-9d21"
	for name, document := range map[string]string{
		"a BGP neighbor's password": "apiVersion: v1alpha1\nkind: BGPInstanceConfig\nname: tor\nlocalASN: 65001\n" +
			"neighbors:\n  - address: 192.0.2.1\n    peerASN: 65000\n    authPassword: " + value + "\n",
		"an authorizer's kubeconfig": "apiVersion: v1alpha1\nkind: KubeAuthorizerConfig\nname: hook\ntype: Webhook\n" +
			"webhook:\n  timeout: 3s\nkubeconfig: |\n  apiVersion: v1\n  kind: Config\n  current-context: c\n" +
			"  clusters: [{name: h, cluster: {server: 'https://192.0.2.1'}}]\n  users: [{name: u, user: {token: " + value + "}}]\n" +
			"  contexts: [{name: c, context: {cluster: h, user: u}}]\n",
		// The library's validation quotes this name, a part of the secret: the contract check answers
		// first, so its sentence is never shown.
		"a kubeconfig the library's validation quotes": "apiVersion: v1alpha1\nkind: KubeAuthorizerConfig\nname: hook\ntype: Webhook\n" +
			"webhook:\n  timeout: 3s\nkubeconfig: |\n  apiVersion: v1\n  kind: Config\n  current-context: " + value + "\n" +
			"  clusters: [{name: h, cluster: {server: 'https://192.0.2.1'}}]\n  users: [{name: u, user: {token: t}}]\n" +
			"  contexts: [{name: c, context: {cluster: h, user: u}}]\n",
		"a credential provider's file": "apiVersion: v1alpha1\nkind: KubeCredentialProviderConfig\n" +
			"configuration: {apiVersion: kubelet.config.k8s.io/v1, kind: CredentialProviderConfig, providers: []}\n" +
			"configFiles:\n  - name: token\n    content: " + value + "\n",
	} {
		t.Run(name, func(t *testing.T) {
			in := layers(t, document)
			stored := in.Fragments[0]
			if strings.Contains(string(stored.Text.Documents()), value) || len(stored.Text.Declarations().References) != 1 || len(stored.Values) != 1 {
				t.Fatalf("the value was not taken out at save:\n%s", stored.Text.Documents())
			}
			e := refusal(t, in, RuleDecode, value)
			if text := fmt.Sprintf("%v %+v %s", e, e, e.Message); strings.Contains(text, value) {
				t.Errorf("the refusal holds the value: %s", text)
			}
		})
	}
}
