package server

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/aig-dev/ChoraMem/retirement"
)

type retirementStore struct {
	calls   int
	failure bool
}

func (s *retirementStore) RetireTenant(ctx context.Context, tenant, ref string) error {
	s.calls++
	if tenant != "tenant" || ref != "cycle" || s.failure {
		return errors.New("sensitive database detail")
	}
	return nil
}
func TestRetirementNeedsDedicatedAuthorityAndMatchingIndexReceipt(t *testing.T) {
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	proof, err := retirement.Sign(priv, "tenant", "cycle", time.Now())
	if err != nil {
		t.Fatal(err)
	}
	s := &retirementStore{}
	var calls int
	fail := true
	retire := func(ctx context.Context, token string, id retirement.Identity) error {
		calls++
		if fail || token != proof || id.TenantRef != "tenant" || id.RetirementRef != "cycle" {
			return errors.New("private service failure")
		}
		return nil
	}
	post := func(h http.Handler, token string, want int) string {
		r := httptest.NewRequest("POST", "/ops/retire-tenant", nil)
		r.Header.Set("Authorization", "Bearer "+token)
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != want || w.Header().Get("Cache-Control") != "no-store" || strings.Contains(w.Body.String(), "private") || strings.Contains(w.Body.String(), "sensitive") || strings.Contains(w.Body.String(), proof) {
			t.Fatalf("unexpected response %d", w.Code)
		}
		return w.Body.String()
	}
	post(NewRetirementHandler(nil, s, retire), proof, 404)
	run := NewRetirementHandler(pub, s, retire)
	post(run, "operator-or-tenant-token", 401)
	if s.calls != 0 || calls != 0 {
		t.Fatal("unverified work")
	}
	s.failure = true
	post(run, proof, 503)
	if calls != 0 {
		t.Fatal("index invoked before local commit")
	}
	s.failure = false
	post(run, proof, 503)
	fail = false
	if got := post(run, proof, 200); !strings.Contains(got, `"index_retired":true`) {
		t.Fatal("missing confirmed projection")
	}
	if got := post(NewRetirementHandler(pub, s, nil), proof, 200); !strings.Contains(got, `"index_retired":false`) {
		t.Fatal("absent projection reported retired")
	}
	if s.calls != 4 || calls != 2 {
		t.Fatal("wrong number of requests")
	}
}
