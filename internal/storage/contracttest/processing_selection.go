package contracttest

import (
	"context"
	"errors"
	"github.com/aig-dev/ChoraMem/internal/core/consolidation"
	"github.com/aig-dev/ChoraMem/internal/core/ledger"
	controlservice "github.com/aig-dev/ChoraMem/internal/core/processing"
	"github.com/aig-dev/ChoraMem/internal/core/selection"
	"github.com/aig-dev/ChoraMem/internal/storage"
	"github.com/aig-dev/ChoraMem/memoryindex"
	"github.com/aig-dev/ChoraMem/processing"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func RunProcessingSelection(t *testing.T, factory ControlledFactory) {
	t.Helper()
	t.Run("caller_declaration_matches_persisted_input_even_for_frozen_runs", func(t *testing.T) {
		qualifier := controlservice.QualifierFunc(func(context.Context, processing.Purpose, processing.Snapshot) error { return nil })
		store := factory(t, nil, qualifier)
		t.Cleanup(store.Close)
		ctx := testContext(t)
		if err := store.Migrate(ctx); err != nil {
			t.Fatal(err)
		}
		for _, ref := range []string{"owner", "source-owner"} {
			setQualifiedControl(t, ctx, store, qualifier, ref, 1, true)
		}
		query := qualifiedSourceInput("current", 1)
		if _, err := store.Observe(ctx, query.Ref, query, ledger.EpisodeBinding{}); err != nil {
			t.Fatal(err)
		}
		req := selection.SelectRequest{Scope: query.Scope, RunRef: "proof", SituationSourceRefs: []string{query.Ref}, EpisodeEvidenceMaxBytes: 8192}
		for _, phase := range []string{"initial", "frozen"} {
			req.Processing = qualifiedSourceInput("invented", 1).Processing
			if _, err := store.SelectMemory(ctx, req); !errors.Is(err, processing.ErrDenied) {
				t.Fatalf("%s source mismatch: %v", phase, err)
			}
			req.Processing.RequesterRef = "other"
			if _, err := store.SelectMemory(ctx, req); !errors.Is(err, processing.ErrInvalidSnapshot) {
				t.Fatalf("%s foreign requester: %v", phase, err)
			}
			req.Processing = query.Processing
			if _, err := store.SelectMemory(ctx, req); err != nil {
				t.Fatalf("%s valid declaration: %v", phase, err)
			}
		}
		req.Processing = nil
		if _, err := store.SelectMemory(ctx, req); err != nil {
			t.Fatalf("omitted declaration must still use stored processing: %v", err)
		}
	})

	t.Run("unavailable_source_is_not_a_grant_or_a_global_veto", func(t *testing.T) {
		var denied atomic.Bool
		var unavailable atomic.Bool
		var hits []memoryindex.Candidate
		qualifier := controlservice.QualifierFunc(func(ctx context.Context, purpose processing.Purpose, s processing.Snapshot) error {
			if purpose != processing.PurposeSelection {
				return nil
			}
			for _, src := range s.Sources {
				if strings.HasPrefix(src.SourceRef, "physical:hidden-") {
					if unavailable.Load() {
						return processing.ErrUnavailable
					}
					if denied.Load() {
						return processing.ErrDenied
					}
				}
			}
			return nil
		})
		store := factory(t, &scriptedIndex{search: func(memoryindex.Query) []memoryindex.Candidate { return hits }}, qualifier)
		t.Cleanup(store.Close)
		ctx := testContext(t)
		if err := store.Migrate(ctx); err != nil {
			t.Fatal(err)
		}
		for _, ref := range []string{"owner", "source-owner"} {
			setQualifiedControl(t, ctx, store, qualifier, ref, 1, true)
		}
		hidden := admittedEpisode(t, ctx, store, "hidden-old", "source-owner", 1)
		retained := admittedEpisode(t, ctx, store, "retained", "source-owner", 1)
		hits = []memoryindex.Candidate{{Kind: memoryindex.KindEpisode, Ref: hidden}, {Kind: memoryindex.KindEpisode, Ref: retained}}
		query := qualifiedSourceInput("current", 1)
		if _, err := store.Observe(ctx, query.Ref, query, ledger.EpisodeBinding{}); err != nil {
			t.Fatal(err)
		}
		req := selection.SelectRequest{Scope: query.Scope, RunRef: "proof", SituationSourceRefs: []string{query.Ref}, EpisodeEvidenceMaxBytes: 8192}
		first, err := store.SelectMemory(ctx, req)
		if err != nil || len(first.EpisodeEvidence) != 2 {
			t.Fatalf("expected two authorized items, got %#v, %v", first.EpisodeEvidence, err)
		}
		denied.Store(true)
		req.RunRef = "after"
		next, err := store.SelectMemory(ctx, req)
		if err != nil || len(next.EpisodeEvidence) != 1 || next.EpisodeEvidence[0].MemoryRef != retained || next.Processing == nil {
			t.Fatalf("expected only independent evidence, got %#v, %v", next.EpisodeEvidence, err)
		}
		for _, src := range next.Processing.Sources {
			if strings.HasPrefix(src.SourceRef, "physical:hidden-") {
				t.Fatal("denied source retained")
			}
		}
		unavailable.Store(true)
		req.RunRef = "unavailable"
		if _, err := store.SelectMemory(ctx, req); !errors.Is(err, processing.ErrUnavailable) {
			t.Fatalf("lost authority must stop the whole request: %v", err)
		}
		unavailable.Store(false)
		bad := qualifiedSourceInput("hidden-required", 1)
		if _, err := store.Observe(ctx, bad.Ref, bad, ledger.EpisodeBinding{}); err != nil {
			t.Fatal(err)
		}
		req.RunRef = "denied-current"
		req.SituationSourceRefs = []string{bad.Ref}
		if _, err := store.SelectMemory(ctx, req); !errors.Is(err, processing.ErrDenied) {
			t.Fatalf("required input was optional: %v", err)
		}
	})

	t.Run("new_selection_reuses_completed_memory_without_old_raw_evidence", func(t *testing.T) {
		var calls atomic.Int32
		var revokeDuringSelect atomic.Bool
		var store storage.CoreStore
		qualifier := controlservice.QualifierFunc(func(ctx context.Context, purpose processing.Purpose, snapshot processing.Snapshot) error {
			calls.Add(1)
			if purpose == processing.PurposeSelection && revokeDuringSelect.Load() {
				_, err := store.StageProcessingControl(ctx, processing.Control{ControllerRef: "aux-owner", Generation: 4})
				return err
			}
			return nil
		})
		var discovered []memoryindex.Candidate
		index := &scriptedIndex{search: func(query memoryindex.Query) []memoryindex.Candidate {
			if query.Processing == nil {
				t.Error("controlled Index query lost its frozen admission")
			}
			return discovered
		}}
		store = factory(t, index, qualifier)
		t.Cleanup(store.Close)
		ctx := testContext(t)
		if err := store.Migrate(ctx); err != nil {
			t.Fatal(err)
		}
		for _, ref := range []string{"owner", "source-owner", "aux-owner"} {
			setQualifiedControl(t, ctx, store, qualifier, ref, 1, true)
		}
		first := admittedEpisode(t, ctx, store, "selection-history", "aux-owner", 1)
		job := leaseQualifiedJob(t, ctx, store)
		receipt, err := store.ConsolidateWindow(ctx, consolidation.Window{JobRef: job.Ref, EpisodeRefs: job.EpisodeRefs}, textWorker(taggedChange(consolidation.TargetNewRecollection, consolidation.ApplicationSituation, consolidation.ChangeText, "a completed reusable memory", first)))
		if err != nil || len(receipt.RecollectionVersionRefs) != 1 {
			t.Fatalf("prepare completed result: %#v %v", receipt, err)
		}
		discovered = []memoryindex.Candidate{{Kind: memoryindex.KindEpisode, Ref: first}, {Kind: memoryindex.KindRecollection, Ref: receipt.RecollectionVersionRefs[0]}}
		setQualifiedControl(t, ctx, store, qualifier, "aux-owner", 2, false)
		setQualifiedControl(t, ctx, store, qualifier, "aux-owner", 3, true)
		query := qualifiedSourceInput("select-query", 1)
		query.Text = "a completed reusable memory"
		if _, err := store.Observe(ctx, "select-query", query, ledger.EpisodeBinding{}); err != nil {
			t.Fatal(err)
		}
		request := selection.SelectRequest{Scope: query.Scope, RunRef: "select-new", SituationSourceRefs: []string{query.Ref}, EpisodeEvidenceMaxBytes: 8192}
		result, err := store.SelectMemory(ctx, request)
		if err != nil || len(result.Recollections) != 1 || len(result.EpisodeEvidence) != 0 {
			t.Fatalf("completed/raw reuse boundary: %#v %v", result, err)
		}
		if result.Processing == nil || len(result.Processing.Sources) != 3 {
			t.Fatalf("Context lost complete provenance: %#v", result.Processing)
		}
		foundCurrent := false
		for _, grant := range result.Processing.Grants {
			if grant.ControllerRef == "aux-owner" && grant.Generation == 3 {
				foundCurrent = true
			}
		}
		if !foundCurrent {
			t.Fatalf("completed result reused obsolete grant: %#v", result.Processing)
		}
		revokeDuringSelect.Store(true)
		racing := request
		racing.RunRef = "racing-select"
		raceCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
		_, err = store.SelectMemory(raceCtx, racing)
		cancel()
		if !errors.Is(err, processing.ErrDenied) {
			t.Fatalf("selection authority call held locks or published late: %v", err)
		}
		if _, err := store.ReplayMemoryContext(ctx, racing); !errors.Is(err, selection.ErrMemoryContextNotFound) {
			t.Fatalf("denied selection left a Context: %v", err)
		}
		revokeDuringSelect.Store(false)

		before := calls.Load()
		replay, err := store.SelectMemory(ctx, request)
		if err != nil || !reflect.DeepEqual(replay, result) || calls.Load() != before {
			t.Fatalf("frozen selection replay requalified: %#v %v calls %d->%d", replay, err, before, calls.Load())
		}
		replay, err = store.ReplayMemoryContext(ctx, request)
		if err != nil || !reflect.DeepEqual(replay, result) || calls.Load() != before {
			t.Fatalf("read-only replay changed: %#v %v", replay, err)
		}
		request.RunRef = "select-with-revoked-result"
		next, err := store.SelectMemory(ctx, request)
		if err != nil || len(next.Recollections) != 0 || len(next.EpisodeEvidence) != 0 {
			t.Fatalf("revoked result was selected: %#v %v", next, err)
		}
	})
}
