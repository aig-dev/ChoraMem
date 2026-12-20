package server

import (
	"context"
	"crypto/ed25519"
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"github.com/aig-dev/ChoraMem/retirement"
)

// This is an operator capability separate from the public lifecycle APIs.
// All input comes from the same signed proof. The identical proof reaches the
// projection only after the local transaction has committed.
type TenantRetirer interface {
	RetireTenant(context.Context, string, string) error
}
type RetireProjection func(context.Context, string, retirement.Identity) error

func NewRetirementHandler(pub ed25519.PublicKey, store TenantRetirer, project RetireProjection) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		if len(pub) == 0 || store == nil {
			http.NotFound(w, r)
			return
		}
		if r.Method != http.MethodPost || r.ContentLength != 0 || r.URL.RawQuery != "" || len(r.Header.Values("Authorization")) != 1 {
			http.Error(w, "expected one retirement proof", http.StatusBadRequest)
			return
		}
		proof, bearer := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		id, err := retirement.Verify(pub, proof)
		if !bearer || err != nil {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 25*time.Second)
		defer cancel()
		if err := store.RetireTenant(ctx, id.TenantRef, id.RetirementRef); err != nil {
			http.Error(w, "retirement unavailable", http.StatusServiceUnavailable)
			return
		}
		if project != nil {
			if err := project(ctx, proof, id); err != nil {
				http.Error(w, "projection pending", http.StatusServiceUnavailable)
				return
			}
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(retirement.Receipt{Identity: id, IndexRetired: project != nil})
	})
}
