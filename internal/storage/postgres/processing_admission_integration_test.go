package postgres_test

import (
	controlservice "github.com/aig-dev/ChoraMem/internal/core/processing"
	"github.com/aig-dev/ChoraMem/internal/storage"
	"github.com/aig-dev/ChoraMem/internal/storage/contracttest"
	postgres "github.com/aig-dev/ChoraMem/internal/storage/postgres"
	"github.com/aig-dev/ChoraMem/memoryindex"
	"os"
	"testing"
)

func TestProcessingAdmissionContract(t *testing.T) {
	url := os.Getenv("MEMORY_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("MEMORY_TEST_DATABASE_URL is not set")
	}
	contracttest.RunProcessingAdmission(t, func(t *testing.T, index memoryindex.Index, qualifier controlservice.Qualifier) storage.CoreStore {
		return newPostgresContractStore(t, url, postgres.WithMemoryIndex(index), postgres.WithProcessingQualifier(qualifier))
	})
}
