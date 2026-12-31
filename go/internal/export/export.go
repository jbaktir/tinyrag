// Package export writes graph exports. Cypher is standard library only.
package export

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/jbaktir/tinyrag/internal/graph"
)

func cypherQuote(value string) string {
	value = strings.ReplaceAll(value, `\`, `\\`)
	value = strings.ReplaceAll(value, `'`, `\'`)
	value = strings.ReplaceAll(value, "\n", `\n`)
	return "'" + value + "'"
}

// Cypher returns the graph as Cypher MERGE statements.
func Cypher(store *graph.Store) string {
	lines := []string{}
	nodeIDs := make([]string, 0, len(store.Nodes))
	for id := range store.Nodes {
		nodeIDs = append(nodeIDs, id)
	}
	sort.Strings(nodeIDs)
	for _, id := range nodeIDs {
		node := store.Nodes[id]
		lines = append(lines, fmt.Sprintf("MERGE (n:Entity {id: %s}) SET n.name = %s, n.type = %s;",
			cypherQuote(node.ID), cypherQuote(node.Name), cypherQuote(node.Type)))
	}
	keys := make([]string, 0, len(store.Edges))
	for key := range store.Edges {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	for _, key := range keys {
		edge := store.Edges[key]
		relType := edge.Type
		if relType == "" {
			relType = "RELATED_TO"
		}
		lines = append(lines, fmt.Sprintf("MATCH (a:Entity {id: %s}), (b:Entity {id: %s}) MERGE (a)-[r:%s]->(b) SET r.weight = %d;",
			cypherQuote(edge.Source), cypherQuote(edge.Target), relType, edge.Weight))
	}
	return strings.Join(lines, "\n") + "\n"
}

// ExportCypher writes graph.cypher into outDir and returns its path.
func ExportCypher(store *graph.Store, outDir string) (string, error) {
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		return "", err
	}
	path := filepath.Join(outDir, "graph.cypher")
	if err := os.WriteFile(path, []byte(Cypher(store)), 0o644); err != nil {
		return "", err
	}
	return path, nil
}
