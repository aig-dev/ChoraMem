package contracttest

import (
	"context"
	"errors"
	"testing"

	"github.com/aig-dev/ChoraMem/internal/core/consolidation"
	"github.com/aig-dev/ChoraMem/internal/core/ledger"
	"github.com/aig-dev/ChoraMem/internal/core/selection"
	"github.com/aig-dev/ChoraMem/internal/storage"
	"github.com/aig-dev/ChoraMem/processing"
)

type RetirementStore interface {
	storage.CoreStore
	RetireTenant(context.Context, string, string) error
}

// RunRetirement exercises actual intake, learning, selected context and
// delivery, with an adjacent tenant that must remain usable across a restart.
func RunRetirement(t *testing.T, store RetirementStore, count func(string) int, blockDelete func(bool), reopen func() RetirementStore) {
	t.Helper()
	ctx := testContext(t)
	if err := store.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	prepare := func(ref string) *scenario {
		s := newScenario(store)
		s.scope.TenantRef = ref
		text := "先质疑我的架构"
		first, situation, act := s.materializeEpisode(t, "one", text)
		second, _, _ := s.materializeEpisode(t, "two", text)
		s.reportEpisodeOutcome(t, "result", "one", situation, act, ledger.ActorKindUser, "useful")
		formed, err := store.ConsolidateWindow(ctx, consolidation.Window{JobRef: s.prefix + "-learn", EpisodeRefs: []string{first, second}},
			textWorker(taggedChange(consolidation.TargetNewDisposition, consolidation.ApplicationRelation, consolidation.ChangeText, text, first, second)))
		if err != nil || len(formed.DispositionVersionRefs) != 1 {
			t.Fatalf("formation failed: %v", err)
		}
		version := formed.DispositionVersionRefs[0]
		run := s.activate(t, "next", text, version)
		if _, err := store.RecordMemoryDelivery(ctx, ledger.MemoryDelivery{IdempotencyKey: s.prefix + "-delivered", Scope: run.scope, RunRef: run.runRef, MemoryContextRef: run.memoryContextRef, DeliveredMemoryRefs: []string{version}}); err != nil {
			t.Fatal(err)
		}
		return s
	}
	const tenant = "tenant_A"
	const neighbor = "tenant_a"
	target := prepare(tenant)
	other := prepare(neighbor)
	if _, err := store.StageProcessingControl(ctx, processing.Control{ControllerRef: tenant, Generation: 2, Enabled: true}); err != nil {
		t.Fatal(err)
	}
	before, kept := count(tenant), count(neighbor)
	if before < 12 || kept < 12 {
		t.Fatal("fixture has no durable learning history")
	}
	if err := store.RetireTenant(ctx, tenant, ""); err == nil {
		t.Fatal("empty receipt accepted")
	}
	blockDelete(true)
	if err := store.RetireTenant(ctx, tenant, "cycle-a"); err == nil {
		t.Fatal("failed erasure acknowledged")
	}
	if count(tenant) != before {
		t.Fatal("partial erasure after rollback")
	}
	if state, found, err := store.ReadProcessingControl(ctx, tenant); err != nil || !found || !state.Enabled {
		t.Fatal("failed erasure committed its write fence")
	}
	blockDelete(false)
	if err := store.RetireTenant(ctx, tenant, "cycle-a"); err != nil {
		t.Fatal(err)
	}
	next := reopen()
	if err := next.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	if err := next.RetireTenant(ctx, tenant, "cycle-a"); err != nil {
		t.Fatal(err)
	}
	if err := next.RetireTenant(ctx, tenant, "other-cycle"); err == nil {
		t.Fatal("changed receipt accepted")
	}
	if _, err := next.StageProcessingControl(ctx, processing.Control{ControllerRef: tenant, Generation: 99, Enabled: true}); !errors.Is(err, processing.ErrDenied) {
		t.Fatalf("re-enabled: %v", err)
	}
	if _, err := next.Observe(ctx, "late", target.source("late", "late"), ledger.EpisodeBinding{}); !errors.Is(err, processing.ErrDenied) {
		t.Fatalf("late intake: %v", err)
	}
	scope := target.scope
	scope.SessionRef = target.prefix + "-session-next"
	if _, err := next.ReplayMemoryContext(ctx, selection.SelectRequest{Scope: scope, RunRef: target.prefix + "-run-next", SituationSourceRefs: []string{target.prefix + "-next-situation"}}); err == nil {
		t.Fatal("old context replayed")
	}
	if count(tenant) != 0 || count(neighbor) != kept {
		t.Fatal("scope mismatch")
	}
	other.store = next
	other.materializeEpisode(t, "live", "still active")
	if err := next.RetireTenant(ctx, "empty-owner", "cycle-b"); err != nil {
		t.Fatal(err)
	}
	late := other.source("after", "must remain absent")
	late.Scope.TenantRef = "empty-owner"
	if _, err := next.Observe(ctx, "late", late, ledger.EpisodeBinding{}); !errors.Is(err, processing.ErrDenied) {
		t.Fatalf("previously absent tenant resurrected: %v", err)
	}
}
