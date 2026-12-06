package postgres

import (
	"context"
	"encoding/binary"
	"errors"
	"github.com/aig-dev/ChoraMem/internal/core/processing"
	"github.com/jackc/pgx/v5"
)

type processingQuerier interface {
	QueryRow(context.Context, string, ...any) pgx.Row
}

// StageProcessingControl persists desired state only. It cannot acknowledge
// remote Worker/Index revocation, and does not provide permission to execute.
// This process-local entry trusts its caller to establish controller authority;
// it is deliberately not exposed by either public transport yet.
func (store *Store) StageProcessingControl(ctx context.Context, control processing.Control) (processing.State, error) {
	if err := processing.Validate(control); err != nil {
		return processing.State{}, err
	}
	tx, err := store.pool.BeginTx(ctx, pgx.TxOptions{})
	if err != nil {
		return processing.State{}, storageError("begin processing control", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if err := lockProcessingController(ctx, tx, control.ControllerRef); err != nil {
		return processing.State{}, err
	}
	// Materialize absence before a locking read. InnoDB otherwise takes a
	// shared gap lock and independent first enrollments deadlock on INSERT.
	if _, err := tx.Exec(ctx, `INSERT INTO processing_controls (controller_ref,generation,enabled) VALUES ($1,$2,$3) ON CONFLICT DO NOTHING`, control.ControllerRef, int64(control.Generation), control.Enabled); err != nil {
		return processing.State{}, storageError("claim processing control", err)
	}
	current, found, err := readProcessingControl(ctx, tx, control.ControllerRef, true)
	if err != nil {
		return processing.State{}, err
	}
	if found && control.Generation == current.Generation && control.Enabled != current.Enabled {
		return processing.State{}, processing.ErrControlConflict
	}
	if !found {
		return processing.State{}, storageError("read claimed processing control", errors.New("processing control disappeared"))
	}
	if control.Generation > current.Generation {
		if _, err := tx.Exec(ctx, `UPDATE processing_controls SET generation=$2, enabled=$3 WHERE controller_ref=$1`, control.ControllerRef, int64(control.Generation), control.Enabled); err != nil {
			return processing.State{}, storageError("advance processing control", err)
		}
		current.Control = control
	}
	if err := tx.Commit(ctx); err != nil {
		return processing.State{}, storageError("commit processing control", err)
	}
	return current, nil
}

func (store *Store) ReadProcessingControl(ctx context.Context, controllerRef string) (processing.State, bool, error) {
	if !processing.ValidControllerRef(controllerRef) {
		return processing.State{}, false, processing.ErrInvalidControl
	}
	return readProcessingControl(ctx, store.pool, controllerRef, false)
}

func readProcessingControl(ctx context.Context, query processingQuerier, controllerRef string, forUpdate bool) (processing.State, bool, error) {
	statement := `SELECT generation, enabled, applied_generation FROM processing_controls WHERE controller_ref=$1`
	// A locking read sees the latest committed intent under MySQL REPEATABLE READ.
	// The shared controller lock also serializes absence against first enrollment.
	if forUpdate {
		statement += " FOR UPDATE"
	}
	state := processing.State{Control: processing.Control{ControllerRef: controllerRef}}
	err := query.QueryRow(ctx, statement, controllerRef).Scan(&state.Generation, &state.Enabled, &state.AppliedGeneration)
	if errors.Is(err, pgx.ErrNoRows) {
		return processing.State{}, false, nil
	}
	if err != nil {
		return processing.State{}, false, storageError("read processing control", err)
	}
	return state, true, nil
}

func processingControllerLockKey(controllerRef string) int64 {
	digest := hashFields("memory-processing-controller.v1", controllerRef)
	return int64(binary.BigEndian.Uint64(digest[:8]))
}

func lockProcessingController(ctx context.Context, tx pgx.Tx, controllerRef string) error {
	if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock($1)", processingControllerLockKey(controllerRef)); err != nil {
		return storageError("lock processing controller", err)
	}
	return nil
}

// Existing calls contain no frozen controller generations. Once enrolled, they
// cannot resume merely because the desired intent says enabled.
func (store *Store) requireLegacyProcessing(ctx context.Context, controllerRef string) error {
	_, enrolled, err := readProcessingControl(ctx, store.pool, controllerRef, false)
	if err != nil {
		return err
	}
	if enrolled {
		return processing.ErrContextRequired
	}
	return nil
}

// The caller holds lockProcessingController before its other mutation locks.
// A locking read avoids an earlier MySQL snapshot hiding first enrollment.
func requireLegacyProcessingLocked(ctx context.Context, tx pgx.Tx, controllerRef string) error {
	_, enrolled, err := readProcessingControl(ctx, tx, controllerRef, true)
	if err != nil {
		return err
	}
	if enrolled {
		return processing.ErrContextRequired
	}
	return nil
}
