package selection

import "testing"

func TestCompletedMemoryProofDoesNotRequireReusableRawText(t *testing.T) {
	for _, kind := range []CandidateKind{CandidateRecollection, CandidateDisposition} {
		candidate := Candidate{Kind: kind, VersionRef: "completed", Text: "remembered meaning", Support: []Anchor{{EpisodeRef: "old-episode", SourceRef: "old-source"}}}
		got, err := Select([]Query{{Ref: "query", Text: "current"}}, []Candidate{candidate}, scoreTable{"current\x00remembered meaning": 1}, testPolicy())
		if err != nil || len(got) != 1 || got[0].MatchedRef != "completed" {
			t.Fatalf("completed %s lost identity-only provenance: %#v %v", kind, got, err)
		}
		candidate.IndexMatches = []IndexMatch{{QuerySourceRef: "query", SupportEpisodeRef: "old-episode"}}
		// Even a custom ranker returning a high score for empty text cannot consume
		// an unavailable raw anchor or turn its Index hit into a semantic match.
		got, err = Select([]Query{{Ref: "query", Text: "current"}}, []Candidate{candidate}, scoreTable{"current\x00": 1}, testPolicy())
		if err != nil || len(got) != 0 {
			t.Fatalf("old raw anchor activated %s: %#v %v", kind, got, err)
		}
	}
}
