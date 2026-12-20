package postgres_test

import (
	"github.com/aig-dev/ChoraMem/internal/storage"
	"github.com/aig-dev/ChoraMem/internal/storage/contracttest"
	"github.com/aig-dev/ChoraMem/internal/storage/postgres"
	"os"
	"testing"
)

func TestTenantRetirement(t *testing.T) {
	url := os.Getenv("MEMORY_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("MEMORY_TEST_DATABASE_URL is not set")
	}
	p := newPostgresContractStore(t, url).(*adaptiveProbeStore)
	t.Cleanup(p.Close)
	ctx := t.Context()
	contracttest.RunRetirement(t, p.CoreStore.(*postgres.Store), func(tenant string) int {
		total := 0
		for _, table := range storage.TenantDataTables() {
			var n int
			if err := p.database.QueryRow(ctx, "SELECT count(*) FROM "+table+" WHERE tenant_ref=$1", tenant).Scan(&n); err != nil {
				t.Fatal(err)
			}
			total += n
		}
		return total
	}, func(block bool) {
		q := "DROP TRIGGER stop_retirement ON source_events"
		if block {
			q = `CREATE FUNCTION skip_retired_source() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RETURN NULL; END $$;
 CREATE TRIGGER stop_retirement BEFORE DELETE ON source_events FOR EACH ROW EXECUTE FUNCTION skip_retired_source()`
		}
		if _, err := p.database.Exec(ctx, q); err != nil {
			t.Fatal(err)
		}
	}, func() contracttest.RetirementStore {
		other, err := postgres.New(ctx, p.database.Config().ConnString())
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(other.Close)
		return other
	})
}
