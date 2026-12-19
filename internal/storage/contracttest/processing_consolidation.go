package contracttest

import (
	"context"
	"errors"
	"github.com/aig-dev/ChoraMem/internal/core/consolidation"
	"github.com/aig-dev/ChoraMem/internal/core/ledger"
	controlservice "github.com/aig-dev/ChoraMem/internal/core/processing"
	"github.com/aig-dev/ChoraMem/internal/scheduler"
	"github.com/aig-dev/ChoraMem/internal/storage"
	"github.com/aig-dev/ChoraMem/memoryindex"
	"github.com/aig-dev/ChoraMem/processing"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func RunProcessingConsolidation(t *testing.T, factory ControlledFactory) {
	t.Helper()
	t.Run("new_window_survives_denied_comparison", func(t *testing.T) {
		var deny atomic.Bool
		qualifier := controlservice.QualifierFunc(func(_ context.Context, purpose processing.Purpose, s processing.Snapshot) error {
			if purpose == processing.PurposeConsolidation && deny.Load() {
				for _, source := range s.Sources {
					if strings.HasPrefix(source.SourceRef, "physical:erased-") {
						return processing.ErrDenied
					}
				}
			}
			return nil
		})
		var hits []memoryindex.Candidate
		store := factory(t, &scriptedIndex{search: func(memoryindex.Query) []memoryindex.Candidate { return hits }}, qualifier)
		t.Cleanup(store.Close)
		ctx := testContext(t)
		if err := store.Migrate(ctx); err != nil {
			t.Fatal(err)
		}
		for _, id := range []string{"owner", "source-owner"} {
			setQualifiedControl(t, ctx, store, qualifier, id, 1, true)
		}
		fresh := func(id string) (string, scheduler.Job, consolidation.Window) {
			ep := admittedEpisode(t, ctx, store, id, "source-owner", 1)
			j := leaseQualifiedJob(t, ctx, store)
			return ep, j, consolidation.Window{JobRef: j.Ref, EpisodeRefs: j.EpisodeRefs, OutcomeEventRefs: j.OutcomeEventRefs}
		}
		ep, j, old := fresh("erased")
		receipt, err := store.ConsolidateWindow(ctx, old, callbackWorker(func(req consolidation.WorkerRequest) (string, error) {
			return taggedChange(consolidation.TargetNewRecollection, consolidation.ApplicationSituation, consolidation.ChangeText, "old comparator", ep), nil
		}))
		if err != nil || len(receipt.RecollectionVersionRefs) != 1 {
			t.Fatalf("old memory: %v", err)
		}
		if err := store.CompleteConsolidationJob(ctx, j.Ref, j.LeaseToken); err != nil {
			t.Fatal(err)
		}
		hits = []memoryindex.Candidate{{Kind: memoryindex.KindEpisode, Ref: ep}, {Kind: memoryindex.KindRecollection, Ref: receipt.RecollectionVersionRefs[0]}}
		deny.Store(true)
		_, _, newWindow := fresh("kept")
		calls := 0
		_, err = store.ConsolidateWindow(ctx, newWindow, callbackWorker(func(req consolidation.WorkerRequest) (string, error) {
			calls++
			if req.Processing == nil || len(req.Processing.Sources) != 2 || req.Evidence == nil || len(req.Evidence.Episodes) != 1 || len(req.Evidence.Recollections) != 0 || strings.Contains(req.WindowText, "old comparator") {
				t.Error("worker saw unqualified history or lost its current window")
			}
			return "NO_CHANGE", nil
		}))
		if err != nil || calls != 1 {
			t.Fatalf("new independent window blocked: %v calls=%d", err, calls)
		}
	})

	t.Run("source_authority_rechecked_after_worker_without_locks", func(t *testing.T) {
		var deny atomic.Bool
		qualifier := controlservice.QualifierFunc(func(context.Context, processing.Purpose, processing.Snapshot) error {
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
			setQualifiedControl(t, ctx, store, qualifier, ref, 1, true)
		}
		episode := admittedEpisode(t, ctx, store, "authority-race", "source-owner", 1)
		job := leaseQualifiedJob(t, ctx, store)
		receipt, err := store.ConsolidateWindow(ctx, consolidation.Window{JobRef: job.Ref, EpisodeRefs: job.EpisodeRefs}, callbackWorker(func(request consolidation.WorkerRequest) (string, error) {
			if request.TenantRef != "owner" || request.Processing == nil || len(request.Processing.Sources) != 2 {
				t.Errorf("Worker lost trusted scope/closure: %#v", request.Processing)
			}
			deny.Store(true)
			return taggedChange(consolidation.TargetNewRecollection, consolidation.ApplicationSituation, consolidation.ChangeText, "must not publish after source permission changed", episode), nil
		}))
		if !errors.Is(err, processing.ErrDenied) || len(receipt.RecollectionVersionRefs) != 0 {
			t.Fatalf("late source authority denial: %#v %v", receipt, err)
		}
	})
	t.Run("completed_result_closure_and_obsolete_attempts", func(t *testing.T) {
		qualifier := controlservice.QualifierFunc(func(context.Context, processing.Purpose, processing.Snapshot) error { return nil })
		store := factory(t, nil, qualifier)
		t.Cleanup(store.Close)
		ctx := testContext(t)
		if err := store.Migrate(ctx); err != nil {
			t.Fatal(err)
		}
		for _, ref := range []string{"owner", "source-owner", "aux-owner"} {
			setQualifiedControl(t, ctx, store, qualifier, ref, 1, true)
		}
		first := admittedEpisode(t, ctx, store, "first", "aux-owner", 1)
		firstJob := leaseQualifiedJob(t, ctx, store)
		firstReceipt, err := store.ConsolidateWindow(ctx, consolidation.Window{JobRef: firstJob.Ref, EpisodeRefs: firstJob.EpisodeRefs, OutcomeEventRefs: firstJob.OutcomeEventRefs}, callbackWorker(func(request consolidation.WorkerRequest) (string, error) {
			return taggedChange(consolidation.TargetNewRecollection, consolidation.ApplicationSituation, consolidation.ChangeText, "A completed memory used as a comparison hint", first), nil
		}))
		if err != nil || len(firstReceipt.RecollectionVersionRefs) != 1 {
			t.Fatalf("positive controlled consolidation: %#v %v", firstReceipt, err)
		}
		resultOp := memoryindex.Operation{Kind: memoryindex.KindRecollection, Ref: firstReceipt.RecollectionVersionRefs[0], Scope: memoryindex.Scope{TenantRef: "owner", AgentRef: "agent"}}
		if doc, found, err := store.MemoryIndexDocument(ctx, resultOp); err != nil || !found || doc.Processing == nil || len(doc.Processing.Sources) != 2 {
			t.Fatalf("controlled result projection: %#v %v %v", doc, found, err)
		}
		if err := store.CompleteConsolidationJob(ctx, firstJob.Ref, firstJob.LeaseToken); err != nil {
			t.Fatal(err)
		}
		second := admittedEpisode(t, ctx, store, "second", "source-owner", 1)
		secondJob := leaseQualifiedJob(t, ctx, store)
		secondWindow := consolidation.Window{JobRef: secondJob.Ref, EpisodeRefs: secondJob.EpisodeRefs, OutcomeEventRefs: secondJob.OutcomeEventRefs}
		calls := 0
		_, err = store.ConsolidateWindow(ctx, secondWindow, callbackWorker(func(request consolidation.WorkerRequest) (string, error) {
			calls++
			if request.Evidence == nil || len(request.Evidence.Recollections) != 1 {
				t.Error("completed comparison input was lost")
			}
			// The model cites only the new Episode. The actually seen old memory still
			// owns a dependency, even though it is absent from the model's BASIS.
			setQualifiedControl(t, ctx, store, qualifier, "aux-owner", 2, false)
			return taggedChange(consolidation.TargetNewRecollection, consolidation.ApplicationSituation, consolidation.ChangeText, "must not publish after auxiliary source revocation", second), nil
		}))
		if !errors.Is(err, processing.ErrDenied) || calls != 1 {
			t.Fatalf("all-input closure publication fence: %v calls=%d", err, calls)
		}
		if _, found, err := store.MemoryIndexDocument(ctx, resultOp); err != nil || found {
			t.Fatalf("revoked projection: %v %v", found, err)
		}
		setQualifiedControl(t, ctx, store, qualifier, "aux-owner", 3, true)
		doc, found, err := store.MemoryIndexDocument(ctx, resultOp)
		if err != nil || !found || doc.Processing == nil {
			t.Fatalf("completed result rebuild after regrant: %#v %v %v", doc, found, err)
		}
		for _, grant := range doc.Processing.Grants {
			if grant.ControllerRef == "aux-owner" && grant.Generation != 3 {
				t.Fatalf("rebuilt result kept old generation: %#v", doc.Processing)
			}
		}
		if _, found, err := store.MemoryIndexDocument(ctx, memoryindex.Operation{Kind: memoryindex.KindEpisode, Ref: first, Scope: resultOp.Scope}); err != nil || found {
			t.Fatalf("rebuild revived old raw Episode: %v %v", found, err)
		}
		sawOldResult := false
		for i := 0; i < 12; i++ {
			op, found, err := store.LeaseMemoryIndexOperation(ctx, time.Now().Add(time.Hour))
			if err != nil {
				t.Fatal(err)
			}
			if !found {
				break
			}
			if op.Ref == resultOp.Ref {
				sawOldResult = true
				if _, found, err := store.MemoryIndexDocument(ctx, op); err != nil || found {
					t.Fatalf("queued old result refreshed its generation: %v %v", found, err)
				}
			}
			if err := store.AcknowledgeMemoryIndexOperation(ctx, op); err != nil {
				t.Fatal(err)
			}
		}
		if !sawOldResult {
			t.Fatal("controlled canonical result had no durable projection operation")
		}

		_, err = store.ConsolidateWindow(ctx, secondWindow, callbackWorker(func(consolidation.WorkerRequest) (string, error) { calls++; return "", nil }))
		if !errors.Is(err, processing.ErrDenied) || calls != 1 {
			t.Fatalf("retry refreshed a seen dependency: %v calls=%d", err, calls)
		}
		// The failed attempt remains obsolete, but a completed memory can be an
		// input to a genuinely new operation after its sources are authorized again.
		third := admittedEpisode(t, ctx, store, "third", "source-owner", 1)
		thirdJob := leaseQualifiedJob(t, ctx, store)
		if thirdJob.Ref == secondJob.Ref {
			t.Fatal("new work revived failed attempt")
		}
		receipt, err := store.ConsolidateWindow(ctx, consolidation.Window{JobRef: thirdJob.Ref, EpisodeRefs: thirdJob.EpisodeRefs, OutcomeEventRefs: thirdJob.OutcomeEventRefs}, callbackWorker(func(request consolidation.WorkerRequest) (string, error) {
			if request.Evidence == nil || len(request.Evidence.Recollections) != 1 {
				t.Error("completed memory was not reusable after regrant")
			}
			return taggedChange(consolidation.TargetNewRecollection, consolidation.ApplicationSituation, consolidation.ChangeText, "new result with current grants", third), nil
		}))
		if err != nil || len(receipt.RecollectionVersionRefs) != 1 {
			t.Fatalf("new operation after regrant: %#v %v", receipt, err)
		}
	})
}
func setQualifiedControl(t *testing.T, ctx context.Context, store storage.CoreStore, qualifier controlservice.Qualifier, ref string, generation uint64, enabled bool) {
	t.Helper()
	if _, err := controlservice.NewService(store, nil, qualifier).Set(ctx, processing.Control{ControllerRef: ref, Generation: generation, Enabled: enabled}); err != nil {
		t.Fatal(err)
	}
}
func admittedEpisode(t *testing.T, ctx context.Context, store storage.CoreStore, ref, sourceOwner string, generation uint64) string {
	t.Helper()
	var receipt ledger.ObserveReceipt
	for _, role := range []ledger.SourceRole{ledger.RoleSituation, ledger.RoleAgentAct} {
		source := qualifiedSourceInput(ref+"-"+string(role), 1)
		source.Scope.SessionRef = ref
		source.Provenance[0].ControllerRef = sourceOwner
		source.Processing.Sources[0].ControllerRef = sourceOwner
		source.Processing.Grants[1] = processing.Grant{ControllerRef: sourceOwner, Generation: generation}
		source.ActorRef = sourceOwner
		if role == ledger.RoleAgentAct {
			source.ActorKind = ledger.ActorKindAgent
			source.ActorRef = "agent"
		}
		var err error
		receipt, err = store.Observe(ctx, source.Ref, source, ledger.EpisodeBinding{RunRef: ref, SourceGroupRef: ref, Role: role})
		if err != nil {
			t.Fatal(err)
		}
	}
	return receipt.EpisodeRef
}
func leaseQualifiedJob(t *testing.T, ctx context.Context, store storage.CoreStore) scheduler.Job {
	t.Helper()
	job, found, err := store.LeaseConsolidationJob(ctx, scheduler.LeaseRequest{QuietBefore: time.Now().Add(time.Hour), LeaseUntil: time.Now().Add(time.Hour), MaxEpisodes: 32})
	if err != nil || !found {
		t.Fatalf("lease qualified work: %v %v", found, err)
	}
	return job
}
