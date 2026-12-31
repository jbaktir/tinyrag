package index

import "testing"

func TestFindPathsFromAlpha(t *testing.T) {
	view, closeView := buildTestView(t)
	defer closeView()
	alphaIdx, ok := view.NodeIndexOfID("alpha")
	if !ok {
		t.Fatalf("alpha node not found")
	}

	// Paths from Alpha: Alpha -[USES]-> Beta -[DEPENDS_ON]-> Gamma.
	paths := view.FindPaths([]uint32{alphaIdx}, 2, 8)
	found := false
	for _, path := range paths {
		if path.Text == "Alpha -[USES]-> Beta -[DEPENDS_ON]-> Gamma" {
			found = true
			if path.Hops != 2 || len(path.Chunks) != 1 || path.Chunks[0] != "doc#0000" {
				t.Errorf("path fields = hops %d chunks %v", path.Hops, path.Chunks)
			}
		}
	}
	if !found {
		t.Errorf("expected Alpha-Beta-Gamma path: %+v", paths)
	}
	if paths := view.FindPaths([]uint32{alphaIdx}, 0, 8); len(paths) != 0 {
		t.Errorf("maxHops 0 should give no paths: %+v", paths)
	}
}
