package postgres

import (
	"context"
	"errors"
	"github.com/aig-dev/ChoraMem/internal/storage"
	"github.com/aig-dev/ChoraMem/processing"
	"github.com/jackc/pgx/v5"
)

// RetireTenant is for the separately authenticated operator route. Never
// call it for reversible processing changes. All ordinary mutations acquire
// this same controller lock before their run, owner, and job locks.
func (store *Store) RetireTenant(ctx context.Context, tenant, ref string) error {
	if !processing.ValidControllerRef(tenant) || !processing.ValidControllerRef(ref) {
		return processing.ErrInvalidControl
	}
	tx, err := store.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.ReadCommitted})
	if err != nil {
		return storageError("begin tenant retirement", err)
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, "SET LOCAL row_security=off"); err != nil {
		return storageError("require full erasure visibility", err)
	}
	if _, err := tx.Exec(ctx, "SET LOCAL synchronous_commit=on"); err != nil {
		return storageError("require durable retirement", err)
	}
	if err := lockProcessingController(ctx, tx, tenant); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO processing_controls (controller_ref,generation,enabled) VALUES ($1,1,false) ON CONFLICT DO NOTHING`, tenant); err != nil {
		return storageError("claim retirement", err)
	}
	var previous string
	if err := tx.QueryRow(ctx, "SELECT COALESCE(retirement_ref,'') FROM processing_controls WHERE controller_ref=$1 FOR UPDATE", tenant).Scan(&previous); err != nil {
		return storageError("read retirement", err)
	}
	if previous != "" && previous != ref {
		return processing.ErrControlConflict
	}
	if _, err := tx.Exec(ctx, "UPDATE processing_controls SET enabled=false,applied_generation=0,retirement_ref=$2 WHERE controller_ref=$1", tenant, ref); err != nil {
		return storageError("seal retirement", err)
	}

	// Identifiers come only from this fixed schema inventory. Repeating the
	// same operation also removes rows loaded by a backup restore.
	for _, table := range storage.TenantDataTables() {
		if _, err := tx.Exec(ctx, "DELETE FROM "+table+" WHERE tenant_ref COLLATE \"C\"=$1", tenant); err != nil {
			return storageError("retire tenant data", err)
		}
	}
	for _, table := range storage.TenantDataTables() {
		var remains bool
		if err := tx.QueryRow(ctx, "SELECT EXISTS(SELECT 1 FROM "+table+" WHERE tenant_ref COLLATE \"C\"=$1)", tenant).Scan(&remains); err != nil {
			return storageError("check tenant data", err)
		}
		if remains {
			return errors.New("tenant retirement incomplete")
		}
	}
	var sealed bool
	if err := tx.QueryRow(ctx, "SELECT NOT enabled AND retirement_ref=$2 FROM processing_controls WHERE controller_ref=$1", tenant, ref).Scan(&sealed); err != nil || !sealed {
		return errors.New("tenant retirement not sealed")
	}
	if err := tx.Commit(ctx); err != nil {
		return storageError("commit retirement", err)
	}
	return nil
}
