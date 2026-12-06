package mysql

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"github.com/aig-dev/ChoraMem/processing"
	"slices"
	"time"

	"github.com/aig-dev/ChoraMem/internal/core/ledger"
	"github.com/aig-dev/ChoraMem/internal/scheduler"
)

// enqueueConsolidationEvidence joins newly durable evidence to the sole
// collecting Job for its long-term owner. It must run in the same transaction
// as the intake write so a crash can lose neither both nor one.
func enqueueConsolidationEvidence(ctx context.Context, tx *transaction, scope ledger.Scope, episodeRefs, outcomeRefs []string) error {
	if len(episodeRefs) == 0 {
		return nil
	}
	owner := ownerScope{Kind: scope.Kind, TenantRef: scope.TenantRef, AgentRef: scope.AgentRef, RelationshipRef: scope.RelationshipRef}
	admitted, err := episodeProcessing(ctx, tx, owner, episodeRefs)
	if deniedProcessing(err) {
		return nil
	}
	if err != nil {
		return err
	}
	// An unadmitted Outcome remains a fact; it cannot join otherwise eligible work.
	eligibleOutcomes := make([]string, 0, len(outcomeRefs))
	for _, ref := range outcomeRefs {
		value, err := outcomeProcessing(ctx, tx, owner, ref)
		if deniedProcessing(err) {
			continue
		}
		if err != nil {
			return err
		}
		combined, err := mergeProcessing(admitted, value)
		if err != nil {
			continue
		}
		admitted = combined
		eligibleOutcomes = append(eligibleOutcomes, ref)
	}
	// Normal intake and lease share the controller lock. Still tolerate a row
	// frozen by an already-running consumer: after a conflict, a fresh locking
	// read must join the new remainder instead of aborting the ordinary fact.
	for {
		var jobRef string
		var storedEpisodes, storedOutcomes []string
		var data []byte
		err = tx.QueryRow(ctx, `SELECT job_ref,episode_refs,outcome_event_refs,processing_snapshot FROM consolidation_jobs
 WHERE tenant_ref=$1 AND scope_kind=$2 AND agent_ref=$3 AND relationship_ref=$4
 AND window_hash IS NULL AND completed_at IS NULL FOR UPDATE`, owner.TenantRef, owner.Kind, owner.AgentRef, owner.RelationshipRef).Scan(&jobRef, &storedEpisodes, &storedOutcomes, &data)
		if err != nil && !errors.Is(err, errNoRows) {
			return storageError("load collecting consolidation Job", err)
		}
		if err == nil {
			stored, err := decodeProcessing(data)
			if err != nil {
				return err
			}
			err = checkProcessingQuery(ctx, tx, owner.TenantRef, stored, false)
			if deniedProcessing(err) {
				if err := retireConsolidationJob(ctx, tx, jobRef); err != nil {
					return err
				}
				jobRef = ""
			} else if err != nil {
				return err
			} else {
				combined, err := mergeProcessing(stored, admitted)
				if err != nil {
					// Bounded metadata or incompatible raw generations cannot be refreshed.
					// Seal the old collection and let the normal lease check decide its fate.
					hash := consolidationQueueWindowHash(owner, storedEpisodes, storedOutcomes)
					if _, err := tx.Exec(ctx, `UPDATE consolidation_jobs SET window_hash=$2,updated_at=CURRENT_TIMESTAMP(6) WHERE job_ref=$1`, jobRef, hash[:]); err != nil {
						return storageError("seal consolidation collection", err)
					}
					jobRef = ""
				} else {
					mergedEpisodes, epChanged := appendUniqueRefs(storedEpisodes, episodeRefs)
					mergedOutcomes, outChanged := appendUniqueRefs(storedOutcomes, eligibleOutcomes)
					if mergedOutcomes == nil {
						mergedOutcomes = []string{}
					}
					if !epChanged && !outChanged && processing.EqualSnapshots(stored, combined) {
						return nil
					}
					if _, err := tx.Exec(ctx, `UPDATE consolidation_jobs SET episode_refs=$2,outcome_event_refs=$3,processing_snapshot=$4,not_before=CURRENT_TIMESTAMP(6),updated_at=CURRENT_TIMESTAMP(6) WHERE job_ref=$1`, jobRef, mergedEpisodes, mergedOutcomes, processingJSON(combined)); err != nil {
						return storageError("extend collecting consolidation Job", err)
					}
					return nil
				}
			}
		}
		jobRef, err = randomStableRef("consolidation-job")
		if err != nil {
			return err
		}
		tag, err := tx.Exec(ctx, `INSERT INTO consolidation_jobs (job_ref,tenant_ref,scope_kind,agent_ref,relationship_ref,episode_refs,outcome_event_refs,processing_snapshot) VALUES ($1,$2,$3,$4,$5,$6,$7,$8) ON DUPLICATE KEY UPDATE job_ref=consolidation_jobs.job_ref`, jobRef, owner.TenantRef, owner.Kind, owner.AgentRef, owner.RelationshipRef, episodeRefs, eligibleOutcomes, processingJSON(admitted))
		if err != nil {
			return storageError("create collecting consolidation Job", err)
		}
		if tag.RowsAffected() == 1 {
			return nil
		}
	}
}

func retireConsolidationJob(ctx context.Context, tx *transaction, ref string) error {
	if _, err := tx.Exec(ctx, `UPDATE consolidation_jobs SET completed_at=CURRENT_TIMESTAMP(6),lease_token='',lease_until=NULL,updated_at=CURRENT_TIMESTAMP(6) WHERE job_ref=$1 AND completed_at IS NULL`, ref); err != nil {
		return storageError("retire obsolete consolidation Job", err)
	}
	return nil
}

func enqueueEpisodeState(ctx context.Context, tx *transaction, scope ledger.Scope, episodeRef string) error {
	if episodeRef == "" {
		return nil
	}
	rows, err := tx.Query(ctx, `
		SELECT outcome_event_ref
		FROM outcome_events
		WHERE tenant_ref = $1
		  AND scope_kind = $2
		  AND agent_ref = $3
		  AND relationship_ref = $4
		  AND episode_ref = $5
		ORDER BY outcome_event_ref
	`, scope.TenantRef, scope.Kind, scope.AgentRef, scope.RelationshipRef, episodeRef)
	if err != nil {
		return storageError("load queued Episode Outcomes", err)
	}
	defer rows.Close()
	var outcomes []string
	for rows.Next() {
		var ref string
		if err := rows.Scan(&ref); err != nil {
			return storageError("scan queued Episode Outcome", err)
		}
		outcomes = append(outcomes, ref)
	}
	if err := rows.Err(); err != nil {
		return storageError("iterate queued Episode Outcomes", err)
	}
	return enqueueConsolidationEvidence(ctx, tx, scope, []string{episodeRef}, outcomes)
}

func enqueueRunEpisodes(ctx context.Context, tx *transaction, scope ledger.Scope, runRef string) error {
	rows, err := tx.Query(ctx, `
		SELECT episode_ref
		FROM episodes
		WHERE tenant_ref = $1
		  AND scope_kind = $2
		  AND agent_ref = $3
		  AND relationship_ref = $4
		  AND session_ref = $5
		  AND run_ref = $6
		ORDER BY source_group_ref
	`, scope.TenantRef, scope.Kind, scope.AgentRef, scope.RelationshipRef,
		scope.SessionRef, runRef)
	if err != nil {
		return storageError("load delivered run Episodes", err)
	}
	defer rows.Close()
	var refs []string
	for rows.Next() {
		var ref string
		if err := rows.Scan(&ref); err != nil {
			return storageError("scan delivered run Episode", err)
		}
		refs = append(refs, ref)
	}
	if err := rows.Err(); err != nil {
		return storageError("iterate delivered run Episodes", err)
	}
	for _, ref := range refs {
		if err := enqueueEpisodeState(ctx, tx, scope, ref); err != nil {
			return err
		}
	}
	return nil
}

// LeaseConsolidationJob freezes and leases one ready window. Frozen retries
// keep the same refs and hash. One complete Episode becomes eligible after
// quiet time; source-only intake never enters the collecting queue.
func (store *Store) LeaseConsolidationJob(ctx context.Context, request scheduler.LeaseRequest) (scheduler.Job, bool, error) {
	if request.MaxEpisodes < 2 || request.Overlap < 0 || request.LeaseUntil.IsZero() {
		return scheduler.Job{}, false, errors.New("invalid consolidation lease request")
	}
	// Discovery is unlocked. Lock all controllers before the Job, then re-read
	// its immutable inputs. Never invert intake's controller -> Job lock order.
	var after int64
	for attempt := 0; attempt < 64; {
		candidate, found, err := readConsolidationCandidate(ctx, store.pool, request, after, "", false)
		if err != nil || !found {
			return scheduler.Job{}, false, err
		}
		after = candidate.order
		checkErr := checkProcessingQuery(ctx, store.pool, candidate.owner.TenantRef, candidate.processing, false)
		if checkErr != nil && !deniedProcessing(checkErr) {
			return scheduler.Job{}, false, checkErr
		}
		if checkErr == nil && !candidate.ready {
			continue
		}
		attempt++
		planned := candidate
		var remainderEpisodes, remainderOutcomes []string
		locks := candidate.processing
		if checkErr == nil && candidate.windowHash == nil {
			planned, remainderEpisodes, remainderOutcomes, err = planConsolidationWindow(ctx, store.pool, candidate, request)
			if err != nil && !deniedProcessing(err) {
				return scheduler.Job{}, false, err
			}
			checkErr = err
			if err == nil {
				locks, err = mergeProcessing(locks, planned.processing)
				if err != nil {
					return scheduler.Job{}, false, err
				}
			}
		}
		job, found, retry, err := store.leaseConsolidationCandidate(ctx, request, candidate, planned, locks, remainderEpisodes, remainderOutcomes)
		if err != nil || found {
			return job, found, err
		}
		if retry {
			after = 0
		}
	}
	return scheduler.Job{}, false, nil
}

type consolidationCandidate struct {
	job        scheduler.Job
	owner      ownerScope
	order      int64
	ready      bool
	windowHash []byte
	processing *processing.Snapshot
}

func readConsolidationCandidate(ctx context.Context, q consolidationQuerier, request scheduler.LeaseRequest, after int64, ref string, locked bool) (consolidationCandidate, bool, error) {
	var candidate consolidationCandidate
	var data []byte
	sql := `SELECT job.job_ref,job.tenant_ref,job.scope_kind,job.agent_ref,job.relationship_ref,
 job.episode_refs,job.outcome_event_refs,job.window_hash,job.processing_snapshot,job.job_order,
 (job.not_before<=CURRENT_TIMESTAMP(6) AND (job.lease_until IS NULL OR job.lease_until<=CURRENT_TIMESTAMP(6))
  AND (job.window_hash IS NOT NULL OR ((job.updated_at<=$1 OR JSON_LENGTH(job.episode_refs)>=$2) AND JSON_LENGTH(job.episode_refs)>=1)))
 FROM consolidation_jobs AS job WHERE job.completed_at IS NULL
 AND NOT EXISTS (SELECT 1 FROM consolidation_jobs AS earlier WHERE earlier.tenant_ref=job.tenant_ref
  AND earlier.scope_kind=job.scope_kind AND earlier.agent_ref=job.agent_ref AND earlier.relationship_ref=job.relationship_ref
  AND earlier.completed_at IS NULL AND earlier.job_order<job.job_order)`
	args := []any{request.QuietBefore, request.MaxEpisodes}
	if ref != "" {
		sql += " AND job.job_ref=$3"
		args = append(args, ref)
	} else {
		sql += " AND job.job_order>$3"
		args = append(args, after)
	}
	sql += " ORDER BY job.job_order LIMIT 1"
	if locked {
		sql += " FOR UPDATE SKIP LOCKED"
	}
	err := q.QueryRow(ctx, sql, args...).Scan(&candidate.job.Ref, &candidate.owner.TenantRef, &candidate.owner.Kind, &candidate.owner.AgentRef, &candidate.owner.RelationshipRef,
		&candidate.job.EpisodeRefs, &candidate.job.OutcomeEventRefs, &candidate.windowHash, &data, &candidate.order, &candidate.ready)
	if errors.Is(err, errNoRows) {
		return candidate, false, nil
	}
	if err != nil {
		return candidate, false, storageError("read consolidation candidate", err)
	}
	candidate.processing, err = decodeProcessing(data)
	return candidate, true, err
}
func planConsolidationWindow(ctx context.Context, q consolidationQuerier, candidate consolidationCandidate, request scheduler.LeaseRequest) (consolidationCandidate, []string, []string, error) {
	planned := candidate
	overlap := request.Overlap
	if overlap >= request.MaxEpisodes {
		overlap = request.MaxEpisodes - 1
	}
	combined, overlapOutcomes, err := prependPreviousOverlap(ctx, q, candidate.owner, candidate.job.EpisodeRefs, overlap)
	if err != nil {
		return planned, nil, nil, err
	}
	planned.job.EpisodeRefs = append([]string(nil), combined...)
	if len(combined) > request.MaxEpisodes {
		planned.job.EpisodeRefs = planned.job.EpisodeRefs[:request.MaxEpisodes]
	}
	selected := refSet(planned.job.EpisodeRefs)
	var remaining []string
	for _, ref := range candidate.job.EpisodeRefs {
		if _, ok := selected[ref]; !ok {
			remaining = append(remaining, ref)
		}
	}
	candidateOutcomes, _ := appendUniqueRefs(overlapOutcomes, candidate.job.OutcomeEventRefs)
	var remainderOutcomes []string
	planned.job.OutcomeEventRefs, remainderOutcomes, err = partitionConsolidationOutcomes(ctx, q, candidate.owner, combined, candidateOutcomes, selected)
	if err != nil {
		return planned, nil, nil, err
	}
	planned.processing, err = windowProcessing(ctx, q, candidate.owner, planned.job.EpisodeRefs, planned.job.OutcomeEventRefs)
	if err != nil {
		return planned, nil, nil, err
	}
	hash := consolidationQueueWindowHash(candidate.owner, planned.job.EpisodeRefs, planned.job.OutcomeEventRefs)
	planned.windowHash = hash[:]
	return planned, remaining, remainderOutcomes, nil
}
func (store *Store) leaseConsolidationCandidate(ctx context.Context, request scheduler.LeaseRequest, candidate, planned consolidationCandidate, locks *processing.Snapshot, remainderEpisodes, remainderOutcomes []string) (scheduler.Job, bool, bool, error) {
	tx, err := store.pool.BeginTx(ctx, txOptions{})
	if err != nil {
		return scheduler.Job{}, false, false, storageError("begin consolidation Job lease", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err := lockProcessingSnapshot(ctx, tx, candidate.owner.TenantRef, locks); err != nil {
		return scheduler.Job{}, false, false, err
	}
	current, found, err := readConsolidationCandidate(ctx, tx, request, 0, candidate.job.Ref, true)
	if err != nil || !found {
		return scheduler.Job{}, false, false, err
	}
	if !slices.Equal(current.job.EpisodeRefs, candidate.job.EpisodeRefs) || !slices.Equal(current.job.OutcomeEventRefs, candidate.job.OutcomeEventRefs) || !bytes.Equal(current.windowHash, candidate.windowHash) || !processing.EqualSnapshots(current.processing, candidate.processing) {
		return scheduler.Job{}, false, true, nil
	}
	validation := requireProcessingLocked(ctx, tx, current.owner.TenantRef, current.processing)
	if validation == nil {
		// A new unadmitted link must not turn a formerly eligible Episode into AI input.
		_, validation = windowProcessing(ctx, tx, current.owner, current.job.EpisodeRefs, current.job.OutcomeEventRefs)
	}
	if deniedProcessing(validation) {
		if err := retireConsolidationJob(ctx, tx, current.job.Ref); err != nil {
			return scheduler.Job{}, false, false, err
		}
		if err := tx.Commit(ctx); err != nil {
			return scheduler.Job{}, false, false, storageError("commit obsolete Job retirement", err)
		}
		return scheduler.Job{}, false, true, nil
	}
	if validation != nil {
		return scheduler.Job{}, false, false, validation
	}
	if !current.ready {
		return scheduler.Job{}, false, false, nil
	}
	if current.windowHash == nil {
		again, _, _, err := planConsolidationWindow(ctx, tx, current, request)
		if err != nil {
			return scheduler.Job{}, false, false, err
		}
		if !slices.Equal(again.job.EpisodeRefs, planned.job.EpisodeRefs) || !slices.Equal(again.job.OutcomeEventRefs, planned.job.OutcomeEventRefs) || !processing.EqualSnapshots(again.processing, planned.processing) {
			return scheduler.Job{}, false, true, nil
		}
		if err := requireProcessingLocked(ctx, tx, current.owner.TenantRef, planned.processing); err != nil {
			return scheduler.Job{}, false, true, nil
		}
	} else {
		planned = current
	}
	job := planned.job
	job.LeaseToken, err = randomStableRef("lease")
	if err != nil {
		return scheduler.Job{}, false, false, err
	}
	if _, err := tx.Exec(ctx, `UPDATE consolidation_jobs SET episode_refs=$2,outcome_event_refs=$3,window_hash=$4,lease_token=$5,lease_until=$6,attempts=attempts+1,updated_at=CURRENT_TIMESTAMP(6),processing_snapshot=$7 WHERE job_ref=$1`, job.Ref, job.EpisodeRefs, job.OutcomeEventRefs, planned.windowHash, job.LeaseToken, request.LeaseUntil, processingJSON(planned.processing)); err != nil {
		return scheduler.Job{}, false, false, storageError("freeze and lease consolidation Job", err)
	}
	if len(remainderEpisodes) > 0 {
		remaining, err := windowProcessing(ctx, tx, current.owner, remainderEpisodes, remainderOutcomes)
		if err != nil {
			return scheduler.Job{}, false, false, err
		}
		ref, err := randomStableRef("consolidation-job")
		if err != nil {
			return scheduler.Job{}, false, false, err
		}
		if remainderOutcomes == nil {
			remainderOutcomes = []string{}
		}
		if _, err := tx.Exec(ctx, `INSERT INTO consolidation_jobs (job_ref,tenant_ref,scope_kind,agent_ref,relationship_ref,episode_refs,outcome_event_refs,processing_snapshot) VALUES ($1,$2,$3,$4,$5,$6,$7,$8)`, ref, current.owner.TenantRef, current.owner.Kind, current.owner.AgentRef, current.owner.RelationshipRef, remainderEpisodes, remainderOutcomes, processingJSON(remaining)); err != nil {
			return scheduler.Job{}, false, false, storageError("carry consolidation Job remainder", err)
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return scheduler.Job{}, false, false, storageError("commit consolidation Job lease", err)
	}
	return job, true, false, nil
}

// CompleteConsolidationJob acknowledges only the caller's live lease.
func (store *Store) CompleteConsolidationJob(ctx context.Context, jobRef, leaseToken string) error {
	tag, err := store.pool.Exec(ctx, `
		UPDATE consolidation_jobs
		SET completed_at = CURRENT_TIMESTAMP(6), lease_token = '', lease_until = NULL, updated_at = CURRENT_TIMESTAMP(6)
		WHERE job_ref = $1 AND lease_token = $2 AND completed_at IS NULL
	`, jobRef, leaseToken)
	if err != nil {
		return storageError("complete consolidation Job", err)
	}
	if tag.RowsAffected() != 1 {
		return scheduler.ErrLeaseLost
	}
	return nil
}

// RetryConsolidationJob releases the same frozen window after a failed call.
func (store *Store) RetryConsolidationJob(ctx context.Context, jobRef, leaseToken string, notBefore time.Time) error {
	tag, err := store.pool.Exec(ctx, `
		UPDATE consolidation_jobs
		SET not_before = $3, lease_token = '', lease_until = NULL, updated_at = CURRENT_TIMESTAMP(6)
		WHERE job_ref = $1 AND lease_token = $2 AND completed_at IS NULL
	`, jobRef, leaseToken, notBefore)
	if err != nil {
		return storageError("retry consolidation Job", err)
	}
	if tag.RowsAffected() != 1 {
		return scheduler.ErrLeaseLost
	}
	return nil
}

func prependPreviousOverlap(ctx context.Context, tx consolidationQuerier, owner ownerScope, current []string, limit int) ([]string, []string, error) {
	if limit <= 0 {
		return current, nil, nil
	}
	var previous, previousOutcomes []string
	err := tx.QueryRow(ctx, `
		SELECT episode_refs, outcome_event_refs
		FROM consolidation_jobs
		WHERE tenant_ref = $1
		  AND scope_kind = $2
		  AND agent_ref = $3
		  AND relationship_ref = $4
		  AND completed_at IS NOT NULL
		ORDER BY completed_at DESC, created_at DESC
		LIMIT 1
	`, owner.TenantRef, owner.Kind, owner.AgentRef, owner.RelationshipRef).Scan(&previous, &previousOutcomes)
	if errors.Is(err, errNoRows) {
		return current, nil, nil
	}
	if err != nil {
		return nil, nil, storageError("load previous consolidation overlap", err)
	}
	previousWindow := append([]string(nil), previous...)
	if len(previous) > limit {
		previous = previous[len(previous)-limit:]
	}
	var eligible []string
	for _, ref := range previous {
		paired, _, err := partitionConsolidationOutcomes(ctx, tx, owner, previousWindow, previousOutcomes, refSet([]string{ref}))
		if err != nil {
			return nil, nil, err
		}
		if _, err := windowProcessing(ctx, tx, owner, []string{ref}, paired); deniedProcessing(err) {
			continue
		} else if err != nil {
			return nil, nil, err
		}
		eligible = append(eligible, ref)
	}
	previous = eligible
	overlapOutcomes, _, err := partitionConsolidationOutcomes(
		ctx, tx, owner, previousWindow, previousOutcomes, refSet(previous),
	)
	if err != nil {
		return nil, nil, err
	}
	combined := make([]string, 0, len(previous)+len(current))
	seen := make(map[string]struct{}, len(previous)+len(current))
	for _, refs := range [][]string{previous, current} {
		for _, ref := range refs {
			if _, exists := seen[ref]; exists {
				continue
			}
			seen[ref] = struct{}{}
			combined = append(combined, ref)
		}
	}
	return combined, overlapOutcomes, nil
}

func partitionConsolidationOutcomes(
	ctx context.Context,
	tx consolidationQuerier,
	owner ownerScope,
	collectedEpisodes []string,
	outcomeRefs []string,
	selectedEpisodes map[string]struct{},
) ([]string, []string, error) {
	if len(outcomeRefs) == 0 {
		return []string{}, nil, nil
	}
	rows, err := tx.Query(ctx, `
		SELECT outcome_event_ref, episode_ref
		FROM outcome_events
		WHERE tenant_ref = $1
		  AND scope_kind = $2
		  AND agent_ref = $3
		  AND relationship_ref = $4
		  AND JSON_CONTAINS($5, JSON_QUOTE(CONVERT(outcome_event_ref USING utf8mb4)))
	`, owner.TenantRef, owner.Kind, owner.AgentRef, owner.RelationshipRef, outcomeRefs)
	if err != nil {
		return nil, nil, storageError("load consolidation Outcome partitions", err)
	}
	defer rows.Close()
	outcomeEpisodes := make(map[string]string, len(outcomeRefs))
	for rows.Next() {
		var outcomeRef, episodeRef string
		if err := rows.Scan(&outcomeRef, &episodeRef); err != nil {
			return nil, nil, storageError("scan consolidation Outcome partition", err)
		}
		outcomeEpisodes[outcomeRef] = episodeRef
	}
	if err := rows.Err(); err != nil {
		return nil, nil, storageError("iterate consolidation Outcome partitions", err)
	}

	collectedSet := refSet(collectedEpisodes)
	selectedOutcomes := make([]string, 0, len(outcomeRefs))
	remainderOutcomes := make([]string, 0, len(outcomeRefs))
	for _, outcomeRef := range outcomeRefs {
		episodeRef, exists := outcomeEpisodes[outcomeRef]
		if !exists {
			return nil, nil, fmt.Errorf("consolidation Outcome %s is outside its exact owner", outcomeRef)
		}
		if _, collected := collectedSet[episodeRef]; !collected {
			return nil, nil, fmt.Errorf("consolidation Outcome %s has no collected Episode", outcomeRef)
		}
		if _, selected := selectedEpisodes[episodeRef]; selected {
			selectedOutcomes = append(selectedOutcomes, outcomeRef)
		} else {
			remainderOutcomes = append(remainderOutcomes, outcomeRef)
		}
	}
	return selectedOutcomes, remainderOutcomes, nil
}

func refSet(refs []string) map[string]struct{} {
	set := make(map[string]struct{}, len(refs))
	for _, ref := range refs {
		set[ref] = struct{}{}
	}
	return set
}

func appendUniqueRefs(existing, added []string) ([]string, bool) {
	result := append([]string(nil), existing...)
	seen := make(map[string]struct{}, len(existing)+len(added))
	for _, ref := range existing {
		seen[ref] = struct{}{}
	}
	changed := false
	for _, ref := range added {
		if ref == "" {
			continue
		}
		if _, exists := seen[ref]; exists {
			continue
		}
		seen[ref] = struct{}{}
		result = append(result, ref)
		changed = true
	}
	return result, changed
}

func consolidationCollectionLockKey(owner ownerScope) int64 {
	hash := hashFields("consolidation-collection-lock.v1", owner.TenantRef,
		string(owner.Kind), owner.AgentRef, owner.RelationshipRef)
	return int64FromHash(hash)
}

func consolidationQueueWindowHash(owner ownerScope, episodes, outcomes []string) [32]byte {
	fields := []string{"consolidation-queue-window.v1", owner.TenantRef,
		string(owner.Kind), owner.AgentRef, owner.RelationshipRef}
	fields = append(fields, episodes...)
	fields = append(fields, "OUTCOMES")
	fields = append(fields, outcomes...)
	return hashFields(fields...)
}

func int64FromHash(hash [32]byte) int64 {
	return int64(uint64(hash[0])<<56 | uint64(hash[1])<<48 | uint64(hash[2])<<40 |
		uint64(hash[3])<<32 | uint64(hash[4])<<24 | uint64(hash[5])<<16 |
		uint64(hash[6])<<8 | uint64(hash[7]))
}

func randomStableRef(prefix string) (string, error) {
	var value [16]byte
	if _, err := rand.Read(value[:]); err != nil {
		return "", fmt.Errorf("generate %s ref: %w", prefix, err)
	}
	return prefix + "-" + hex.EncodeToString(value[:]), nil
}
