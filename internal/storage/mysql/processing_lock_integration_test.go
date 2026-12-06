package mysql

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"testing"
	"time"

	"github.com/aig-dev/ChoraMem/internal/core/processing"
	mysqldriver "github.com/go-sql-driver/mysql"
)

func TestProcessingControllerCancellationReleasesConnectionLock(t *testing.T) {
	for _, finish := range []string{"rollback", "commit"} {
		t.Run(finish, func(t *testing.T) {
			store, ctx := processingLockStore(t)
			observer, err := store.pool.db.Conn(ctx)
			if err != nil {
				t.Fatal(err)
			}
			defer observer.Close()
			request, cancel := context.WithCancel(ctx)
			tx, err := store.pool.BeginTx(request, txOptions{})
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = tx.Rollback(ctx) }()
			ref := "canceled-controller"
			if err := lockProcessingController(request, tx, ref); err != nil {
				t.Fatal(err)
			}
			if _, err := tx.Exec(request, `INSERT INTO processing_controls(controller_ref,generation,enabled) VALUES($1,1,false)`, ref); err != nil {
				t.Fatal(err)
			}
			// No SQL call is running. database/sql can roll back while keeping the MySQL
			// connection alive; the old cleanup then tried RELEASE_LOCK with canceled ctx.
			cancel()
			if finish == "commit" {
				if err := tx.Commit(request); err == nil {
					t.Fatal("canceled control committed")
				}
			} else {
				_ = tx.Rollback(request)
			}
			if state, found, err := store.ReadProcessingControl(ctx, ref); err != nil || found || state != (processing.State{}) {
				t.Fatalf("failed control persisted: %#v, %v, %v", state, found, err)
			}
			requireOtherConnectionCanLock(t, ctx, observer, processingControllerLockKey(ref))
		})
	}
}

func TestProcessingControllerFailedCleanupDiscardsConnection(t *testing.T) {
	store, ctx := processingLockStore(t)
	observer, err := store.pool.db.Conn(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer observer.Close()
	tx, err := store.pool.BeginTx(ctx, txOptions{})
	if err != nil {
		t.Fatal(err)
	}
	ref := "failed-cleanup-controller"
	if err := lockProcessingController(ctx, tx, ref); err != nil {
		t.Fatal(err)
	}
	// Force an uncertain cleanup without mocking the SQL driver. The transaction
	// has ended but its connection still owns the named controller lock.
	if err := tx.tx.Rollback(); err != nil {
		t.Fatal(err)
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if err := tx.releaseLocks(canceled); err == nil {
		t.Fatal("injected cleanup failure unexpectedly succeeded")
	}
	_ = tx.connection.Close()
	requireOtherConnectionCanLock(t, ctx, observer, processingControllerLockKey(ref))
}

func requireOtherConnectionCanLock(t *testing.T, ctx context.Context, connection *sql.Conn, key int64) {
	t.Helper()
	name := fmt.Sprintf("memory-core:%016x", uint64(key))
	var acquired sql.NullInt64
	if err := connection.QueryRowContext(ctx, "SELECT GET_LOCK(?, 1)", name).Scan(&acquired); err != nil {
		t.Fatal(err)
	}
	if !acquired.Valid || acquired.Int64 != 1 {
		t.Fatalf("controller lock leaked into connection pool: GET_LOCK=%v", acquired)
	}
	var released sql.NullInt64
	if err := connection.QueryRowContext(ctx, "SELECT RELEASE_LOCK(?)", name).Scan(&released); err != nil {
		t.Fatal(err)
	}
}

func processingLockStore(t *testing.T) (*Store, context.Context) {
	t.Helper()
	dsn := os.Getenv("MEMORY_TEST_MYSQL_DATABASE_URL")
	if dsn == "" {
		t.Skip("MEMORY_TEST_MYSQL_DATABASE_URL is not set")
	}
	config, err := mysqldriver.ParseDSN(dsn)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	t.Cleanup(cancel)
	admin, err := sql.Open("mysql", dsn)
	if err != nil {
		t.Fatal(err)
	}
	database := fmt.Sprintf("memory_processing_cancel_%d", time.Now().UnixNano())
	if _, err := admin.ExecContext(ctx, "CREATE DATABASE `"+database+"`"); err != nil {
		admin.Close()
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_, err := admin.ExecContext(context.Background(), "DROP DATABASE `"+database+"`")
		if err != nil {
			t.Error(err)
		}
		admin.Close()
	})
	config.DBName = database
	store, err := New(ctx, config.FormatDSN())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(store.Close)
	store.pool.db.SetMaxOpenConns(2)
	if err := store.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	return store, ctx
}
