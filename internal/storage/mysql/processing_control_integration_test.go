package mysql_test

import (
	"context"
	"database/sql"
	"github.com/aig-dev/ChoraMem/internal/storage/contracttest"
	storemysql "github.com/aig-dev/ChoraMem/internal/storage/mysql"
	"github.com/aig-dev/ChoraMem/processing"
	"os"
	"testing"
)

func TestProcessingControlContract(t *testing.T) {
	url := os.Getenv("MEMORY_TEST_MYSQL_DATABASE_URL")
	if url == "" {
		t.Skip("MEMORY_TEST_MYSQL_DATABASE_URL is not set")
	}
	contracttest.RunProcessingControl(t, mysqlContractFactory(url))
}

func TestProcessingControlWriteFailureAndRestart(t *testing.T) {
	url := os.Getenv("MEMORY_TEST_MYSQL_DATABASE_URL")
	if url == "" {
		t.Skip("MEMORY_TEST_MYSQL_DATABASE_URL is not set")
	}
	dsn := isolatedMySQLDSN(t, url)
	ctx := context.Background()
	store, err := storemysql.New(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if err := store.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	initial := processing.Control{ControllerRef: "owner", Generation: 1}
	if _, err := store.StageProcessingControl(ctx, initial); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("mysql", dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, operation := range []string{"INSERT", "UPDATE"} {
		if _, err := db.ExecContext(ctx, `CREATE TRIGGER reject_processing_`+operation+` BEFORE `+operation+` ON processing_controls FOR EACH ROW SIGNAL SQLSTATE '45000' SET MESSAGE_TEXT='controlled write failure'`); err != nil {
			t.Fatal(err)
		}
	}
	for _, input := range []processing.Control{{ControllerRef: "owner", Generation: 2, Enabled: true}, {ControllerRef: "new-owner", Generation: 1}} {
		if got, err := store.StageProcessingControl(ctx, input); err == nil || got != (processing.State{}) {
			t.Fatalf("failed write returned success: %#v, %v", got, err)
		}
	}
	if got, err := store.ConfirmProcessingControl(ctx, initial); err == nil || got != (processing.State{}) {
		t.Fatalf("failed confirmation returned success: %+v %v", got, err)
	}
	for _, operation := range []string{"INSERT", "UPDATE"} {
		if _, err := db.ExecContext(ctx, `DROP TRIGGER reject_processing_`+operation); err != nil {
			t.Fatal(err)
		}
	}
	second, err := storemysql.New(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer second.Close()
	if err := second.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	state, found, err := second.ReadProcessingControl(ctx, "owner")
	if err != nil || !found || state.Control != initial || state.AppliedGeneration != 0 {
		t.Fatalf("reopened state: %#v, %v, %v", state, found, err)
	}
	if _, found, err := second.ReadProcessingControl(ctx, "new-owner"); err != nil || found {
		t.Fatalf("failed write left enrollment: %v, %v", found, err)
	}
}

func TestProcessingExecutionContract(t *testing.T) {
	url := os.Getenv("MEMORY_TEST_MYSQL_DATABASE_URL")
	if url == "" {
		t.Skip("MEMORY_TEST_MYSQL_DATABASE_URL is not set")
	}
	contracttest.RunProcessingExecution(t, mysqlIndexedContractFactory(url))
}

func TestProcessingQualificationContract(t *testing.T) {
	url := os.Getenv("MEMORY_TEST_MYSQL_DATABASE_URL")
	if url == "" {
		t.Skip("MEMORY_TEST_MYSQL_DATABASE_URL is not set")
	}
	contracttest.RunProcessingQualification(t, mysqlContractFactory(url))
}

func TestProcessingPublicContract(t *testing.T) {
	value := os.Getenv("MEMORY_TEST_MYSQL_DATABASE_URL")
	if value == "" {
		t.Skip("MEMORY_TEST_MYSQL_DATABASE_URL is not set")
	}
	contracttest.RunProcessingPublic(t, mysqlContractFactory(value))
}
