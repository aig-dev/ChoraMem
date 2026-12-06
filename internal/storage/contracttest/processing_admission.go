package contracttest

import (
	"context"
	"errors"
	"github.com/aig-dev/ChoraMem/internal/scheduler"
	"reflect"
	"sync/atomic"
	"testing"
	"time"

	"github.com/aig-dev/ChoraMem/internal/core/ledger"
	controlservice "github.com/aig-dev/ChoraMem/internal/core/processing"
	"github.com/aig-dev/ChoraMem/internal/storage"
	"github.com/aig-dev/ChoraMem/memoryindex"
	"github.com/aig-dev/ChoraMem/processing"
)

// ControlledFactory supplies the same real Store with an explicit product source authority.
type ControlledFactory func(*testing.T, memoryindex.Index, controlservice.Qualifier) storage.CoreStore

func RunProcessingAdmission(t *testing.T, factory ControlledFactory) {
	RunProcessingConsolidation(t, factory)
	RunProcessingSelection(t, factory)
	RunProcessingLifecycleRPC(t, factory)
	t.Helper()
	t.Run("qualified_queue_retires_old_generation_without_reviving_raw_history", func(t *testing.T) {
		qualifier := controlservice.QualifierFunc(func(context.Context, processing.Purpose, processing.Snapshot) error { return nil })
		store := factory(t, nil, qualifier)
		t.Cleanup(store.Close)
		ctx := testContext(t)
		if err := store.Migrate(ctx); err != nil {
			t.Fatal(err)
		}
		set := func(ref string, generation uint64, enabled bool) {
			t.Helper()
			if _, err := controlservice.NewService(store, nil, qualifier).Set(ctx, processing.Control{ControllerRef: ref, Generation: generation, Enabled: enabled}); err != nil {
				t.Fatal(err)
			}
		}
		set("owner", 1, true)
		set("source-owner", 1, true)
		episode := func(ref string, generation uint64, admitted bool) string {
			t.Helper()
			var result ledger.ObserveReceipt
			for _, role := range []ledger.SourceRole{ledger.RoleSituation, ledger.RoleAgentAct} {
				event := qualifiedSourceInput(ref+"-"+string(role), 1)
				event.Scope.SessionRef = ref
				event.Processing.Grants[1].Generation = generation
				if role == ledger.RoleAgentAct {
					event.ActorKind = ledger.ActorKindAgent
					event.ActorRef = "agent"
				}
				if !admitted {
					event.Processing = nil
				}
				var err error
				result, err = store.Observe(ctx, event.Ref, event, ledger.EpisodeBinding{RunRef: ref, SourceGroupRef: ref, Role: role})
				if err != nil {
					t.Fatal(err)
				}
			}
			return result.EpisodeRef
		}
		lease := scheduler.LeaseRequest{QuietBefore: time.Now().Add(time.Hour), LeaseUntil: time.Now().Add(time.Hour), MaxEpisodes: 2, Overlap: 1}
		episode("never-admitted", 1, false)
		if _, found, err := store.LeaseConsolidationJob(ctx, lease); err != nil || found {
			t.Fatalf("unadmitted work queued: %v %v", found, err)
		}
		first := episode("first", 1, true)
		old, found, err := store.LeaseConsolidationJob(ctx, lease)
		if err != nil || !found || !reflect.DeepEqual(old.EpisodeRefs, []string{first}) {
			t.Fatalf("positive admitted job: %#v %v %v", old, found, err)
		}
		// Completed overlap also remains tied to its original raw admission.
		if err := store.CompleteConsolidationJob(ctx, old.Ref, old.LeaseToken); err != nil {
			t.Fatal(err)
		}
		episode("old-retry", 1, true)
		old, found, err = store.LeaseConsolidationJob(ctx, lease)
		if err != nil || !found {
			t.Fatalf("old retry: %v %v", found, err)
		}
		if err := store.RetryConsolidationJob(ctx, old.Ref, old.LeaseToken, time.Now().Add(24*time.Hour)); err != nil {
			t.Fatal(err)
		}
		set("source-owner", 2, false)
		set("source-owner", 3, true)
		fresh := episode("fresh", 3, true)
		next, found, err := store.LeaseConsolidationJob(ctx, lease)
		if err != nil || !found || next.Ref == old.Ref || !reflect.DeepEqual(next.EpisodeRefs, []string{fresh}) {
			t.Fatalf("stale retry blocked new work or raw overlap revived: %#v %v %v", next, found, err)
		}
		if err := store.RetryConsolidationJob(ctx, old.Ref, old.LeaseToken, time.Now()); !errors.Is(err, scheduler.ErrLeaseLost) {
			t.Fatalf("retired lease reused: %v", err)
		}
		if err := store.CompleteConsolidationJob(ctx, next.Ref, next.LeaseToken); err != nil {
			t.Fatal(err)
		}
		if _, found, err := store.LeaseConsolidationJob(ctx, lease); err != nil || found {
			t.Fatalf("old history resurfaced: %v %v", found, err)
		}
	})

	t.Run("immutable_first_admission_and_ordinary_facts", func(t *testing.T) {
		var calls atomic.Int32
		var deny atomic.Bool
		qualifier := controlservice.QualifierFunc(func(context.Context, processing.Purpose, processing.Snapshot) error {
			calls.Add(1)
			if deny.Load() {
				return processing.ErrDenied
			}
			return nil
		})
		store := factory(t, nil, qualifier)
		t.Cleanup(store.Close)
		ctx := testContext(t)
		if err := store.Migrate(ctx); err != nil {
			t.Fatal(err)
		}
		for _, ref := range []string{"owner", "source-owner"} {
			if _, err := controlservice.NewService(store, nil, qualifier).Set(ctx, processing.Control{ControllerRef: ref, Generation: 1, Enabled: true}); err != nil {
				t.Fatal(err)
			}
		}
		event := qualifiedSourceInput("input", 1)
		receipt, err := store.Observe(ctx, "first", event, ledger.EpisodeBinding{})
		if err != nil || calls.Load() != 1 {
			t.Fatalf("first admission: %+v %v calls=%d", receipt, err, calls.Load())
		}
		deny.Store(true)
		retry, err := store.Observe(ctx, "first", event, ledger.EpisodeBinding{})
		if err != nil || retry != receipt || calls.Load() != 1 {
			t.Fatalf("receipt replay queried authority: %+v %v calls=%d", retry, err, calls.Load())
		}
		// Existing source relation is an ordinary fact, even if source permission changed.
		if _, err := store.Observe(ctx, "relation", event, ledger.EpisodeBinding{RunRef: "run", SourceGroupRef: "group", Role: ledger.RoleSituation}); err != nil || calls.Load() != 1 {
			t.Fatalf("ordinary relation queried authority: %v calls=%d", err, calls.Load())
		}
		different := qualifiedSourceInput("input", 2)
		if _, err := store.Observe(ctx, "rewrite", different, ledger.EpisodeBinding{}); !errors.Is(err, ledger.ErrSourceEventConflict) {
			t.Fatalf("refreshed admission: %v", err)
		}
		if _, err := store.Observe(ctx, "first", different, ledger.EpisodeBinding{}); !errors.Is(err, ledger.ErrIdempotencyConflict) {
			t.Fatalf("reused key ignored metadata: %v", err)
		}
		ordinary := qualifiedSourceInput("ordinary", 1)
		ordinary.Processing = nil
		if _, err := store.Observe(ctx, "plain", ordinary, ledger.EpisodeBinding{}); err != nil {
			t.Fatal(err)
		}
		if _, err := store.Observe(ctx, "retrofit", qualifiedSourceInput("ordinary", 1), ledger.EpisodeBinding{}); !errors.Is(err, ledger.ErrSourceEventConflict) {
			t.Fatalf("old source became admitted: %v", err)
		}
		fresh := qualifiedSourceInput("denied", 1)
		if _, err := store.Observe(ctx, "denied-admission", fresh, ledger.EpisodeBinding{}); !errors.Is(err, processing.ErrDenied) {
			t.Fatalf("authority denial: %v", err)
		}
		fresh.Processing = nil
		if _, err := store.Observe(ctx, "save-without-ai", fresh, ledger.EpisodeBinding{}); err != nil {
			t.Fatalf("denied request leaked partial source/receipt: %v", err)
		}
	})
	t.Run("external_admission_has_no_database_lock_and_final_check_wins", func(t *testing.T) {
		var store storage.CoreStore
		var revoke atomic.Bool
		qualifier := controlservice.QualifierFunc(func(ctx context.Context, _ processing.Purpose, _ processing.Snapshot) error {
			if revoke.Load() {
				_, err := store.StageProcessingControl(ctx, processing.Control{ControllerRef: "source-owner", Generation: 2})
				return err
			}
			return nil
		})
		store = factory(t, nil, qualifier)
		t.Cleanup(store.Close)
		ctx := testContext(t)
		if err := store.Migrate(ctx); err != nil {
			t.Fatal(err)
		}
		for _, ref := range []string{"owner", "source-owner"} {
			if _, err := controlservice.NewService(store, nil, qualifier).Set(ctx, processing.Control{ControllerRef: ref, Generation: 1, Enabled: true}); err != nil {
				t.Fatal(err)
			}
		}
		revoke.Store(true)
		input := qualifiedSourceInput("race", 1)
		if _, err := store.Observe(ctx, "racing-admission", input, ledger.EpisodeBinding{}); !errors.Is(err, processing.ErrDenied) {
			t.Fatalf("late qualified admission: %v", err)
		}
		input.Processing = nil
		if _, err := store.Observe(ctx, "ordinary-after-race", input, ledger.EpisodeBinding{}); err != nil {
			t.Fatalf("rejected admission persisted: %v", err)
		}
	})
	t.Run("missing_authority_cannot_admit_but_facts_still_save", func(t *testing.T) {
		store := factory(t, nil, nil)
		t.Cleanup(store.Close)
		ctx := testContext(t)
		if err := store.Migrate(ctx); err != nil {
			t.Fatal(err)
		}
		for _, ref := range []string{"owner", "source-owner"} {
			c := processing.Control{ControllerRef: ref, Generation: 1, Enabled: true}
			if _, err := store.StageProcessingControl(ctx, c); err != nil {
				t.Fatal(err)
			}
			if _, err := store.ConfirmProcessingControl(ctx, c); err != nil {
				t.Fatal(err)
			}
		}
		input := qualifiedSourceInput("no-authority", 1)
		if _, err := store.Observe(ctx, "qualified", input, ledger.EpisodeBinding{}); !errors.Is(err, processing.ErrUnavailable) {
			t.Fatalf("missing authority admitted: %v", err)
		}
		input.Processing = nil
		if _, err := store.Observe(ctx, "ordinary", input, ledger.EpisodeBinding{}); err != nil {
			t.Fatal(err)
		}
	})
}
func qualifiedSourceInput(ref string, generation uint64) ledger.SourceEvent {
	sources := []processing.Source{{ControllerRef: "source-owner", SourceRef: "physical:" + ref}}
	return ledger.SourceEvent{Ref: ref, Scope: ledger.Scope{Kind: ledger.ScopeKindAgent, TenantRef: "owner", AgentRef: "agent", SessionRef: "session"}, ActorKind: ledger.ActorKindUser, ActorRef: "source-owner", Text: "ordinary observed input", Provenance: sources, Processing: &processing.Snapshot{RequesterRef: "owner", Grants: []processing.Grant{{ControllerRef: "owner", Generation: generation}, {ControllerRef: "source-owner", Generation: generation}}, Sources: append([]processing.Source(nil), sources...)}}
}
