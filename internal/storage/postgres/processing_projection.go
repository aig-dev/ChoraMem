package postgres

import (
	"context"
	"errors"
	"github.com/aig-dev/ChoraMem/memoryindex"
	"github.com/aig-dev/ChoraMem/processing"
	"github.com/jackc/pgx/v5"
)

func documentProcessing(ctx context.Context, q consolidationQuerier, owner ownerScope, kind memoryindex.Kind, ref string) (*processing.Snapshot, error) {
	if kind == memoryindex.KindEpisode {
		return episodeProcessing(ctx, q, owner, []string{ref})
	}
	return versionProcessing(ctx, q, owner, kind, ref)
}
func projectionProcessing(ctx context.Context, q consolidationQuerier, owner ownerScope, operation memoryindex.Operation) (*processing.Snapshot, error) {
	current, err := documentProcessing(ctx, q, owner, operation.Kind, operation.Ref)
	if err != nil {
		return nil, err
	}
	if operation.ID == "" {
		return current, nil
	} // Independent rebuild is a new operation.
	var data []byte
	err = q.QueryRow(ctx, `SELECT processing_snapshot FROM memory_index_operations
 WHERE operation_id=$1 AND stream_ref=$2 AND stream_sequence=$3 AND operation_kind=$4 AND document_kind=$5 AND document_ref=$6
 AND tenant_ref=$7 AND agent_ref=$8 AND relationship_ref=$9`, operation.ID, operation.StreamRef, operation.Sequence, operation.Action, operation.Kind, operation.Ref,
		operation.Scope.TenantRef, operation.Scope.AgentRef, operation.Scope.RelationshipRef).Scan(&data)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, processing.ErrDenied
	}
	if err != nil {
		return nil, storageError("read projection processing", err)
	}
	frozen, err := decodeProcessing(data)
	if err != nil {
		return nil, err
	}
	combined, err := mergeProcessing(frozen, current)
	// An older Episode projection cannot silently consume a later linked source.
	// The typed-link transaction owns a newer projection for that expanded input.
	if err != nil || !processing.EqualSnapshots(combined, frozen) {
		return nil, processing.ErrDenied
	}
	if err := checkProcessingQuery(ctx, q, owner.TenantRef, frozen, false); err != nil {
		return nil, err
	}
	return frozen, nil
}
