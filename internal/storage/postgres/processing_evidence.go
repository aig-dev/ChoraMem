package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/aig-dev/ChoraMem/internal/core/consolidation"
	"github.com/aig-dev/ChoraMem/processing"
)

func processingJSON(snapshot *processing.Snapshot) any {
	if snapshot == nil {
		return nil
	}
	data, _ := json.Marshal(snapshot)
	return string(data)
}
func decodeProcessing(data []byte) (*processing.Snapshot, error) {
	if len(data) == 0 {
		return nil, nil
	}
	var value processing.Snapshot
	if err := json.Unmarshal(data, &value); err != nil {
		return nil, storageError("decode durable processing snapshot", err)
	}
	normalized, err := processing.Normalize(value)
	if err != nil {
		return nil, storageError("validate durable processing snapshot", err)
	}
	return &normalized, nil
}
func mergeProcessing(left, right *processing.Snapshot) (*processing.Snapshot, error) {
	if left == nil && right == nil {
		return nil, nil
	}
	if left == nil || right == nil {
		return nil, processing.ErrContextRequired
	}
	merged, err := processing.Merge(*left, *right)
	if err != nil {
		return nil, err
	}
	return &merged, nil
}
func deniedProcessing(err error) bool {
	return errors.Is(err, processing.ErrContextRequired) || errors.Is(err, processing.ErrDenied)
}

// These reads do not call the source authority. They only decide whether raw
// evidence may join a queue. Each external attempt must qualify again outside
// the transaction; publication uses the locked form of this check.
func checkProcessingQuery(ctx context.Context, q processingQuerier, tenant string, input *processing.Snapshot, locked bool) error {
	if input == nil {
		_, enrolled, err := readProcessingControl(ctx, q, tenant, locked)
		if err != nil {
			return err
		}
		if enrolled {
			return processing.ErrContextRequired
		}
		return nil
	}
	value, err := processing.Normalize(*input)
	if err != nil {
		return err
	}
	if value.RequesterRef != tenant {
		return processing.ErrInvalidSnapshot
	}
	for _, g := range value.Grants {
		state, found, err := readProcessingControl(ctx, q, g.ControllerRef, locked)
		if err != nil {
			return err
		}
		if !found || !state.Enabled || state.Generation != g.Generation || state.AppliedGeneration != g.Generation {
			return processing.ErrDenied
		}
	}
	return nil
}

// The whole linked Episode is raw input, so any missing original admission
// makes it ineligible. Ordinary facts still persist. Completed memories have
// a separate path that resolves current generations from immutable provenance.
func episodeProcessing(ctx context.Context, q consolidationQuerier, owner ownerScope, refs []string) (*processing.Snapshot, error) {
	if _, enrolled, err := readProcessingControl(ctx, q, owner.TenantRef, false); err != nil {
		return nil, err
	} else if !enrolled {
		return nil, nil
	}
	var result *processing.Snapshot
	for _, ref := range refs {
		rows, err := q.Query(ctx, `SELECT source.processing_admission
   FROM episodes AS episode
   JOIN episode_links AS link ON link.tenant_ref=episode.tenant_ref AND link.episode_ref=episode.episode_ref
   JOIN source_events AS source ON source.tenant_ref=link.tenant_ref AND source.scope_kind=link.scope_kind
    AND source.agent_ref=link.agent_ref AND source.relationship_ref=link.relationship_ref
    AND source.session_ref=link.session_ref AND source.source_ref=link.source_event_ref
   WHERE episode.tenant_ref=$1 AND episode.scope_kind=$2 AND episode.agent_ref=$3 AND episode.relationship_ref=$4 AND episode.episode_ref=$5
   ORDER BY link.role,link.source_event_ref`, owner.TenantRef, owner.Kind, owner.AgentRef, owner.RelationshipRef, ref)
		if err != nil {
			return nil, storageError("load Episode raw admission", err)
		}
		count := 0
		for rows.Next() {
			var data []byte
			if err := rows.Scan(&data); err != nil {
				rows.Close()
				return nil, storageError("scan Episode raw admission", err)
			}
			snapshot, err := decodeProcessing(data)
			if err != nil {
				rows.Close()
				return nil, err
			}
			if snapshot == nil {
				rows.Close()
				return nil, processing.ErrContextRequired
			}
			if snapshot.RequesterRef != owner.TenantRef {
				rows.Close()
				return nil, processing.ErrInvalidSnapshot
			}
			if result == nil {
				result = snapshot
			} else {
				result, err = mergeProcessing(result, snapshot)
				if err != nil {
					rows.Close()
					return nil, processing.ErrDenied
				}
			}
			count++
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return nil, storageError("iterate Episode raw admission", err)
		}
		if count == 0 {
			return nil, consolidation.ErrInvalidWindow
		}
	}
	if err := checkProcessingQuery(ctx, q, owner.TenantRef, result, false); err != nil {
		return nil, err
	}
	if len(refs) == 1 {
		return historySnapshot(q, "episode:"+refs[0], result, nil)
	}
	return result, nil
}
func outcomeProcessing(ctx context.Context, q processingQuerier, owner ownerScope, ref string) (*processing.Snapshot, error) {
	if _, enrolled, err := readProcessingControl(ctx, q, owner.TenantRef, false); err != nil {
		return nil, err
	} else if !enrolled {
		return nil, nil
	}
	var data []byte
	err := q.QueryRow(ctx, `SELECT source.processing_admission FROM outcome_events AS outcome
 JOIN source_events AS source ON source.tenant_ref=outcome.tenant_ref AND source.scope_kind=outcome.scope_kind
  AND source.agent_ref=outcome.agent_ref AND source.relationship_ref=outcome.relationship_ref
  AND source.session_ref=outcome.session_ref AND source.source_ref=outcome.source_event_ref
 WHERE outcome.tenant_ref=$1 AND outcome.scope_kind=$2 AND outcome.agent_ref=$3 AND outcome.relationship_ref=$4 AND outcome.outcome_event_ref=$5`, owner.TenantRef, owner.Kind, owner.AgentRef, owner.RelationshipRef, ref).Scan(&data)
	if err != nil {
		return nil, storageError("load Outcome raw admission", err)
	}
	result, err := decodeProcessing(data)
	if err != nil {
		return nil, err
	}
	if err := checkProcessingQuery(ctx, q, owner.TenantRef, result, false); err != nil {
		return nil, err
	}
	return historySnapshot(q, "outcome:"+ref, result, nil)
}
func windowProcessing(ctx context.Context, q consolidationQuerier, owner ownerScope, episodes, outcomes []string) (*processing.Snapshot, error) {
	result, err := episodeProcessing(ctx, q, owner, episodes)
	if err != nil {
		return nil, err
	}
	for _, ref := range outcomes {
		next, err := outcomeProcessing(ctx, q, owner, ref)
		if err != nil {
			return nil, err
		}
		result, err = mergeProcessing(result, next)
		if err != nil {
			return nil, processing.ErrDenied
		}
	}
	return result, nil
}
