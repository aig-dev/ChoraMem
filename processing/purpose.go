package processing

// Purpose names a fixed Core execution boundary, never a caller-defined bypass.
type Purpose string

const (
	PurposeIndexSearch   Purpose = "memory.index.search"
	PurposeIndexUpsert   Purpose = "memory.index.upsert"
	PurposeConsolidation Purpose = "memory.consolidation"
	PurposeSelection     Purpose = "memory.select"
)

func ValidPurpose(purpose Purpose) bool {
	switch purpose {
	case PurposeIndexSearch, PurposeIndexUpsert, PurposeConsolidation, PurposeSelection:
		return true
	default:
		return false
	}
}
