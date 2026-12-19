package api

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"time"

	"github.com/ginsys/bronzeward/internal/provider"
	"github.com/ginsys/bronzeward/internal/talos/signer"
)

// kubeconfigHandoutAction is the act a handed-out kubeconfig records.
const kubeconfigHandoutAction = "cluster.kubeconfig-handout"

// kubeconfigHandout is POST /clusters/{id}/kubeconfigs (persistence-api.md §3.4): an admin
// kubeconfig of the cluster, signed from the Kubernetes CA in the secrets set its latest first-key
// act names, shown once to the person who asked, through the same steps as the talosconfig.
func kubeconfigHandout() effectRoute {
	return effectRoute{action: kubeconfigHandoutAction, input: func() input { return &handoutInput{} },
		prepare: func(ctx context.Context, a *API, q *request) error {
			return prepareHandout(ctx, a, q, kubeconfigCA)
		}, effect: recordHandout}
}

// kubeconfigBody is a handout's 201 body, the only place its private key is ever shown. The file is
// behind a pointer: no verb renders it, encoding/json writes it.
type kubeconfigBody struct {
	Act        string    `json:"act"`
	Cluster    string    `json:"cluster"`
	Context    string    `json:"context"`
	Epoch      string    `json:"epoch"`
	Kubeconfig *string   `json:"kubeconfig"`
	NotAfter   time.Time `json:"notAfter"`
	Serial     string    `json:"serial"`
	Server     string    `json:"server"`
}

// kubeconfigCA reads the Kubernetes CA of the secrets set version the cluster's latest first-key act
// names, never the latest the provider holds. The file's server is the cluster record's endpoint.
func kubeconfigCA(ctx context.Context, a *API, q *request, cluster, name, endpoint string) (handoutCA, string, error) {
	ca := handoutCA{name: "Kubernetes"}
	k, cause, err := a.actKubernetesCA(ctx, cluster)
	if err != nil {
		return ca, cause, err
	}
	if ca.end, err = signer.KubernetesAuthorityNotAfter(k); err != nil {
		return ca, "", err
	}
	user := "bronzeward:" + q.actID // the API server's audit log names it, and GET /acts lists the act
	ca.sign = func(now time.Time, life, max time.Duration) (*signedHandout, error) {
		cert, err := signer.SignKubernetes(k, user, now, life, max)
		if err != nil {
			return nil, err
		}
		b, err := cert.Kubeconfig(name, endpoint)
		if err != nil {
			return nil, err
		}
		file := string(b)
		v := cert.CA()
		return &signedHandout{serial: cert.Serial(), notAfter: cert.NotAfter(), table: "kubeconfig_handout",
			insert: func(ctx context.Context, tx *sql.Tx, act, cluster string, seconds int64) error {
				_, err := tx.ExecContext(ctx, `INSERT INTO kubeconfig_handout (act, cluster, secrets_path, secrets_version, secrets_created_time, serial, not_after, lifetime_seconds)
					VALUES ($1, $2, $3, $4, $5, $6, $7, $8)`,
					act, cluster, v.Path, v.Version, v.CreatedTime.UTC(), cert.Serial(), cert.NotAfter(), seconds)
				return err
			},
			body: func(act, cluster, epoch string) any {
				return &kubeconfigBody{Act: act, Cluster: cluster, Context: name, Epoch: epoch, Kubeconfig: &file,
					NotAfter: cert.NotAfter(), Serial: cert.Serial(), Server: endpoint}
			}}, nil
	}
	return ca, "", nil
}

// actKubernetesCA is cluster's Kubernetes CA at the secrets set version its latest first-key act
// names: path, version and created_time must be the act's. A failure carries a cause as actKey's
// does, and no-kubernetes-ca where the act says the set holds no key: nothing is read then, and no
// older set is tried.
func (a *API) actKubernetesCA(ctx context.Context, cluster string) (provider.KubernetesCA, string, error) {
	var none provider.KubernetesCA
	if a.d.sg == nil {
		return none, "provider-unavailable", errors.New("the process has no signer")
	}
	act, err := latestFirstKey(ctx, a.db, cluster)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return none, "absent", errNoKeyAct
	case err != nil:
		return none, "", err
	case slices.Contains(act.missing, "kubernetes-ca"):
		return none, "no-kubernetes-ca", errors.New("the secrets set holds no kubernetes ca key")
	}
	k, err := a.d.sg.ReadKubernetesCA(ctx, cluster, act.set.Version)
	if err != nil {
		if ctx.Err() != nil {
			return none, "", ctx.Err()
		}
		if errors.Is(err, provider.ErrAbsent) {
			return none, "version-gone", err
		}
		return none, accessCause(err), err
	}
	if got := k.Version(); got.Path != act.set.Path || got.Version != act.set.Version || !actsTime(got.CreatedTime, act.set.CreatedTime) {
		return none, "version-changed", errKeyChanged
	}
	return k, "", nil
}
