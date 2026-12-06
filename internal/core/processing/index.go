package processing

import (
	"context"
	"github.com/aig-dev/ChoraMem/memoryindex"
	"github.com/aig-dev/ChoraMem/processing"
)

// GuardSearch checks every semantic query, including secondary lanes.
// It qualifies a fresh source snapshot outside storage transactions; the Index
// also enforces its own publication barrier and per-provider-attempt checks.
func GuardSearch(index memoryindex.Index, admit func(context.Context, string, *processing.Snapshot) error) memoryindex.Index {
	if index == nil {
		return nil
	}
	return &qualifiedSearch{Index: index, admit: admit}
}

type qualifiedSearch struct {
	memoryindex.Index
	admit func(context.Context, string, *processing.Snapshot) error
}

func (index *qualifiedSearch) Search(ctx context.Context, query memoryindex.Query) ([]memoryindex.Candidate, error) {
	if query.Processing != nil {
		value, err := processing.Normalize(*query.Processing)
		if err != nil {
			return nil, err
		}
		query.Processing = &value
	}
	if index.admit == nil {
		return nil, processing.ErrContextRequired
	}
	if err := index.admit(ctx, query.Scope.TenantRef, query.Processing); err != nil {
		return nil, err
	}
	return index.Index.Search(ctx, query)
}
