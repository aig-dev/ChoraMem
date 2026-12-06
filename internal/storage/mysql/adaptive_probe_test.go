package mysql_test

import (
	"context"
	"database/sql"
	"testing"
	"time"

	"github.com/aig-dev/ChoraMem/internal/storage"
)

type adaptiveProbeStore struct {
	storage.CoreStore
	database *sql.DB
}

func (store *adaptiveProbeStore) AdaptiveJobUpdatedAt(t *testing.T) time.Time {
	t.Helper()
	var updatedAt time.Time
	if err := store.database.QueryRowContext(context.Background(), "SELECT updated_at FROM consolidation_jobs WHERE window_hash IS NULL AND completed_at IS NULL").Scan(&updatedAt); err != nil {
		t.Fatal(err)
	}
	return updatedAt
}

func (store *adaptiveProbeStore) AdaptiveCounts(t *testing.T, version, basis, text string) map[string]int {
	t.Helper()
	counts := make(map[string]int)
	for _, table := range []string{"disposition_seeds", "seed_versions", "memory_contexts", "memory_context_items", "memory_delivery_receipts", "outcome_events", "seed_outcome_basis_links"} {
		var count int
		if err := store.database.QueryRowContext(context.Background(), "SELECT count(*) FROM "+table).Scan(&count); err != nil {
			t.Fatal(err)
		}
		counts[table] = count
	}
	for key, query := range map[string]string{
		"feedback_basis": "SELECT count(*) FROM seed_basis_links WHERE role IN ('reenactment', 'inhibition')",
		"superseded":     "SELECT count(*) FROM seed_versions WHERE status = 'superseded'",
	} {
		var count int
		if err := store.database.QueryRowContext(context.Background(), query).Scan(&count); err != nil {
			t.Fatal(err)
		}
		counts[key] = count
	}
	var active, current int
	if err := store.database.QueryRowContext(context.Background(), "SELECT count(*) FROM seed_versions WHERE seed_version_ref = ? AND tendency_text = ? AND status = 'active'", version, text).Scan(&active); err != nil {
		t.Fatal(err)
	}
	if err := store.database.QueryRowContext(context.Background(), "SELECT count(*) FROM seed_basis_links WHERE seed_version_ref = ? AND episode_ref = ? AND role = 'revision'", version, basis).Scan(&current); err != nil {
		t.Fatal(err)
	}
	counts["active_target"], counts["current_revision_basis"] = active, current
	return counts
}

func (store *adaptiveProbeStore) AdaptiveFormationOutcomeCount(t *testing.T, version, outcome string) int {
	t.Helper()
	var count int
	if err := store.database.QueryRowContext(
		context.Background(),
		"SELECT count(*) FROM seed_outcome_basis_links WHERE seed_version_ref = ? AND outcome_event_ref = ? AND role = 'formation'",
		version,
		outcome,
	).Scan(&count); err != nil {
		t.Fatal(err)
	}
	return count
}

func (store *adaptiveProbeStore) AdaptiveFeedbackBasisCounts(t *testing.T, version, episode, outcome string) map[string]int {
	t.Helper()
	counts := make(map[string]int)
	for _, item := range []struct{ key, query, ref string }{
		{"reenactment", "SELECT count(*) FROM seed_basis_links WHERE seed_version_ref = ? AND episode_ref = ? AND role = 'reenactment'", episode},
		{"inhibition_episode", "SELECT count(*) FROM seed_basis_links WHERE seed_version_ref = ? AND episode_ref = ? AND role = 'inhibition'", episode},
		{"inhibition_outcome", "SELECT count(*) FROM seed_outcome_basis_links WHERE seed_version_ref = ? AND outcome_event_ref = ? AND role = 'inhibition'", outcome},
	} {
		var count int
		if err := store.database.QueryRowContext(context.Background(), item.query, version, item.ref).Scan(&count); err != nil {
			t.Fatal(err)
		}
		counts[item.key] = count
	}
	return counts
}

func (store *adaptiveProbeStore) ProcessingCounts(t *testing.T, tenant string) map[string]int {
	t.Helper()
	result := make(map[string]int)
	for _, table := range []string{"source_events", "episodes", "outcome_events", "memory_contexts", "memory_context_items", "memory_delivery_receipts", "consolidation_jobs", "consolidation_receipts", "recollections", "recollection_versions", "disposition_seeds", "seed_versions", "memory_index_operations"} {
		var count int
		if err := store.database.QueryRowContext(context.Background(), "SELECT count(*) FROM "+table+" WHERE tenant_ref=?", tenant).Scan(&count); err != nil {
			t.Fatal(err)
		}
		result[table] = count
	}
	return result
}

func (store *adaptiveProbeStore) ProcessingAppendDelete(t *testing.T, tenant string) {
	t.Helper()
	_, err := store.database.ExecContext(context.Background(), `INSERT INTO memory_index_operations (operation_id,stream_ref,stream_sequence,operation_kind,document_kind,document_ref,tenant_ref,agent_ref,relationship_ref)
 SELECT CONCAT(operation_id, '-delete'),stream_ref,stream_sequence+1,'DELETE',document_kind,document_ref,tenant_ref,agent_ref,relationship_ref FROM memory_index_operations WHERE tenant_ref=? AND operation_kind='UPSERT'`, tenant)
	if err != nil {
		t.Fatal(err)
	}
}
