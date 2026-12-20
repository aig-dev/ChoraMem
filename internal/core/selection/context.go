package selection

import (
	"errors"
	"github.com/aig-dev/ChoraMem/processing"

	"github.com/aig-dev/ChoraMem/internal/core/ledger"
)

var (
	ErrInvalidSelectRequest  = errors.New("invalid SelectMemory request")
	ErrRunConflict           = errors.New("run ref already identifies a different MemoryContext request")
	ErrMemoryContextNotFound = errors.New("frozen MemoryContext not found")
	ErrSelectionStale        = errors.New("Memory selection changed before publication")
	ErrAmbiguousMemoryRef    = errors.New("memory ref resolves to multiple semantic kinds")
)

// Constitution is an external normative baseline, not writable Memory.
type Constitution = ledger.Constitution

type SelectRequest struct {
	Scope                   ledger.Scope
	RunRef                  string
	SituationSourceRefs     []string
	Constitution            Constitution
	EpisodeEvidenceMaxBytes int
	// Processing is the caller-declared eligibility for this selection. Core
	// re-derives the same snapshot from stored admissions and rejects any
	// disagreement; a declaration can never introduce a source Core cannot
	// verify. If omitted, Core still uses the stored admissions.
	Processing *processing.Snapshot
}

// VerifyDeclaredProcessing only compares a claim. The authority is always the
// processing snapshot derived from stored situation sources.
func (req SelectRequest) VerifyDeclaredProcessing(derived *processing.Snapshot) error {
	if req.Processing == nil {
		return nil
	}
	if req.Processing.RequesterRef != req.Scope.TenantRef {
		return processing.ErrInvalidSnapshot
	}
	if !processing.EqualSnapshots(req.Processing, derived) {
		return processing.ErrDenied
	}
	return nil
}

type ApplicationScope string

const (
	ApplicationScopeSelf      ApplicationScope = "self"
	ApplicationScopeOther     ApplicationScope = "other"
	ApplicationScopeRelation  ApplicationScope = "relation"
	ApplicationScopeSituation ApplicationScope = "situation"
)

type Recollection struct {
	MemoryRef   string
	Text        string
	Application ApplicationScope
}

type Disposition struct {
	MemoryRef   string
	Text        string
	Application ApplicationScope
}

// EpisodeEvidence is frozen canonical historical source text, not learned Memory.
type EpisodeEvidence struct {
	MemoryRef string
	Text      string
}

type MemoryContext struct {
	Processing      *processing.Snapshot
	Ref             string
	RunRef          string
	Scope           ledger.Scope
	Constitution    Constitution
	Recollections   []Recollection
	Dispositions    []Disposition
	EpisodeEvidence []EpisodeEvidence
}
