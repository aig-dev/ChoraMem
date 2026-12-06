package mysql_test

import (
	"context"
	controlservice "github.com/aig-dev/ChoraMem/internal/core/processing"
	"github.com/aig-dev/ChoraMem/internal/storage"
	"github.com/aig-dev/ChoraMem/internal/storage/contracttest"
	storemysql "github.com/aig-dev/ChoraMem/internal/storage/mysql"
	"github.com/aig-dev/ChoraMem/memoryindex"
	"os"
	"testing"
)

func TestProcessingAdmissionContract(t *testing.T) {
	url := os.Getenv("MEMORY_TEST_MYSQL_DATABASE_URL")
	if url == "" {
		t.Skip("MEMORY_TEST_MYSQL_DATABASE_URL is not set")
	}
	contracttest.RunProcessingAdmission(t, func(t *testing.T, index memoryindex.Index, qualifier controlservice.Qualifier) storage.CoreStore {
		store, err := storemysql.New(context.Background(), isolatedMySQLDSN(t, url), storemysql.WithMemoryIndex(index), storemysql.WithProcessingQualifier(qualifier))
		if err != nil {
			t.Fatal(err)
		}
		return store
	})
}
