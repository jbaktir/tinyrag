package retrieve

import (
	"sort"
	"strings"

	"github.com/jbaktir/tinyrag/internal/index"
	"github.com/jbaktir/tinyrag/internal/textutil"
)

// FindSeedNodes links query text to nodes by exact name/alias match, then by
// name tokens. Returns node indexes and ids.
func FindSeedNodes(view *index.View, query string, maxSeeds int) []uint32 {
	queryLower := strings.ToLower(query)
	queryTerms := textutil.ContentWords(query)
	type scored struct {
		score float64
		node  uint32
		id    string
	}
	items := []scored{}
	for i := 0; i < view.NodeCount(); i++ {
		node := uint32(i)
		names := append([]string{view.NodeName(node)}, view.NodeAliases(node)...)
		best := 0.0
		for _, name := range names {
			lowerName := strings.ToLower(name)
			if textutil.HasPhrase(queryLower, lowerName) {
				value := 1.0 + float64(textutil.RuneLen(name))/100.0
				if value > best {
					best = value
				}
			}
		}
		if best <= 0.0 {
			nameTerms := textutil.ContentWords(view.NodeName(node))
			if len(nameTerms) > 0 {
				allMatch := true
				for _, term := range nameTerms {
					found := false
					for _, qterm := range queryTerms {
						if textutil.TermMatches(term, qterm) {
							found = true
							break
						}
					}
					if !found {
						allMatch = false
						break
					}
				}
				if allMatch {
					best = 0.6
				}
			}
		}
		if best > 0.0 {
			items = append(items, scored{best, node, view.NodeID(node)})
		}
	}
	sort.SliceStable(items, func(i, j int) bool {
		if items[i].score != items[j].score {
			return items[i].score > items[j].score
		}
		return items[i].id < items[j].id
	})
	if len(items) > maxSeeds {
		items = items[:maxSeeds]
	}
	out := make([]uint32, len(items))
	for i, item := range items {
		out[i] = item.node
	}
	return out
}
