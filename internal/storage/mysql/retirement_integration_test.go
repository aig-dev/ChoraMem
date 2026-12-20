package mysql_test

import (
	"database/sql"
	"github.com/aig-dev/ChoraMem/internal/storage"
	"github.com/aig-dev/ChoraMem/internal/storage/contracttest"
	"github.com/aig-dev/ChoraMem/internal/storage/mysql"
	"os"
	"testing"
)

func TestTenantRetirement(t *testing.T) {
	url := os.Getenv("MEMORY_TEST_MYSQL_DATABASE_URL")
	if url == "" {
		t.Skip("MEMORY_TEST_MYSQL_DATABASE_URL is not set")
	}
	dsn := isolatedMySQLDSN(t, url)
	db, err := sql.Open("mysql", dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	ctx := t.Context()
	open := func() contracttest.RetirementStore {
		store, err := mysql.New(ctx, dsn)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(store.Close)
		return store
	}
	contracttest.RunRetirement(t, open(), func(tenant string) int {
		total := 0
		for _, table := range storage.TenantDataTables() {
			var n int
			if err := db.QueryRowContext(ctx, "SELECT count(*) FROM "+table+" WHERE tenant_ref=?", tenant).Scan(&n); err != nil {
				t.Fatal(err)
			}
			total += n
		}
		return total
	}, func(block bool) {
		q := "DROP TRIGGER stop_retirement"
		if block {
			q = `CREATE TRIGGER stop_retirement BEFORE DELETE ON source_events FOR EACH ROW SIGNAL SQLSTATE '45000' SET MESSAGE_TEXT='stop'`
		}
		if _, err := db.ExecContext(ctx, q); err != nil {
			t.Fatal(err)
		}
	}, open)
}
