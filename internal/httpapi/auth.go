package httpapi

import (
	"errors"
	"net/http"
	"strings"

	"github.com/csjony/go-ledger/internal/ledger"
)

// need wraps a handler so it only runs for a request with an API key that has the scope.
// Every route in New says which one it needs; the public demo has no keys.
func (a *API) need(scope string, h http.HandlerFunc) http.HandlerFunc {
	if a.opts.NoAuth {
		return h
	}
	return func(w http.ResponseWriter, r *http.Request) {
		key, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		if !ok || key == "" {
			w.Header().Set("WWW-Authenticate", "Bearer")
			writeError(w, http.StatusUnauthorized, "send an API key: Authorization: Bearer ledger_…")
			return
		}
		k, err := a.ledger.Authenticate(r.Context(), key)
		if errors.Is(err, ledger.ErrBadKey) {
			w.Header().Set("WWW-Authenticate", `Bearer error="invalid_token"`)
			writeError(w, http.StatusUnauthorized, err.Error())
			return
		}
		if err != nil {
			a.fail(w, r, err)
			return
		}
		if rec, ok := w.(*statusRecorder); ok {
			rec.key = k.Prefix // for the log line: who did it, without the key
		}
		if !k.Allows(scope) {
			w.Header().Set("WWW-Authenticate", `Bearer error="insufficient_scope", scope="`+scope+`"`)
			writeError(w, http.StatusForbidden, "this key doesn't have the "+scope+" scope")
			return
		}
		h(w, r)
	}
}
