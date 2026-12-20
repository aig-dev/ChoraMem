package postgres

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"github.com/aig-dev/ChoraMem/internal/core/ledger"
	processingservice "github.com/aig-dev/ChoraMem/internal/core/processing"
	"github.com/aig-dev/ChoraMem/processing"
	"github.com/jackc/pgx/v5"
)

func WithProcessingQualifier(qualifier processingservice.Qualifier) Option {
	return func(store *Store) { store.processingQualifier = qualifier }
}

// The source read and external source-authority call finish before any write
// transaction begins. Existing immutable source reuse adds facts, not admission.
func (store *Store) prepareSourceAdmission(ctx context.Context, event ledger.SourceEvent) error {
	found, err := matchImmutableSource(ctx, store.pool, event)
	if err != nil || found {
		return err
	}
	if event.Processing == nil {
		return nil
	}
	return processingservice.NewService(store, nil, store.processingQualifier).Check(ctx, event.Scope.TenantRef, processing.PurposeSourceAdmission, event.Processing)
}
func matchImmutableSource(ctx context.Context, q processingQuerier, event ledger.SourceEvent) (bool, error) {
	stored := ledger.SourceEvent{Scope: event.Scope, Ref: event.Ref}
	var sources, admission []byte
	err := q.QueryRow(ctx, `SELECT actor_kind,actor_ref,source_text,constitution_ref,constitution_text,processing_sources,processing_admission FROM source_events WHERE tenant_ref=$1 AND scope_kind=$2 AND agent_ref=$3 AND relationship_ref=$4 AND session_ref=$5 AND source_ref=$6`, event.Scope.TenantRef, event.Scope.Kind, event.Scope.AgentRef, event.Scope.RelationshipRef, event.Scope.SessionRef, event.Ref).Scan(&stored.ActorKind, &stored.ActorRef, &stored.Text, &stored.Constitution.MemoryRef, &stored.Constitution.Text, &sources, &admission)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, storageError("read source processing", err)
	}
	if len(sources) > 0 {
		if err := json.Unmarshal(sources, &stored.Provenance); err != nil {
			return false, storageError("decode source provenance", err)
		}
	}
	if len(admission) > 0 {
		if err := json.Unmarshal(admission, &stored.Processing); err != nil {
			return false, storageError("decode source admission", err)
		}
	}
	stored, err = ledger.NormalizeSource(stored)
	if err != nil {
		return false, storageError("validate stored source processing", err)
	}
	if !ledger.SameSource(stored, event) {
		return false, ledger.ErrSourceEventConflict
	}
	return true, nil
}
func sourceProvenanceJSON(event ledger.SourceEvent) any {
	if len(event.Provenance) == 0 {
		return nil
	}
	data, _ := json.Marshal(event.Provenance)
	return string(data)
}
func sourceAdmissionJSON(event ledger.SourceEvent) any {
	if event.Processing == nil {
		return nil
	}
	data, _ := json.Marshal(event.Processing)
	return string(data)
}
func sourceProcessingHashFields(event ledger.SourceEvent) []string {
	if event.Processing == nil && len(event.Provenance) == 0 {
		return nil
	}
	provenance, _ := json.Marshal(event.Provenance)
	admission, _ := json.Marshal(event.Processing)
	return []string{"source-processing.v1", string(provenance), string(admission)}
}
func loadObserveReceipt(ctx context.Context, q processingQuerier, key string, event ledger.SourceEvent, hash [sha256.Size]byte) (ledger.ObserveReceipt, bool, error) {
	var receipt ledger.ObserveReceipt
	var stored []byte
	err := q.QueryRow(ctx, `SELECT request_hash,source_event_ref,episode_ref FROM request_receipts WHERE tenant_ref=$1 AND idempotency_key=$2`, event.Scope.TenantRef, key).Scan(&stored, &receipt.SourceEventRef, &receipt.EpisodeRef)
	if errors.Is(err, pgx.ErrNoRows) {
		return receipt, false, nil
	}
	if err != nil {
		return ledger.ObserveReceipt{}, false, storageError("read source receipt", err)
	}
	if !bytes.Equal(stored, hash[:]) {
		return ledger.ObserveReceipt{}, false, ledger.ErrIdempotencyConflict
	}
	return receipt, true, nil
}

// Acquire every controller before any run, owner, job or source mutation lock.
func lockProcessingSnapshot(ctx context.Context, tx pgx.Tx, tenant string, input *processing.Snapshot) error {
	if input == nil {
		if err := lockProcessingController(ctx, tx, tenant); err != nil {
			return err
		}
		// Raw intake may store ordinary facts without processing permission.
		// Retirement is the only control state that also blocks this path.
		_, _, err := readProcessingControl(ctx, tx, tenant, true)
		return err
	}
	value, err := processing.Normalize(*input)
	if err != nil {
		return err
	}
	if value.RequesterRef != tenant {
		return processing.ErrInvalidSnapshot
	}
	for _, g := range value.Grants {
		if err := lockProcessingController(ctx, tx, g.ControllerRef); err != nil {
			return err
		}
	}
	_, _, err = readProcessingControl(ctx, tx, tenant, true)
	return err
}

// Caller holds the complete sorted controller lock set. Locking reads also
// avoid stale MySQL snapshots after waiting for a controller's named lock.
func requireProcessingLocked(ctx context.Context, tx pgx.Tx, tenant string, input *processing.Snapshot) error {
	if input == nil {
		return requireLegacyProcessingLocked(ctx, tx, tenant)
	}
	value, err := processing.Normalize(*input)
	if err != nil {
		return err
	}
	if value.RequesterRef != tenant {
		return processing.ErrInvalidSnapshot
	}
	for _, grant := range value.Grants {
		state, found, err := readProcessingControl(ctx, tx, grant.ControllerRef, true)
		if err != nil {
			return err
		}
		if !found || !state.Enabled || state.Generation != grant.Generation || state.AppliedGeneration != grant.Generation {
			return processing.ErrDenied
		}
	}
	return nil
}
