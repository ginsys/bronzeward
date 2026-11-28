package api

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"time"

	"github.com/ginsys/bronzeward/internal/auth"
)

// storedResult is what an idempotency record keeps and a repeat answers, where it differs from the
// committing request's own answer (result.stored).
type storedResult struct {
	status int
	body   any
}

// tokenRenewals is POST /identity/token-renewals (persistence-api.md §10.3.1, choice §17.54): an
// automation replaces its own token. Any automation role may call it, a human never: the route
// renews the caller's own service identity, so there is nothing for a person to renew.
func tokenRenewals() *route {
	return &route{method: http.MethodPost, pattern: "/identity/token-renewals", roles: []auth.Role{auth.Viewer, auth.Author, auth.Publisher},
		serviceOnly: true, action: "token.renew", input: func() input { return &noBody{} }, effect: renewToken}
}

// tokenRenewalBody is the 201 body, the only place the new token's secret is ever shown.
type tokenRenewalBody struct {
	Identity    string            `json:"identity"`
	TokenID     string            `json:"tokenId"`
	Token       string            `json:"token"`
	Roles       []auth.Role       `json:"roles"`
	Permissions []auth.Permission `json:"permissions"`
	ExpiresAt   time.Time         `json:"expiresAt"`
	Replaces    string            `json:"replaces"`
	Act         string            `json:"act"`
	Epoch       string            `json:"epoch"`
}

// renewTokenRepeat is what a repeat of a renewal answers: the secret was shown once, to the request
// that committed it.
const renewTokenRepeat = "renewed; shown once"

// renewToken is the renewal's transaction body (§5 T5d), after the key lock and the installation
// state FOR SHARE: auth.Store.Renew locks the principal row, reads the caller's own token under it
// and replaces it. The act is the service identity's own, naming the identity, the new token and the
// replaced one. The idempotency record keeps the 409 a repeat answers, never the token.
func renewToken(ctx context.Context, a *API, tx *sql.Tx, q *request) (result, error) {
	is, err := a.tokens.Renew(ctx, tx, q.principal)
	switch {
	case errors.Is(err, auth.ErrIdentityRevoked):
		return result{}, refuse(http.StatusForbidden, "identity-revoked", "")
	case errors.Is(err, auth.ErrUnauthenticated):
		return result{}, refuse(http.StatusUnauthorized, "unauthenticated", "")
	case err != nil:
		return result{}, err
	}
	b := &tokenRenewalBody{Identity: is.Identity, TokenID: is.TokenID, Token: is.Token, Roles: is.Roles, Permissions: is.Permissions,
		ExpiresAt: is.Expires.UTC(), Replaces: q.principal.TokenID, Act: q.actID, Epoch: q.epoch}
	if b.Permissions == nil {
		b.Permissions = []auth.Permission{}
	}
	return result{status: http.StatusCreated, body: b, subjects: append([]string{is.Identity, is.TokenID}, is.Replaced...),
		stored: &storedResult{status: http.StatusConflict, body: problemDoc(q.id, refuse(http.StatusConflict, "conflict", renewTokenRepeat))}}, nil
}
