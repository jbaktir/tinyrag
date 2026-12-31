package graph

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func graphStoreForTest(t *testing.T) *Store {
	t.Helper()
	store := NewStore(42)
	store.AddDocument("doc", "sha", []Chunk{
		{ID: "doc#0000", DocID: "doc", Index: 0, Heading: "Rule", Text: "Alpha runs every night."},
		{ID: "doc#0001", DocID: "doc", Index: 1, Heading: "Exception", Text: "Alpha does not run on holidays."},
	}, nil, nil, "offline-rules", "doc.md")
	return store
}

func writeGraphFile(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "graph.jsonl")
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestLoadGraphFileValid(t *testing.T) {
	store := graphStoreForTest(t)
	path := writeGraphFile(t, strings.Join([]string{
		`# portable graph`,
		`{"kind":"node","id":"rule","type":"rule","label":"Rule","chunk_ids":["doc#0000"]}`,
		`{"kind":"node","id":"exception","type":"exception","label":"Exception","chunk_ids":["doc#0001"]}`,
		`{"kind":"edge","source":"rule","target":"exception","type":"EXCEPTION","chunk_ids":["doc#0000","doc#0001"]}`,
	}, "\n"))
	if err := LoadGraphFile(path, store); err != nil {
		t.Fatalf("load: %v", err)
	}
	if !store.ExternalGraph {
		t.Fatalf("ExternalGraph flag not set")
	}
	if len(store.Nodes) != 2 || len(store.Edges) != 1 {
		t.Fatalf("nodes/edges = %d/%d", len(store.Nodes), len(store.Edges))
	}
	edge := store.Edges["rule|EXCEPTION|exception"]
	if edge == nil || edge.Type != "EXCEPTION" || len(edge.Chunks) != 2 {
		t.Fatalf("edge = %+v", edge)
	}
}

func TestLoadGraphFileRejectsBadLines(t *testing.T) {
	nodeA := `{"kind":"node","id":"a","type":"rule","label":"Rule","chunk_ids":["doc#0000"]}`
	nodeB := `{"kind":"node","id":"b","type":"exception","label":"Exception","chunk_ids":["doc#0001"]}`
	cases := []struct {
		name string
		line string
		want string
	}{
		{"invalid json", `{"kind":"node",`, "line 3: invalid JSON"},
		{"unknown kind", `{"kind":"table","id":"x"}`, `line 3: kind "table" is not node or edge`},
		{"missing node id", `{"kind":"node","type":"rule","label":"Rule","chunk_ids":["doc#0000"]}`, "line 3: node is missing id"},
		{"unknown chunk", `{"kind":"node","id":"c","type":"rule","label":"Rule","chunk_ids":["nope#0000"]}`, `line 3: node "c" references unknown chunk "nope#0000"`},
		{"missing edge type", `{"kind":"edge","source":"a","target":"b","chunk_ids":["doc#0000"]}`, "line 3: edge needs source, target and type"},
		{"undeclared source", `{"kind":"edge","source":"missing","target":"b","type":"EXCEPTION","chunk_ids":["doc#0000","doc#0001"]}`, `line 3: edge source node "missing" is not declared`},
		{"duplicate node", nodeB, `line 3: duplicate node id "b"`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			store := graphStoreForTest(t)
			content := nodeA + "\n" + nodeB + "\n" + tc.line + "\n"
			err := LoadGraphFile(writeGraphFile(t, content), store)
			if err == nil {
				t.Fatalf("expected error")
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %q, want substring %q", err.Error(), tc.want)
			}
			if store.ExternalGraph {
				t.Fatalf("failed load must not set ExternalGraph")
			}
		})
	}
}
