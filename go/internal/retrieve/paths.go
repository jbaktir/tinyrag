package retrieve

import (
	"strings"

	"github.com/jbaktir/tinyrag/internal/index"
	"github.com/jbaktir/tinyrag/internal/textutil"
)

// PathRelevance counts distinct query terms found in non-seed node names and
// relation types.
func PathRelevance(path index.Path, queryTerms []string) int {
	tokens := []string{}
	for _, name := range path.NodeNames {
		if len(path.NodeNames) > 0 && name == path.NodeNames[0] {
			continue
		}
		tokens = append(tokens, textutil.ContentWords(name)...)
	}
	for _, edge := range path.Edges {
		for _, token := range strings.Split(strings.ToLower(edge.Type), "_") {
			if token != "" {
				tokens = append(tokens, token)
			}
		}
	}
	seen := map[string]bool{}
	hits := 0
	for _, term := range queryTerms {
		if seen[term] {
			continue
		}
		seen[term] = true
		for _, token := range tokens {
			if textutil.TermMatches(term, token) {
				hits++
				break
			}
		}
	}
	return hits
}
