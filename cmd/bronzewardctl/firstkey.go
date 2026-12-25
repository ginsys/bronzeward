package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/ginsys/bronzeward/internal/client"
	"github.com/ginsys/bronzeward/internal/client/apitypes"
	"github.com/ginsys/bronzeward/internal/talos/discover"
)

// maxFirstKey is the most a first key's file may hold: the document limit of the route.
const maxFirstKey = 512 << 10

// clusterFirstKey supplies or replaces a cluster's first key: one POST /clusters/{id}/first-keys, an
// author's act, which an automation token makes with a key right (persistence-api.md §10.3.1;
// operator-experience.md §5.2). The file is read once, with a limit, cut to one
// context where it is a talosconfig, sent once and never printed, logged or copied. The server tries
// the key at --endpoint before it stores anything, and answers with a rule it refused by.
func (e *env) clusterFirstKey(args []string) error {
	var cluster, kind, file, endpoint, talosContext string
	var rf repeatFlags
	if _, err := e.parse("cluster first-key", args, 0, func(fs *flag.FlagSet) {
		fs.StringVar(&cluster, "cluster", "", "")
		fs.StringVar(&kind, "kind", "", "")
		fs.StringVar(&file, "file", "", "")
		fs.StringVar(&endpoint, "endpoint", "", "")
		fs.StringVar(&talosContext, "talos-context", "", "")
		rf.flags(fs)
	}); err != nil {
		return err
	}
	rp, err := rf.repeat(false)
	if err != nil {
		return err
	}
	switch {
	case cluster == "" || file == "" || endpoint == "":
		return usageError{errors.New("cluster first-key needs --cluster, --kind, --file and --endpoint")}
	case !slices.Contains([]string{"talosconfig", "machine-config", "secrets-bundle"}, kind):
		return usageError{errors.New("--kind is talosconfig, machine-config or secrets-bundle")}
	case talosContext != "" && kind != "talosconfig":
		return usageError{errors.New("--talos-context cuts a talosconfig, so it is given with --kind talosconfig only")}
	}
	doc, err := firstKeyDocument("--file", file, kind, talosContext)
	if err != nil {
		return err
	}
	in := apitypes.FirstKeyInput{Document: doc, Endpoint: endpoint, Kind: apitypes.FirstKeyInputKind(kind)}
	return firstKeyRefusal(e.writeForCluster(cluster, rp, func(cluster string) *client.Write { return firstKeyWrite(cluster, in, rp) },
		func(_ *client.Client, r *client.Response) ([]string, error) {
			var x apitypes.FirstKeyBody
			err := json.Unmarshal(r.Body, &x)
			line := sf("Cluster %s: first key (%s) stored as CA key version %d.", x.Cluster, x.Kind, x.CaKeyVersion.Version)
			if x.Replaced {
				line = sf("Cluster %s: first key (%s) stored as CA key version %d, replacing the earlier key.", x.Cluster, x.Kind, x.CaKeyVersion.Version)
			}
			return append([]string{line}, secretsLacked(x.SecretsMissing)...), err
		}))
}

// secretsLacked is the line naming the parts of the Talos secrets set a first key's document did not
// hold (§3.4); none when the set is whole.
func secretsLacked(missing []string) []string {
	if len(missing) == 0 {
		return nil
	}
	return []string{sf("The stored secrets set lacks: %s.", strings.Join(missing, ", "))}
}

// firstKeyWrite is the one write of a first key, for cluster first-key and cluster onboard alike. Once:
// sent once, and the one write whose request in flight takes the Ctrl-C, since it can stall at the node.
func firstKeyWrite(cluster string, in apitypes.FirstKeyInput, rp *client.Repeat) *client.Write {
	body, _ := json.Marshal(in)
	return &client.Write{Method: http.MethodPost, Path: "/clusters/" + url.PathEscape(cluster) + "/first-keys", Body: body,
		Repeat: rp, Once: true, Check: "act list --all"}
}

// firstKeyDocument is the text to send: the file name's content, or for a talosconfig its one context.
// Every error names the flag that gave the file, and quotes nothing of it.
func firstKeyDocument(flagName, file, kind, talosContext string) (string, error) {
	f, err := os.Open(file)
	if err != nil {
		return "", usageError{fmt.Errorf("%s cannot be read: %w", flagName, unwrapPath(err))}
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, maxFirstKey+1))
	switch {
	case err != nil:
		return "", usageError{fmt.Errorf("%s cannot be read", flagName)}
	case len(b) > maxFirstKey:
		return "", usageError{fmt.Errorf("%s holds more than %d KiB, which is more than a first key", flagName, maxFirstKey>>10)}
	case len(b) == 0:
		return "", usageError{fmt.Errorf("%s names a file of 0 bytes", flagName)}
	}
	if kind == "talosconfig" {
		if b, err = discover.OneContext(b, talosContext); errors.Is(err, discover.ErrUnknownContext) {
			return "", usageError{errors.New("--talos-context names a context that the talosconfig does not hold")}
		} else if err != nil {
			return "", usageError{fmt.Errorf("%s is not a talosconfig this client can use", flagName)}
		}
	}
	if len(b) == 0 || !utf8.Valid(b) {
		return "", usageError{fmt.Errorf("%s holds no text that a first key can be", flagName)}
	}
	return string(b), nil
}

// firstKeyRefusal says what the route refused by, naming the rule and nothing the server's Talos read
// gave: the route sends neither the document nor a node's words, and this client prints neither.
func firstKeyRefusal(err error) error {
	var u *client.Unknown
	var p *client.Problem
	if errors.As(err, &u) || !errors.As(err, &p) { // an unknown outcome stays unknown: "nothing was stored" is not known of it
		return err
	}
	rule, _ := p.Doc["rule"].(string)
	switch {
	case p.Code() == "validation-failed" && rule != "":
		return fmt.Errorf("%s: %s answered %d: the first key is refused by the rule %s. Nothing was stored", p.Where, p.Route, p.Status, client.Printable(rule))
	case p.Code() == "talos-access-unavailable":
		// The server does not tell a closed network from a refused key, so the network is one possible cause.
		return fmt.Errorf("%s: %s answered %d: the key could not be tried at that endpoint. Nothing was stored. One possible cause: the Bronzeward server cannot reach that machine on its Talos port (TCP 50000 unless the endpoint names another). A refused key gives the same answer", p.Where, p.Route, p.Status)
	}
	return err
}
