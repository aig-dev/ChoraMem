package processing

import (
	"context"
	"encoding/json"
	"errors"
	contract "github.com/aig-dev/ChoraMem/processing"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

type attemptCheck interface {
	CheckAttempt(context.Context, string, contract.Purpose, *contract.Snapshot, string) error
}
type attemptQualify interface {
	QualifyAttempt(context.Context, contract.Purpose, contract.Snapshot, string) error
}
type attemptAuthority struct {
	Qualifier
	check func(context.Context, contract.Purpose, contract.Snapshot, string) error
}

func (q attemptAuthority) QualifyAttempt(ctx context.Context, p contract.Purpose, s contract.Snapshot, o string) error {
	return q.check(ctx, p, s, o)
}
func attemptService(t *testing.T, s *Service) attemptCheck {
	t.Helper()
	c, ok := any(s).(attemptCheck)
	if !ok {
		t.Fatal("Core has no receiver-bound attempt boundary")
	}
	return c
}

func TestAttemptRetainsReceiverAndOriginalGeneration(t *testing.T) {
	store := &controlFixture{state: contract.State{Control: contract.Control{ControllerRef: "owner", Generation: 1, Enabled: true}, AppliedGeneration: 1}}
	calls := 0
	q := attemptAuthority{Qualifier: QualifierFunc(allow), check: func(ctx context.Context, p contract.Purpose, s contract.Snapshot, o string) error {
		calls++
		if p != contract.PurposeIndexUpsert || o != "https://model.example" || s.RequesterRef != "owner" || s.Grants[0].Generation != 1 {
			t.Fatal("lost original attempt metadata")
		}
		if calls == 2 {
			_, err := store.StageProcessingControl(ctx, contract.Control{ControllerRef: "owner", Generation: 2, Enabled: false})
			return err
		}
		return nil
	}}
	c := attemptService(t, NewService(store, nil, q))
	if err := c.CheckAttempt(context.Background(), "owner", contract.PurposeIndexUpsert, fixtureSnapshot(), "https://model.example"); err != nil {
		t.Fatal(err)
	}
	if err := c.CheckAttempt(context.Background(), "owner", contract.PurposeIndexUpsert, fixtureSnapshot(), "https://model.example"); !errors.Is(err, contract.ErrDenied) {
		t.Fatalf("late withdrawal: %v", err)
	}
	if calls != 2 {
		t.Fatalf("cached qualification: %d", calls)
	}
}

func TestAttemptCannotFallBackToSourceOnlyQualification(t *testing.T) {
	store := &controlFixture{state: contract.State{Control: contract.Control{ControllerRef: "owner", Generation: 1, Enabled: true}, AppliedGeneration: 1}}
	c := attemptService(t, NewService(store, nil, QualifierFunc(allow)))
	if err := c.CheckAttempt(context.Background(), "owner", contract.PurposeConsolidation, fixtureSnapshot(), "https://model.example"); !errors.Is(err, contract.ErrUnavailable) {
		t.Fatalf("old qualifier allowed attempt: %v", err)
	}
	if err := c.CheckAttempt(context.Background(), "owner", contract.PurposeConsolidation, nil, "https://model.example"); !errors.Is(err, contract.ErrDenied) {
		t.Fatalf("enrolled caller escaped through nil: %v", err)
	}
	independent := attemptService(t, NewService(&controlFixture{}, nil, nil))
	if err := independent.CheckAttempt(context.Background(), "independent", contract.PurposeConsolidation, nil, "http://model.internal:8080"); err != nil {
		t.Fatalf("independent deployment: %v", err)
	}
}

func TestAttemptRejectsNoncanonicalOriginsAndNonModelPurpose(t *testing.T) {
	calls := 0
	q := attemptAuthority{Qualifier: QualifierFunc(allow), check: func(context.Context, contract.Purpose, contract.Snapshot, string) error { calls++; return nil }}
	store := &controlFixture{state: contract.State{Control: contract.Control{ControllerRef: "owner", Generation: 1, Enabled: true}, AppliedGeneration: 1}}
	c := attemptService(t, NewService(store, nil, q))
	for _, origin := range []string{"", "https://model.example/", "https://user:secret@model.example", "https://model.example?q=secret", "https://model.example#secret", "https://MODEL.example", "https://model.example:443", "https://model.example:0044", "https://model.example:0", "https://model.example:65536", "file:///model", "https://model.example?", "https://model.example#", "https://mödél.example", "http://[fe80::1%25zone]:80"} {
		if err := c.CheckAttempt(context.Background(), "owner", contract.PurposeConsolidation, fixtureSnapshot(), origin); !errors.Is(err, contract.ErrInvalidSnapshot) {
			t.Errorf("invalid origin accepted: %q %v", origin, err)
		}
	}
	for _, purpose := range []contract.Purpose{contract.PurposeSelection, contract.PurposeSourceAdmission, "unknown"} {
		if err := c.CheckAttempt(context.Background(), "owner", purpose, fixtureSnapshot(), "https://model.example"); !errors.Is(err, contract.ErrInvalidSnapshot) {
			t.Errorf("non-model purpose: %s %v", purpose, err)
		}
	}
	if err := c.CheckAttempt(context.Background(), "other", contract.PurposeIndexSearch, fixtureSnapshot(), "https://model.example"); !errors.Is(err, contract.ErrInvalidSnapshot) {
		t.Fatalf("requester changed: %v", err)
	}
	if calls != 0 {
		t.Fatalf("invalid metadata reached authority: %d", calls)
	}
	for _, origin := range []string{"https://model.example", "https://model.example:8443", "http://127.0.0.1:1234", "http://[::1]:1234"} {
		if err := c.CheckAttempt(context.Background(), "owner", contract.PurposeIndexSearch, fixtureSnapshot(), origin); err != nil {
			t.Fatalf("valid origin: %q %v", origin, err)
		}
	}
}

func TestHTTPAttemptRequiresVersionedReceiverDecision(t *testing.T) {
	calls := 0
	response := `{"protocol":"memory-processing-attempt.v1","allowed":true}`
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		var body map[string]json.RawMessage
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
		}
		if len(body) != 4 || string(body["protocol"]) != `"memory-processing-attempt.v1"` || string(body["origin"]) != `"https://model.example"` || string(body["purpose"]) != `"memory.consolidation"` || !strings.Contains(string(body["processing"]), `"requester_ref"`) {
			t.Errorf("not receiver-bound metadata: %s", body)
		}
		if r.Header.Get("Authorization") != "Bearer isolated-token" {
			t.Error("lost dedicated credential")
		}
		_, _ = w.Write([]byte(response))
	}))
	defer server.Close()
	base, err := NewHTTPQualifier(server.URL, "isolated-token", time.Second)
	if err != nil {
		t.Fatal(err)
	}
	q, ok := any(base).(attemptQualify)
	if !ok {
		t.Fatal("HTTP authority has no receiver-bound protocol")
	}
	if err := q.QualifyAttempt(context.Background(), contract.PurposeConsolidation, *fixtureSnapshot(), "https://model.example"); err != nil {
		t.Fatal(err)
	}
	response = `{"protocol":"memory-processing-authority.v1","allowed":true}`
	if err := q.QualifyAttempt(context.Background(), contract.PurposeConsolidation, *fixtureSnapshot(), "https://model.example"); !errors.Is(err, contract.ErrUnavailable) {
		t.Fatalf("source-only decision reused: %v", err)
	}
	response = `{"protocol":"memory-processing-attempt.v1","allowed":false}`
	if err := q.QualifyAttempt(context.Background(), contract.PurposeConsolidation, *fixtureSnapshot(), "https://model.example"); !errors.Is(err, contract.ErrDenied) {
		t.Fatalf("denial lost: %v", err)
	}
	if calls != 3 {
		t.Fatalf("cache/retry: %d", calls)
	}
}

func TestHTTPAuthorityRejectsAmbiguousDecisionFields(t *testing.T) {
	for _, protocol := range []string{AuthorityProtocol, AttemptAuthorityProtocol} {
		for _, body := range []string{
			`{"protocol":"` + protocol + `","allowed":false,"allowed":true}`,
			`{"protocol":"old","protocol":"` + protocol + `","allowed":true}`,
			`{"Protocol":"` + protocol + `","allowed":true}`,
			`{"protocol":"` + protocol + `","Allowed":true}`,
		} {
			t.Run(protocol+body, func(t *testing.T) {
				server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte(body)) }))
				defer server.Close()
				q, err := NewHTTPQualifier(server.URL, "test-token", time.Second)
				if err != nil {
					t.Fatal(err)
				}
				if protocol == AuthorityProtocol {
					err = q.Qualify(context.Background(), contract.PurposeConsolidation, *fixtureSnapshot())
				} else {
					err = q.QualifyAttempt(context.Background(), contract.PurposeConsolidation, *fixtureSnapshot(), "https://model.example")
				}
				if !errors.Is(err, contract.ErrUnavailable) {
					t.Fatalf("ambiguous decision allowed: %v", err)
				}
			})
		}
	}
}
