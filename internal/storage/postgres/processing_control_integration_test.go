package postgres_test

import (
	"context"
	"github.com/aig-dev/ChoraMem/internal/core/consolidation"
	"github.com/aig-dev/ChoraMem/internal/core/ledger"
	"github.com/aig-dev/ChoraMem/internal/storage/contracttest"
	"github.com/aig-dev/ChoraMem/internal/storage/postgres"
	"github.com/aig-dev/ChoraMem/memoryindex"
	"github.com/aig-dev/ChoraMem/processing"
	"net/url"
	"os"
	"testing"
	"time"
)

func TestProcessingControlContract(t *testing.T) {
	url := os.Getenv("MEMORY_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("MEMORY_TEST_DATABASE_URL is not set")
	}
	contracttest.RunProcessingControl(t, postgresContractFactory(url))
}

func TestProcessingControlCommitFailureAndRestart(t *testing.T) {
	url := os.Getenv("MEMORY_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("MEMORY_TEST_DATABASE_URL is not set")
	}
	store := newPostgresContractStore(t, url).(*adaptiveProbeStore)
	t.Cleanup(store.Close)
	ctx := context.Background()
	if err := store.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	initial := processing.Control{ControllerRef: "owner", Generation: 1}
	if _, err := store.StageProcessingControl(ctx, initial); err != nil {
		t.Fatal(err)
	}
	_, err := store.database.Exec(ctx, `CREATE FUNCTION reject_processing_commit() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'controlled commit failure'; END $$;
 CREATE CONSTRAINT TRIGGER processing_commit_failure AFTER INSERT OR UPDATE ON processing_controls DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION reject_processing_commit()`)
	if err != nil {
		t.Fatal(err)
	}
	for _, input := range []processing.Control{{ControllerRef: "owner", Generation: 2, Enabled: true}, {ControllerRef: "new-owner", Generation: 1}} {
		if got, err := store.StageProcessingControl(ctx, input); err == nil || got != (processing.State{}) {
			t.Fatalf("failed commit returned success state: %#v, %v", got, err)
		}
	}
	if got, err := store.ConfirmProcessingControl(ctx, initial); err == nil || got != (processing.State{}) {
		t.Fatalf("failed confirmation returned success: %+v %v", got, err)
	}
	if _, err := store.database.Exec(ctx, `DROP TRIGGER processing_commit_failure ON processing_controls`); err != nil {
		t.Fatal(err)
	}
	second, err := postgres.New(ctx, store.database.Config().ConnString())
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
		t.Fatalf("failed commit left enrollment: %v, %v", found, err)
	}
}

func TestProcessingExecutionContract(t *testing.T) {
	url := os.Getenv("MEMORY_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("MEMORY_TEST_DATABASE_URL is not set")
	}
	contracttest.RunProcessingExecution(t, postgresIndexedContractFactory(url))
}

func TestProcessingGuardDoesNotHoldConnectionAcrossIndex(t *testing.T) {
	raw := os.Getenv("MEMORY_TEST_DATABASE_URL")
	if raw == "" {
		t.Skip("MEMORY_TEST_DATABASE_URL is not set")
	}
	parsed, err := url.Parse(raw)
	if err != nil {
		t.Fatal(err)
	}
	query := parsed.Query()
	query.Set("pool_max_conns", "1")
	parsed.RawQuery = query.Encode()
	store := newPostgresContractStore(t, parsed.String(), postgres.WithMemoryIndex(&processingEmptyIndex{}))
	defer store.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := store.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	scope := ledger.Scope{Kind: ledger.ScopeKindAgent, TenantRef: "single-connection", AgentRef: "agent", SessionRef: "session"}
	situation := ledger.SourceEvent{Ref: "input", Scope: scope, ActorKind: ledger.ActorKindUser, ActorRef: "owner", Text: "an event"}
	if _, err := store.Observe(ctx, "input", situation, ledger.EpisodeBinding{RunRef: "run", SourceGroupRef: "group", Role: ledger.RoleSituation}); err != nil {
		t.Fatal(err)
	}
	act := situation
	act.Ref = "act"
	act.ActorKind = ledger.ActorKindAgent
	act.ActorRef = "agent"
	receipt, err := store.Observe(ctx, "act", act, ledger.EpisodeBinding{RunRef: "run", SourceGroupRef: "group", Role: ledger.RoleAgentAct})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.ConsolidateWindow(ctx, consolidation.Window{JobRef: "work", EpisodeRefs: []string{receipt.EpisodeRef}}, processingNoopWorker{}); err != nil {
		t.Fatalf("single-connection processing stalled: %v", err)
	}
}

type processingEmptyIndex struct{}

func (*processingEmptyIndex) Search(context.Context, memoryindex.Query) ([]memoryindex.Candidate, error) {
	return nil, nil
}
func (*processingEmptyIndex) Upsert(context.Context, []memoryindex.Document) error { return nil }
func (*processingEmptyIndex) Delete(context.Context, memoryindex.Scope, []memoryindex.Candidate) error {
	return nil
}
func (*processingEmptyIndex) Reset(context.Context) error { return nil }

type processingNoopWorker struct{}

func (processingNoopWorker) ProcessConsolidationWindow(context.Context, consolidation.WorkerRequest) (string, error) {
	return "", nil
}

func TestProcessingQualificationContract(t *testing.T) {
	url := os.Getenv("MEMORY_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("MEMORY_TEST_DATABASE_URL is not set")
	}
	contracttest.RunProcessingQualification(t, postgresContractFactory(url))
}

func TestProcessingPublicContract(t *testing.T) {
	value := os.Getenv("MEMORY_TEST_DATABASE_URL")
	if value == "" {
		t.Skip("MEMORY_TEST_DATABASE_URL is not set")
	}
	contracttest.RunProcessingPublic(t, postgresContractFactory(value))
}
