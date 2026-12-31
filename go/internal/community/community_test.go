package community

import "testing"

func TestLouvainFindsTwoCliques(t *testing.T) {
	adj := map[string]map[string]float64{}
	add := func(a, b string, weight float64) {
		if adj[a] == nil {
			adj[a] = map[string]float64{}
		}
		if adj[b] == nil {
			adj[b] = map[string]float64{}
		}
		adj[a][b] += weight
		adj[b][a] += weight
	}
	for _, group := range [][]string{{"a", "b", "c"}, {"d", "e", "f"}} {
		for i := 0; i < len(group); i++ {
			for j := i + 1; j < len(group); j++ {
				add(group[i], group[j], 5)
			}
		}
	}
	add("c", "d", 1)
	first := Louvain(adj, 7, 1.0, 10, 20)
	second := Louvain(adj, 7, 1.0, 10, 20)
	if first.Modularity != second.Modularity || first.Levels != second.Levels {
		t.Fatalf("Louvain is not deterministic for a seed")
	}
	for _, node := range []string{"a", "b", "c", "d", "e", "f"} {
		if first.Assignments[node] != second.Assignments[node] {
			t.Fatalf("assignment for %s changed between runs", node)
		}
	}
	if first.Assignments["a"] != first.Assignments["b"] || first.Assignments["b"] != first.Assignments["c"] {
		t.Errorf("first clique split: %v", first.Assignments)
	}
	if first.Assignments["d"] != first.Assignments["e"] || first.Assignments["e"] != first.Assignments["f"] {
		t.Errorf("second clique split: %v", first.Assignments)
	}
	if first.Assignments["a"] == first.Assignments["d"] {
		t.Errorf("cliques merged: %v", first.Assignments)
	}
	if first.Modularity <= 0.2 {
		t.Errorf("modularity = %v, want > 0.2", first.Modularity)
	}
	if first.Levels == 0 {
		t.Errorf("levels = 0")
	}
}

func TestLouvainEmptyGraph(t *testing.T) {
	result := Louvain(map[string]map[string]float64{}, 1, 1.0, 10, 20)
	if len(result.Assignments) != 0 || result.Modularity != 0 {
		t.Errorf("empty graph result = %+v", result)
	}
}
