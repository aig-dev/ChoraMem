package processing

import (
	"context"
	"encoding/json"
	"errors"
	processingv1 "github.com/aig-dev/ChoraMem/gen/processing/v1"
	contract "github.com/aig-dev/ChoraMem/processing"
	"google.golang.org/protobuf/encoding/protojson"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestHTTPQualifierFreshStrictDecisionAndMetadataOnly(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "POST" || r.Header.Get("Authorization") != "Bearer isolated-source-authority" {
			t.Error("missing authority auth or POST")
		}
		var body struct {
			Protocol   string          `json:"protocol"`
			Purpose    string          `json:"purpose"`
			Processing json.RawMessage `json:"processing"`
		}
		decoder := json.NewDecoder(r.Body)
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&body); err != nil {
			t.Error(err)
		}
		var snapshot processingv1.Snapshot
		if err := protojson.Unmarshal(body.Processing, &snapshot); err != nil {
			t.Error(err)
		}
		if body.Protocol != "memory-processing-authority.v1" || body.Purpose != "memory.index.search" || snapshot.GetRequesterRef() != "owner" || len(snapshot.GetSources()) != 1 {
			t.Error("wrong authority metadata")
		}
		w.Header().Set("Content-Type", "application/json")
		if calls.Add(1) == 1 {
			_, _ = w.Write([]byte(`{"protocol":"memory-processing-authority.v1","allowed":true}`))
		} else {
			_, _ = w.Write([]byte(`{"protocol":"memory-processing-authority.v1","allowed":false}`))
		}
	}))
	defer server.Close()
	q, err := NewHTTPQualifier(server.URL, "isolated-source-authority", time.Second)
	if err != nil {
		t.Fatal(err)
	}
	snapshot := contract.Snapshot{RequesterRef: "owner", Grants: []contract.Grant{{ControllerRef: "owner", Generation: 1}}, Sources: []contract.Source{{ControllerRef: "owner", SourceRef: "anchor:one"}}}
	if err := q.Qualify(context.Background(), contract.PurposeIndexSearch, snapshot); err != nil {
		t.Fatal(err)
	}
	if err := q.Qualify(context.Background(), contract.PurposeIndexSearch, snapshot); !errors.Is(err, contract.ErrDenied) {
		t.Fatalf("cached or lost rejection: %v", err)
	}
	if calls.Load() != 2 {
		t.Fatalf("calls=%d", calls.Load())
	}
}
func TestHTTPQualifierFailsClosedWithoutRedirectRetryOrSensitiveErrors(t *testing.T) {
	for _, tt := range []struct {
		name, body string
		code       int
		want       error
	}{
		{"missing_allow", `{"protocol":"memory-processing-authority.v1"}`, 200, contract.ErrUnavailable},
		{"missing_protocol", `{"allowed":true}`, 200, contract.ErrUnavailable},
		{"wrong_protocol", `{"protocol":"old","allowed":true}`, 200, contract.ErrUnavailable},
		{"invalid_json", `secret credential source text`, 200, contract.ErrUnavailable},
		{"trailing_data", `{"protocol":"memory-processing-authority.v1","allowed":true}{}`, 200, contract.ErrUnavailable},
		{"oversized", strings.Repeat("x", 5000), 200, contract.ErrUnavailable},
		{"explicit_denial", `private source reason`, 403, contract.ErrDenied},
		{"server_failure", `secret credential source text`, 503, contract.ErrUnavailable},
		{"redirect", ``, 307, contract.ErrUnavailable},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var calls, redirected atomic.Int32
			destination := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { redirected.Add(1); w.WriteHeader(200) }))
			defer destination.Close()
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				calls.Add(1)
				w.Header().Set("Location", destination.URL)
				w.WriteHeader(tt.code)
				_, _ = w.Write([]byte(tt.body))
			}))
			defer server.Close()
			q, err := NewHTTPQualifier(server.URL, "test-token", time.Second)
			if err != nil {
				t.Fatal(err)
			}
			snapshot := contract.Snapshot{RequesterRef: "owner", Grants: []contract.Grant{{ControllerRef: "owner", Generation: 1}}, Sources: []contract.Source{{ControllerRef: "owner", SourceRef: "anchor:one"}}}
			err = q.Qualify(context.Background(), contract.PurposeIndexUpsert, snapshot)
			if !errors.Is(err, tt.want) || strings.Contains(err.Error(), "secret") || calls.Load() != 1 || redirected.Load() != 0 {
				t.Fatalf("err=%v calls=%d redirected=%d", err, calls.Load(), redirected.Load())
			}
		})
	}
}
func TestHTTPQualifierCancellationAndInvalidInputDoNotCallAuthority(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { calls.Add(1) }))
	defer server.Close()
	q, err := NewHTTPQualifier(server.URL, "test-token", time.Second)
	if err != nil {
		t.Fatal(err)
	}
	snapshot := contract.Snapshot{RequesterRef: "owner", Grants: []contract.Grant{{ControllerRef: "owner", Generation: 1}}, Sources: []contract.Source{{ControllerRef: "owner", SourceRef: "anchor:one"}}}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := q.Qualify(ctx, contract.PurposeSelection, snapshot); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancellation: %v", err)
	}
	if err := q.Qualify(context.Background(), "unknown", snapshot); !errors.Is(err, contract.ErrInvalidSnapshot) {
		t.Fatalf("purpose: %v", err)
	}
	if err := q.Qualify(context.Background(), contract.PurposeSelection, contract.Snapshot{}); !errors.Is(err, contract.ErrInvalidSnapshot) {
		t.Fatalf("snapshot: %v", err)
	}
	if calls.Load() != 0 {
		t.Fatal("invalid input or canceled request reached authority")
	}
	for _, endpoint := range []string{"", "file:///tmp/authority", "http://user:secret@example.test/check", "http://example.test/check#fragment"} {
		if _, err := NewHTTPQualifier(endpoint, "token", time.Second); err == nil {
			t.Fatal("invalid endpoint accepted")
		}
	}
}

func TestHTTPQualifierBoundsAnUnresponsiveAuthority(t *testing.T) {
	var calls atomic.Int32
	release := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		select {
		case <-r.Context().Done():
		case <-release:
		}
	}))
	defer server.Close()
	q, err := NewHTTPQualifier(server.URL, "test-token", 50*time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	snapshot := contract.Snapshot{RequesterRef: "owner", Grants: []contract.Grant{{ControllerRef: "owner", Generation: 1}}, Sources: []contract.Source{{ControllerRef: "owner", SourceRef: "input"}}}
	defer close(release)
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	err = q.Qualify(ctx, contract.PurposeConsolidation, snapshot)
	if !errors.Is(err, contract.ErrUnavailable) || calls.Load() != 1 {
		t.Fatalf("timeout=%v calls=%d", err, calls.Load())
	}
}
