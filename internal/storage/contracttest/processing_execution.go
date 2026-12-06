package contracttest

import (
	"context"
	"errors"
	"reflect"
	"sync/atomic"
	"testing"
	"time"

	"github.com/aig-dev/ChoraMem/internal/core/consolidation"
	"github.com/aig-dev/ChoraMem/internal/core/ledger"
	"github.com/aig-dev/ChoraMem/internal/core/processing"
	"github.com/aig-dev/ChoraMem/internal/core/selection"
	"github.com/aig-dev/ChoraMem/internal/scheduler"
	"github.com/aig-dev/ChoraMem/memoryindex"
)

type processingProbe interface {
	ProcessingCounts(*testing.T, string) map[string]int
	ProcessingAppendDelete(*testing.T, string)
}

func RunProcessingExecution(t *testing.T, factory IndexedFactory) {
	t.Helper()
	t.Run("enrollment_closes_legacy_AI_but_preserves_frozen_reads", func(t *testing.T) {
		var searches atomic.Int32
		index := &scriptedIndex{search: func(memoryindex.Query) []memoryindex.Candidate { searches.Add(1); return nil }}
		store := migratedIndexedStore(t, factory, index)
		scenario := newScenario(store)
		ctx := testContext(t)
		episode, situation, _ := scenario.materializeEpisode(t, "existing", "previously admitted content")
		scope := scenario.scope
		scope.SessionRef = scenario.prefix + "-session-existing"
		request := selection.SelectRequest{Scope: scope, RunRef: "frozen", SituationSourceRefs: []string{situation}}
		frozen, err := store.SelectMemory(ctx, request)
		if err != nil {
			t.Fatal(err)
		}
		oldWindow := consolidation.Window{JobRef: "completed", EpisodeRefs: []string{episode}}
		receipt, err := store.ConsolidateWindow(ctx, oldWindow, textWorker(""))
		if err != nil {
			t.Fatal(err)
		}
		callsBefore := searches.Load()
		before := store.(processingProbe).ProcessingCounts(t, scope.TenantRef)
		for i, enabled := range []bool{false, true, false} {
			state, err := store.StageProcessingControl(ctx, processing.Control{ControllerRef: scope.TenantRef, Generation: uint64(i + 1), Enabled: enabled})
			if err != nil || state.AppliedGeneration != 0 {
				t.Fatalf("stage: %#v, %v", state, err)
			}
			request.RunRef = "new-context"
			if _, err := store.SelectMemory(ctx, request); !errors.Is(err, processing.ErrContextRequired) {
				t.Errorf("new selection without processing context: %v", err)
			}
			calls := 0
			_, err = store.ConsolidateWindow(ctx, consolidation.Window{JobRef: "new-work", EpisodeRefs: []string{episode}}, callbackWorker(func(consolidation.WorkerRequest) (string, error) { calls++; return "", nil }))
			if !errors.Is(err, processing.ErrContextRequired) || calls != 0 {
				t.Errorf("legacy Worker admitted: calls=%d error=%v", calls, err)
			}
			request.RunRef = "frozen"
			got, err := store.SelectMemory(ctx, request)
			if err != nil || !reflect.DeepEqual(got, frozen) {
				t.Fatalf("frozen Select changed: %#v, %v", got, err)
			}
			replayed, err := store.ReplayMemoryContext(ctx, request)
			if err != nil || !reflect.DeepEqual(replayed, frozen) {
				t.Fatalf("frozen Replay changed: %#v, %v", replayed, err)
			}
			gotReceipt, err := store.ConsolidateWindow(ctx, oldWindow, textWorker("unexpected"))
			if err != nil || !reflect.DeepEqual(gotReceipt, receipt) {
				t.Fatalf("completed receipt changed: %#v, %v", gotReceipt, err)
			}
		}
		if searches.Load() != callsBefore {
			t.Errorf("enrolled or frozen calls reached index: before=%d after=%d", callsBefore, searches.Load())
		}
		if after := store.(processingProbe).ProcessingCounts(t, scope.TenantRef); !reflect.DeepEqual(before, after) {
			t.Errorf("rejected work published: before=%v after=%v", before, after)
		}
		// Enrollment is scoped: independent callers retain normal processing.
		other := newScenario(store)
		other.selectText(t, "other", "ordinary independent caller")
		if searches.Load() <= callsBefore {
			t.Fatal("unregistered tenant lost index access")
		}
	})
	t.Run("controlled_intake_saves_facts_without_AI_queues", func(t *testing.T) {
		store := migratedIndexedStore(t, factory, &scriptedIndex{})
		scenario := newScenario(store)
		ctx := testContext(t)
		if _, err := store.StageProcessingControl(ctx, processing.Control{ControllerRef: scenario.scope.TenantRef, Generation: 1}); err != nil {
			t.Fatal(err)
		}
		_, situation, act := scenario.materializeEpisode(t, "saved", "ordinary user content")
		scenario.reportEpisodeOutcome(t, "feedback", "saved", situation, act, ledger.ActorKindUser, "recorded user feedback")
		counts := store.(processingProbe).ProcessingCounts(t, scenario.scope.TenantRef)
		if counts["source_events"] != 3 || counts["episodes"] != 1 || counts["outcome_events"] != 1 {
			t.Fatalf("ordinary facts lost: %v", counts)
		}
		if counts["consolidation_jobs"] != 0 || counts["memory_index_operations"] != 0 {
			t.Fatalf("controlled intake queued old processing: %v", counts)
		}
	})
	t.Run("legacy_queue_and_projection_do_not_resurface_after_enrollment", func(t *testing.T) {
		store := migratedIndexedStore(t, factory, &scriptedIndex{})
		scenario := newScenario(store)
		ctx := testContext(t)
		episode, _, _ := scenario.materializeEpisode(t, "old-queue", "old queued content")
		if _, err := store.StageProcessingControl(ctx, processing.Control{ControllerRef: scenario.scope.TenantRef, Generation: 1, Enabled: true}); err != nil {
			t.Fatal(err)
		}
		job, found, err := store.LeaseConsolidationJob(ctx, scheduler.LeaseRequest{QuietBefore: time.Now().Add(time.Hour), LeaseUntil: time.Now().Add(time.Hour), MaxEpisodes: 32, Overlap: 0})
		if err != nil || found {
			t.Errorf("old controlled job leased: %#v, %v, %v", job, found, err)
		}
		op := memoryindex.Operation{Kind: memoryindex.KindEpisode, Ref: episode, Scope: memoryindex.Scope{TenantRef: scenario.scope.TenantRef, AgentRef: scenario.scope.AgentRef, RelationshipRef: scenario.scope.RelationshipRef}}
		if doc, found, err := store.MemoryIndexDocument(ctx, op); err != nil || found || doc != (memoryindex.Document{}) {
			t.Errorf("controlled projection rehydrated: %#v, %v, %v", doc, found, err)
		}
		other := newScenario(store)
		otherEpisode, _, _ := other.materializeEpisode(t, "other-queue", "allowed legacy content")
		job, found, err = store.LeaseConsolidationJob(ctx, scheduler.LeaseRequest{QuietBefore: time.Now().Add(time.Hour), LeaseUntil: time.Now().Add(time.Hour), MaxEpisodes: 32, Overlap: 0})
		if err != nil || !found || len(job.EpisodeRefs) != 1 || job.EpisodeRefs[0] != otherEpisode {
			t.Errorf("controlled queue blocked another tenant: %#v, %v, %v", job, found, err)
		}
		var got []memoryindex.Document
		cursor := ""
		for page := 0; page < 20; page++ {
			docs, next, err := store.EnumerateMemoryIndexDocuments(ctx, cursor, 1)
			if err != nil {
				t.Fatal(err)
			}
			got = append(got, docs...)
			if next == "" {
				break
			}
			if next == cursor {
				t.Fatal("rebuild cursor did not advance")
			}
			cursor = next
		}
		if len(got) != 1 || got[0].Ref != otherEpisode {
			t.Errorf("rebuild exposed controlled data or lost permitted data: %#v", got)
		}
		// Existing UPSERTs can be acknowledged without yielding content, so DELETE
		// behind them remains reachable and unrelated streams continue to progress.
		store.(processingProbe).ProcessingAppendDelete(t, scenario.scope.TenantRef)
		sink := &controlledProjectionIndex{t: t, deniedTenant: scenario.scope.TenantRef}
		projector := memoryindex.NewProjector(store, store, sink, memoryindex.DefaultProjectorConfig())
		for step := 0; step < 12; step++ {
			worked, err := projector.ProcessOne(ctx)
			if err != nil {
				t.Fatal(err)
			}
			if !worked {
				break
			}
		}
		if sink.deletes != 1 {
			t.Errorf("controlled DELETE was not delivered: %d", sink.deletes)
		}
	})
	t.Run("controlled_delivery_and_outcome_remain_facts", func(t *testing.T) {
		store := migratedIndexedStore(t, factory, &scriptedIndex{})
		scenario := newScenario(store)
		ctx := testContext(t)
		event := scenario.source("delivery-situation", "a previously admitted request")
		scenario.observe(t, "situation", event, ledger.EpisodeBinding{RunRef: "run", SourceGroupRef: "group", Role: ledger.RoleSituation})
		frozen, err := store.SelectMemory(ctx, selection.SelectRequest{Scope: event.Scope, RunRef: "run", SituationSourceRefs: []string{event.Ref}, Constitution: selection.Constitution{MemoryRef: "constitution", Text: "Public system role"}})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := store.StageProcessingControl(ctx, processing.Control{ControllerRef: scenario.scope.TenantRef, Generation: 1}); err != nil {
			t.Fatal(err)
		}
		delivery := ledger.MemoryDelivery{IdempotencyKey: "delivery", Scope: event.Scope, RunRef: "run", MemoryContextRef: frozen.Ref, DeliveredMemoryRefs: []string{"constitution"}}
		receipt, err := store.RecordMemoryDelivery(ctx, delivery)
		if err != nil {
			t.Fatal(err)
		}
		replay, err := store.RecordMemoryDelivery(ctx, delivery)
		if err != nil || !reflect.DeepEqual(replay, receipt) {
			t.Fatalf("delivery replay: %#v, %v", replay, err)
		}
		act := scenario.eventInScope("agent-act", event.Scope, ledger.ActorKindAgent, "recorded in-flight action")
		scenario.observe(t, "act", act, ledger.EpisodeBinding{RunRef: "run", SourceGroupRef: "group", Role: ledger.RoleAgentAct})
		outcome := scenario.source("delivery-outcome", "recorded outcome")
		if _, err := store.ReportOutcome(ctx, ledger.OutcomeReport{IdempotencyKey: "outcome", Event: outcome, RunRef: "run", SourceGroupRef: "group", DeliveryReceiptRefs: []string{receipt.Ref}, RelatedSourceEventRefs: []string{event.Ref, act.Ref}}); err != nil {
			t.Fatal(err)
		}
		counts := store.(processingProbe).ProcessingCounts(t, scenario.scope.TenantRef)
		if counts["memory_delivery_receipts"] != 1 || counts["outcome_events"] != 1 || counts["source_events"] != 3 || counts["consolidation_jobs"] != 0 || counts["memory_index_operations"] != 0 {
			t.Fatalf("controlled facts or queue incorrect: %v", counts)
		}
	})
	for _, phase := range []string{"worker", "selection_index", "consolidation_index"} {
		t.Run("enrollment_during_"+phase+"_blocks_late_commit", func(t *testing.T) {
			var searchCalls atomic.Int32
			started := make(chan struct{})
			release := make(chan struct{})
			var armed atomic.Bool
			index := &scriptedIndex{search: func(memoryindex.Query) []memoryindex.Candidate {
				n := searchCalls.Add(1)
				if phase != "worker" && armed.Load() && n == 1 {
					close(started)
					<-release
				}
				return nil
			}}
			store := migratedIndexedStore(t, factory, index)
			scenario := newScenario(store)
			ctx := testContext(t)
			episode, situation, _ := scenario.materializeEpisode(t, "inflight", "source ready before enrollment")
			scope := scenario.scope
			scope.SessionRef = scenario.prefix + "-session-inflight"
			before := store.(processingProbe).ProcessingCounts(t, scope.TenantRef)
			armed.Store(true)
			workerCalls := atomic.Int32{}
			worker := callbackWorker(func(consolidation.WorkerRequest) (string, error) {
				workerCalls.Add(1)
				if phase == "worker" {
					close(started)
					<-release
				}
				return taggedChange(consolidation.TargetNewRecollection, consolidation.ApplicationSituation, consolidation.ChangeText, "late result", episode), nil
			})
			result := make(chan error, 1)
			go func() {
				if phase == "selection_index" {
					_, err := store.SelectMemory(ctx, selection.SelectRequest{Scope: scope, RunRef: "racing", SituationSourceRefs: []string{situation}})
					result <- err
				} else {
					_, err := store.ConsolidateWindow(ctx, consolidation.Window{JobRef: "racing", EpisodeRefs: []string{episode}}, worker)
					result <- err
				}
			}()
			select {
			case <-started:
			case <-ctx.Done():
				close(release)
				t.Fatal("external boundary was not reached")
			}
			controlCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
			state, stageErr := store.StageProcessingControl(controlCtx, processing.Control{ControllerRef: scope.TenantRef, Generation: 1})
			cancel()
			close(release)
			err := <-result
			if stageErr != nil || state.AppliedGeneration != 0 {
				t.Fatalf("enrollment waited for external work or acknowledged remote state: %#v, %v", state, stageErr)
			}
			if !errors.Is(err, processing.ErrContextRequired) {
				t.Errorf("late result was not rejected: %v", err)
			}
			if phase != "worker" && workerCalls.Load() != 0 {
				t.Errorf("worker started after enrollment: %d", workerCalls.Load())
			}
			if phase != "worker" && searchCalls.Load() != 1 {
				t.Errorf("later index lanes bypassed enrollment: calls=%d", searchCalls.Load())
			}
			if after := store.(processingProbe).ProcessingCounts(t, scope.TenantRef); !reflect.DeepEqual(before, after) {
				t.Errorf("late commit changed facts: before=%v after=%v", before, after)
			}
		})
	}
}

type controlledProjectionIndex struct {
	t            *testing.T
	deniedTenant string
	deletes      int
	scriptedIndex
}

func (index *controlledProjectionIndex) Upsert(_ context.Context, docs []memoryindex.Document) error {
	for _, doc := range docs {
		if doc.Scope.TenantRef == index.deniedTenant {
			index.t.Errorf("projector sent controlled document %s", doc.Ref)
		}
	}
	return nil
}

func (index *controlledProjectionIndex) Delete(_ context.Context, scope memoryindex.Scope, items []memoryindex.Candidate) error {
	if scope.TenantRef != index.deniedTenant || len(items) != 1 {
		index.t.Errorf("unexpected delete: %#v %#v", scope, items)
	}
	index.deletes++
	return nil
}
