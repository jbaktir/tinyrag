package retrieve

import "testing"

func TestSeedLinkingByAliasAndNameTokens(t *testing.T) {
	view := fixtureView(t)
	seeds := FindSeedNodes(view, "Who runs Sable?", 2)
	if len(seeds) == 0 || view.NodeID(seeds[0]) != "sable" {
		t.Fatalf("seeds = %v", seeds)
	}
	lower := FindSeedNodes(view, "What does kestrel labs own?", 2)
	if len(lower) == 0 || view.NodeID(lower[0]) != "kestrel_labs" {
		t.Fatalf("lowercase name should link: %v", lower)
	}
}
