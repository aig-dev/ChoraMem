package postgres

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/aig-dev/ChoraMem/internal/core/ledger"
	controlservice "github.com/aig-dev/ChoraMem/internal/core/processing"
	"github.com/aig-dev/ChoraMem/internal/core/selection"
	"github.com/aig-dev/ChoraMem/memoryindex"
	"github.com/aig-dev/ChoraMem/processing"
	"github.com/jackc/pgx/v5"
)

func situationProcessing(ctx context.Context, q processingQuerier, scope ledger.Scope, refs []string) (*processing.Snapshot, error) {
	if _, enrolled, err := readProcessingControl(ctx, q, scope.TenantRef, false); err != nil {
		return nil, err
	} else if !enrolled {
		return nil, nil
	}
	var result *processing.Snapshot
	for _, ref := range refs {
		var data []byte
		if err := q.QueryRow(ctx, `SELECT processing_admission FROM source_events WHERE tenant_ref=$1 AND scope_kind=$2 AND agent_ref=$3 AND relationship_ref=$4 AND session_ref=$5 AND source_ref=$6`, scope.TenantRef, scope.Kind, scope.AgentRef, scope.RelationshipRef, scope.SessionRef, ref).Scan(&data); err != nil {
			return nil, storageError("read Situation admission", err)
		}
		next, err := decodeProcessing(data)
		if err != nil {
			return nil, err
		}
		if next == nil {
			return nil, processing.ErrContextRequired
		}
		if result == nil {
			result = next
		} else {
			result, err = mergeProcessing(result, next)
			if err != nil {
				return nil, processing.ErrDenied
			}
		}
	}
	if err := checkProcessingQuery(ctx, q, scope.TenantRef, result, false); err != nil {
		return nil, err
	}
	return result, nil
}
func selectionCandidateOwner(scope ledger.Scope, candidate selection.Candidate) ownerScope {
	owner := ownerScope{Kind: ledger.ScopeKindAgent, TenantRef: scope.TenantRef, AgentRef: scope.AgentRef}
	if candidate.OwnerOrder == 0 {
		owner.Kind = ledger.ScopeKindRelationship
		owner.RelationshipRef = scope.RelationshipRef
	}
	return owner
}
func qualifiedSelectionCandidates(ctx context.Context, q consolidationQuerier, scope ledger.Scope, candidates []selection.Candidate, base *processing.Snapshot, materials controlservice.OptionalInputs) ([]selection.Candidate, *processing.Snapshot, error) {
	if base == nil {
		return candidates, nil, checkProcessingQuery(ctx, q, scope.TenantRef, nil, false)
	}
	result := make([]selection.Candidate, 0, len(candidates))
	snapshot := base
	for _, candidate := range candidates {
		owner := selectionCandidateOwner(scope, candidate)
		kind := memoryindex.KindRecollection
		if candidate.Kind == selection.CandidateDisposition {
			kind = memoryindex.KindDisposition
		}
		current, err := versionProcessing(ctx, q, owner, kind, candidate.VersionRef)
		if deniedProcessing(err) {
			continue
		}
		if err != nil {
			return nil, nil, err
		}
		// Identity-only anchors remain causal proof of a completed result. Their
		// unavailable raw text cannot contribute lexical, Index-support or veto paths.
		candidate.Support = append([]selection.Anchor(nil), candidate.Support...)
		candidate.Inhibition = append([]selection.Anchor(nil), candidate.Inhibition...)
		for _, anchors := range [][]selection.Anchor{candidate.Support, candidate.Inhibition} {
			for i := range anchors {
				raw, err := episodeProcessing(ctx, q, owner, []string{anchors[i].EpisodeRef})
				if deniedProcessing(err) {
					anchors[i].Text = ""
					continue
				}
				if err != nil {
					return nil, nil, err
				}
				if anchors[i].Text != "" {
					current, err = mergeProcessing(current, raw)
					if err != nil {
						return nil, nil, processing.ErrDenied
					}
				}
			}
		}
		if !materials.Include(fmt.Sprintf("%d:%s:%s", candidate.OwnerOrder, candidate.Kind, candidate.VersionRef), current) {
			continue
		}
		snapshot, err = mergeProcessing(snapshot, current)
		if err != nil {
			return nil, nil, processing.ErrDenied
		}
		result = append(result, candidate)
	}
	return result, snapshot, nil
}

type memorySelection struct {
	value       selection.MemoryContext
	activations []selection.Activation
	evidence    []frozenEpisodeEvidence
}

func (value memorySelection) hash() [32]byte {
	content, _ := json.Marshal(value.value)
	activations, _ := json.Marshal(value.activations)
	evidence, _ := json.Marshal(value.evidence)
	return hashFields(string(content), string(activations), string(evidence))
}

// No external work occurs in this assembly. The caller qualifies the complete
// returned closure after releasing this read transaction, then reconstructs it
// under sorted controller and owner locks before freezing the Context.
func (store *Store) assembleMemorySelection(ctx context.Context, tx pgx.Tx, request selection.SelectRequest, queries []selection.Query, indexed []scopedIndexCandidate, base *processing.Snapshot, materials controlservice.OptionalInputs) (memorySelection, error) {
	var result memorySelection
	fresh, err := situationProcessing(ctx, tx, request.Scope, request.SituationSourceRefs)
	if err != nil {
		return result, err
	}
	if !processing.EqualSnapshots(base, fresh) {
		return result, processing.ErrDenied
	}
	evidence, err := loadEpisodeEvidence(ctx, tx, request, indexed)
	if err != nil {
		return result, err
	}
	candidates, err := loadSelectionCandidates(ctx, tx, request.Scope, store.selectionPolicy.CanonicalCandidatesPerOwnerKind)
	if err != nil {
		return result, err
	}
	indexedCandidates, err := loadIndexedSelectionCandidates(ctx, tx, indexed)
	if err != nil {
		return result, err
	}
	candidates = unionSelectionCandidates(candidates, indexedCandidates)
	candidates, snapshot, err := qualifiedSelectionCandidates(ctx, tx, request.Scope, candidates, base, materials)
	if err != nil {
		return result, err
	}
	kept := evidence[:0]
	for _, item := range evidence {
		_, owner, err := loadConsolidationEpisodes(ctx, tx, []string{item.MemoryRef})
		if err != nil {
			return result, err
		}
		raw, err := episodeProcessing(ctx, tx, owner, []string{item.MemoryRef})
		if err != nil {
			return result, err
		}
		if !materials.Include("evidence:"+item.MemoryRef, raw) {
			continue
		}
		kept = append(kept, item)
		snapshot, err = mergeProcessing(snapshot, raw)
		if err != nil {
			return result, processing.ErrDenied
		}
	}
	evidence = kept
	activations, err := selection.Select(queries, candidates, store.selectionRanker, store.selectionPolicy)
	if err != nil {
		return result, fmt.Errorf("select MemoryContext: %w", err)
	}
	if err := validateSelectedMemoryRefs(request.Constitution, activations, evidence); err != nil {
		return result, err
	}
	result = memorySelection{value: buildMemoryContext(memoryContextRef(memoryRequestHash(request)), request, activations, candidates, evidence), activations: activations, evidence: evidence}
	result.value.Processing = snapshot
	return result, nil
}
