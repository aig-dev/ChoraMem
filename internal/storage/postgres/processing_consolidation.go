package postgres

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/aig-dev/ChoraMem/internal/core/consolidation"
	controlservice "github.com/aig-dev/ChoraMem/internal/core/processing"
	"github.com/aig-dev/ChoraMem/memoryindex"
	"github.com/aig-dev/ChoraMem/processing"
	"github.com/jackc/pgx/v5"
	"slices"
)

func (store *Store) qualifyProcessing(ctx context.Context, tenant string, purpose processing.Purpose, snapshot *processing.Snapshot) error {
	return controlservice.NewService(store, nil, store.processingQualifier).Check(ctx, tenant, purpose, snapshot)
}
func loadConsolidationProcessing(ctx context.Context, q processingQuerier, owner ownerScope, window consolidation.Window, locked bool) (*processing.Snapshot, error) {
	var data []byte
	var episodes, outcomes []string
	var completed, frozen bool
	sql := `SELECT processing_snapshot,episode_refs,outcome_event_refs,completed_at IS NOT NULL,window_hash IS NOT NULL FROM consolidation_jobs
 WHERE tenant_ref=$1 AND scope_kind=$2 AND agent_ref=$3 AND relationship_ref=$4 AND job_ref=$5`
	if locked {
		sql += " FOR UPDATE"
	}
	err := q.QueryRow(ctx, sql, owner.TenantRef, owner.Kind, owner.AgentRef, owner.RelationshipRef, window.JobRef).Scan(&data, &episodes, &outcomes, &completed, &frozen)
	if errors.Is(err, pgx.ErrNoRows) {
		// Internal legacy/manual windows remain valid only before enrollment.
		return nil, checkProcessingQuery(ctx, q, owner.TenantRef, nil, locked)
	}
	if err != nil {
		return nil, storageError("load consolidation processing", err)
	}
	if !slices.Equal(episodes, window.EpisodeRefs) || !slices.Equal(outcomes, window.OutcomeEventRefs) || !frozen {
		return nil, consolidation.ErrWindowConflict
	}
	if completed {
		return nil, processing.ErrDenied
	}
	return decodeProcessing(data)
}

// Persist every dependency before the first attempt that consumes it. A retry
// may add inputs but cannot remove dependencies or replace a stored generation.
func (store *Store) freezeConsolidationProcessing(ctx context.Context, owner ownerScope, window consolidation.Window, snapshot *processing.Snapshot) error {
	if snapshot == nil {
		return store.requireLegacyProcessing(ctx, owner.TenantRef)
	}
	tx, err := store.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return storageError("begin consolidation qualification", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err := lockProcessingSnapshot(ctx, tx, owner.TenantRef, snapshot); err != nil {
		return err
	}
	current, err := loadConsolidationProcessing(ctx, tx, owner, window, true)
	if err != nil {
		return err
	}
	combined, err := mergeProcessing(current, snapshot)
	if err != nil {
		return processing.ErrDenied
	}
	if !processing.EqualSnapshots(combined, snapshot) {
		return consolidation.ErrWindowStale
	}
	if err := requireProcessingLocked(ctx, tx, owner.TenantRef, snapshot); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `UPDATE consolidation_jobs SET processing_snapshot=$2 WHERE job_ref=$1`, window.JobRef, processingJSON(snapshot)); err != nil {
		return storageError("freeze consolidation dependency closure", err)
	}
	if err := tx.Commit(ctx); err != nil {
		return storageError("commit consolidation qualification", err)
	}
	return nil
}

// optionalHistory scopes exclusions to historical hints. The current
// window, earlier attempts and the durable snapshots are never rewritten.
type optionalHistory struct {
	consolidationQuerier
	inputs controlservice.OptionalInputs
}

func historySnapshot(q processingQuerier, key string, snapshot *processing.Snapshot, err error) (*processing.Snapshot, error) {
	if err != nil {
		return nil, err
	}
	if h, ok := q.(optionalHistory); ok && !h.inputs.Include(key, snapshot) {
		return nil, processing.ErrDenied
	}
	return snapshot, nil
}

// Completed versions keep immutable source identity, rather than the creator's
// grant. A new operation resolves current grants; old attempt snapshots never do.
func versionProcessing(ctx context.Context, q processingQuerier, owner ownerScope, kind memoryindex.Kind, ref string) (*processing.Snapshot, error) {
	if _, enrolled, err := readProcessingControl(ctx, q, owner.TenantRef, false); err != nil {
		return nil, err
	} else if !enrolled {
		return nil, nil
	}
	table, key, parent, parentKey := "recollection_versions", "recollection_version_ref", "recollections", "recollection_ref"
	if kind == memoryindex.KindDisposition {
		table, key, parent, parentKey = "seed_versions", "seed_version_ref", "disposition_seeds", "seed_ref"
	} else if kind != memoryindex.KindRecollection {
		return nil, processing.ErrInvalidSnapshot
	}
	var data []byte
	err := q.QueryRow(ctx, `SELECT version.processing_sources FROM `+table+` AS version JOIN `+parent+` AS owner
 ON owner.tenant_ref=version.tenant_ref AND owner.`+parentKey+`=version.`+parentKey+`
 WHERE version.tenant_ref=$1 AND owner.scope_kind=$2 AND owner.agent_ref=$3 AND owner.relationship_ref=$4 AND version.`+key+`=$5 AND version.status='active'`, owner.TenantRef, owner.Kind, owner.AgentRef, owner.RelationshipRef, ref).Scan(&data)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, processing.ErrDenied
	}
	if err != nil {
		return nil, storageError("read completed Memory provenance", err)
	}
	if len(data) == 0 {
		return nil, processing.ErrContextRequired
	}
	var sources []processing.Source
	if err := json.Unmarshal(data, &sources); err != nil {
		return nil, storageError("decode completed Memory provenance", err)
	}
	value, err := currentSourceProcessing(ctx, q, owner.TenantRef, sources)
	return historySnapshot(q, string(kind)+":"+ref, value, err)
}
func currentSourceProcessing(ctx context.Context, q processingQuerier, tenant string, sources []processing.Source) (*processing.Snapshot, error) {
	normalized, err := processing.NormalizeSources(sources)
	if err != nil {
		return nil, err
	}
	if len(normalized) == 0 {
		return nil, processing.ErrContextRequired
	}
	controllers := map[string]struct{}{tenant: {}}
	for _, source := range normalized {
		controllers[source.ControllerRef] = struct{}{}
	}
	value := processing.Snapshot{RequesterRef: tenant, Sources: normalized}
	for ref := range controllers {
		state, found, err := readProcessingControl(ctx, q, ref, false)
		if err != nil {
			return nil, err
		}
		if !found || !state.Enabled || state.AppliedGeneration != state.Generation {
			return nil, processing.ErrDenied
		}
		value.Grants = append(value.Grants, processing.Grant{ControllerRef: ref, Generation: state.Generation})
	}
	result, err := processing.Normalize(value)
	if err != nil {
		return nil, err
	}
	return &result, nil
}
func workerProcessing(ctx context.Context, q consolidationQuerier, owner ownerScope, base *processing.Snapshot, request consolidation.WorkerRequest, dispositions []activeDisposition, targets map[string]*feedbackTarget) (*processing.Snapshot, error) {
	if base == nil {
		return nil, checkProcessingQuery(ctx, q, owner.TenantRef, nil, false)
	}
	result := base
	appendSnapshot := func(next *processing.Snapshot, err error) error {
		if err != nil {
			return err
		}
		result, err = mergeProcessing(result, next)
		if err != nil {
			return processing.ErrDenied
		}
		return nil
	}
	if request.Evidence == nil {
		return nil, processing.ErrInvalidSnapshot
	}
	for _, episode := range request.Evidence.Episodes {
		_, actualOwner, err := loadConsolidationEpisodes(ctx, q, []string{episode.EpisodeRef})
		if err != nil {
			return nil, err
		}
		if actualOwner.TenantRef != owner.TenantRef {
			return nil, processing.ErrDenied
		}
		if err := appendSnapshot(episodeProcessing(ctx, q, actualOwner, []string{episode.EpisodeRef})); err != nil {
			return nil, err
		}
	}
	for _, outcome := range request.Evidence.Outcomes {
		if err := appendSnapshot(outcomeProcessing(ctx, q, owner, outcome.OutcomeRef)); err != nil {
			return nil, err
		}
	}
	for _, memory := range request.Evidence.Recollections {
		if err := appendSnapshot(versionProcessing(ctx, q, owner, memoryindex.KindRecollection, memory.VersionRef)); err != nil {
			return nil, err
		}
	}
	for _, memory := range dispositions {
		if err := appendSnapshot(versionProcessing(ctx, q, memory.Owner, memoryindex.KindDisposition, memory.VersionRef)); err != nil {
			return nil, err
		}
	}
	for _, target := range targets {
		if err := appendSnapshot(versionProcessing(ctx, q, target.Owner, memoryindex.KindDisposition, target.VersionRef)); err != nil {
			return nil, err
		}
	}
	return result, nil
}
func persistVersionSources(ctx context.Context, tx pgx.Tx, tenant string, kind memoryindex.Kind, ref string, snapshot *processing.Snapshot) error {
	if snapshot == nil {
		return nil
	}
	table, key := "recollection_versions", "recollection_version_ref"
	if kind == memoryindex.KindDisposition {
		table, key = "seed_versions", "seed_version_ref"
	}
	data, _ := json.Marshal(snapshot.Sources)
	if _, err := tx.Exec(ctx, `UPDATE `+table+` SET processing_sources=$3 WHERE tenant_ref=$1 AND `+key+`=$2 AND processing_sources IS NULL`, tenant, ref, string(data)); err != nil {
		return storageError("freeze completed Memory provenance", err)
	}
	return nil
}
func eligibleDispositionInputs(ctx context.Context, q consolidationQuerier, values []activeDisposition) ([]activeDisposition, error) {
	result := make([]activeDisposition, 0, len(values))
	for _, value := range values {
		if _, err := versionProcessing(ctx, q, value.Owner, memoryindex.KindDisposition, value.VersionRef); deniedProcessing(err) {
			continue
		} else if err != nil {
			return nil, err
		}
		result = append(result, value)
	}
	return result, nil
}
func eligibleRecollectionInputs(ctx context.Context, q consolidationQuerier, values []activeRecollection) ([]activeRecollection, error) {
	result := make([]activeRecollection, 0, len(values))
	for _, value := range values {
		if _, err := versionProcessing(ctx, q, value.Owner, memoryindex.KindRecollection, value.VersionRef); deniedProcessing(err) {
			continue
		} else if err != nil {
			return nil, err
		}
		result = append(result, value)
	}
	return result, nil
}
func filterFeedbackProcessing(ctx context.Context, q consolidationQuerier, targets map[string]*feedbackTarget) error {
	for ref, target := range targets {
		if _, err := versionProcessing(ctx, q, target.Owner, memoryindex.KindDisposition, ref); deniedProcessing(err) {
			delete(targets, ref)
			continue
		} else if err != nil {
			return err
		}
		if len(target.Episodes) == 0 {
			continue
		}
		for anchor := range target.AnchorEvidence {
			if _, err := episodeProcessing(ctx, q, target.Owner, []string{anchor}); deniedProcessing(err) {
				// Current direct correction does not consume historical raw anchors.
				target.Episodes = nil
				target.Receipts = nil
				target.Outcomes = nil
				target.OutcomeEpisodes = nil
				if len(target.DirectEpisodes) == 0 {
					delete(targets, ref)
				}
				break
			} else if err != nil {
				return err
			}
		}
	}
	return nil
}
