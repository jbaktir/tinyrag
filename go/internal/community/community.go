// Package community implements seeded Louvain community detection on an
// undirected weighted graph. It is deterministic for a given seed.
package community

import (
	"math"
	"sort"
	"strconv"

	"github.com/jbaktir/tinyrag/internal/graph"
)

type rng struct {
	state uint64
}

func newRNG(seed int64) *rng {
	return &rng{state: uint64(seed) + 0x9e3779b97f4a7c15}
}

func (r *rng) next() uint64 {
	r.state += 0x9e3779b97f4a7c15
	z := r.state
	z = (z ^ (z >> 30)) * 0xbf58476d1ce4e5b9
	z = (z ^ (z >> 27)) * 0x94d049bb133111eb
	return z ^ (z >> 31)
}

func (r *rng) intn(n int) int {
	if n <= 0 {
		return 0
	}
	return int(r.next() % uint64(n))
}

func (r *rng) shuffle(items []string) {
	for i := len(items) - 1; i > 0; i-- {
		j := r.intn(i + 1)
		items[i], items[j] = items[j], items[i]
	}
}

func sortedKeys(m map[string]map[string]float64) []string {
	keys := make([]string, 0, len(m))
	for key := range m {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

func oneLevel(adj map[string]map[string]float64, resolution float64, r *rng, maxPasses int) (map[string]int, bool) {
	keys := sortedKeys(adj)
	order := append([]string{}, keys...)
	r.shuffle(order)
	community := map[string]int{}
	degree := map[string]float64{}
	totalM2 := 0.0
	for index, node := range keys {
		community[node] = index
		weightSum := 0.0
		for _, weight := range adj[node] {
			weightSum += weight
		}
		degree[node] = weightSum
		totalM2 += weightSum
	}
	if totalM2 <= 0.0 {
		return community, false
	}
	communityTotal := map[int]float64{}
	for _, node := range keys {
		communityTotal[community[node]] += degree[node]
	}
	movedAny := false
	for pass := 0; pass < maxPasses; pass++ {
		improved := false
		for _, node := range order {
			current := community[node]
			weightsTo := map[int]float64{}
			for other, weight := range adj[node] {
				if other == node {
					continue
				}
				cid := community[other]
				weightsTo[cid] += weight
			}
			communityTotal[current] -= degree[node]
			bestCID := current
			bestGain := weightsTo[current] - resolution*degree[node]*communityTotal[current]/totalM2
			cids := make([]int, 0, len(weightsTo))
			for cid := range weightsTo {
				cids = append(cids, cid)
			}
			sort.Ints(cids)
			for _, cid := range cids {
				if cid == current {
					continue
				}
				gain := weightsTo[cid] - resolution*degree[node]*communityTotal[cid]/totalM2
				if gain > bestGain+1e-12 {
					bestGain = gain
					bestCID = cid
				}
			}
			communityTotal[bestCID] += degree[node]
			if bestCID != current {
				community[node] = bestCID
				improved = true
				movedAny = true
			}
		}
		if !improved {
			break
		}
	}
	return community, movedAny
}

func aggregate(adj map[string]map[string]float64, community map[string]int) map[string]map[string]float64 {
	next := map[string]map[string]float64{}
	keys := sortedKeys(adj)
	for _, node := range keys {
		cidNode := strconv.Itoa(community[node])
		if next[cidNode] == nil {
			next[cidNode] = map[string]float64{}
		}
		others := make([]string, 0, len(adj[node]))
		for other := range adj[node] {
			others = append(others, other)
		}
		sort.Strings(others)
		for _, other := range others {
			weight := adj[node][other]
			cidOther := strconv.Itoa(community[other])
			if next[cidOther] == nil {
				next[cidOther] = map[string]float64{}
			}
			if cidNode == cidOther {
				if weight > 0.0 {
					next[cidNode][cidNode] += weight
				}
			} else {
				next[cidNode][cidOther] += weight
			}
		}
	}
	return next
}

func modularity(adj map[string]map[string]float64, assignments map[string]int, resolution float64) float64 {
	totalM2 := 0.0
	for node := range adj {
		for other, weight := range adj[node] {
			if other == node {
				continue
			}
			totalM2 += weight
		}
	}
	if totalM2 <= 0.0 {
		return 0.0
	}
	internal := map[int]float64{}
	total := map[int]float64{}
	for node := range adj {
		cid := assignments[node]
		for other, weight := range adj[node] {
			if other == node {
				continue
			}
			total[cid] += weight
			if assignments[other] == cid {
				internal[cid] += weight
			}
		}
	}
	q := 0.0
	for cid := range total {
		q += internal[cid]/totalM2 - resolution*(total[cid]/totalM2)*(total[cid]/totalM2)
	}
	return q
}

// Result is one Louvain run.
type Result struct {
	Assignments map[string]int `json:"assignments"`
	Modularity  float64        `json:"modularity"`
	Levels      int            `json:"levels"`
}

func renumber(partition map[string]int) map[string]int {
	groups := map[int][]string{}
	nodes := make([]string, 0, len(partition))
	for node := range partition {
		nodes = append(nodes, node)
	}
	sort.Strings(nodes)
	for _, node := range nodes {
		cid := partition[node]
		groups[cid] = append(groups[cid], node)
	}
	groupList := make([][]string, 0, len(groups))
	for _, members := range groups {
		groupList = append(groupList, members)
	}
	sort.SliceStable(groupList, func(i, j int) bool {
		if len(groupList[i]) != len(groupList[j]) {
			return len(groupList[i]) > len(groupList[j])
		}
		return groupList[i][0] < groupList[j][0]
	})
	assignments := map[string]int{}
	for index, members := range groupList {
		for _, node := range members {
			assignments[node] = index
		}
	}
	return assignments
}

// Louvain runs seeded Louvain on a symmetric weighted adjacency map.
func Louvain(adjacency map[string]map[string]float64, seed int64, resolution float64, maxLevels, maxPasses int) Result {
	r := newRNG(seed)
	original := sortedKeys(adjacency)
	membership := map[string]string{}
	for _, node := range original {
		membership[node] = node
	}
	current := map[string]map[string]float64{}
	for _, node := range original {
		neighbors := map[string]float64{}
		for other, weight := range adjacency[node] {
			if weight <= 0 {
				continue
			}
			if other == node {
				neighbors[other] += 2.0 * weight
			} else {
				neighbors[other] += weight
			}
		}
		current[node] = neighbors
	}
	levels := 0
	for level := 0; level < maxLevels; level++ {
		if len(current) == 0 {
			break
		}
		community, moved := oneLevel(current, resolution, r, maxPasses)
		levels++
		for node := range membership {
			membership[node] = strconv.Itoa(community[membership[node]])
		}
		if !moved {
			break
		}
		current = aggregate(current, community)
	}
	raw := map[string]int{}
	for _, node := range original {
		value, err := strconv.Atoi(membership[node])
		if err != nil {
			value = 0
		}
		raw[node] = value
	}
	assignments := renumber(raw)
	score := modularity(adjacency, assignments, resolution)
	return Result{Assignments: assignments, Modularity: math.Round(score*10000) / 10000, Levels: levels}
}

// BuildInfo is the summary of a community build.
type BuildInfo struct {
	Communities int            `json:"communities"`
	Modularity  float64        `json:"modularity"`
	Levels      int            `json:"levels"`
	Seed        int64          `json:"seed"`
	Resolution  float64        `json:"resolution"`
	Sizes       map[string]int `json:"sizes"`
}

// DetectCommunities runs Louvain on the store and writes communities.
// It clears summaries. A nil seed uses the store seed.
func DetectCommunities(store *graph.Store, seedPtr *int64, resolution float64) BuildInfo {
	seed := store.Seed
	if seedPtr != nil {
		seed = *seedPtr
	}
	adjacency := store.Adjacency()
	result := Louvain(adjacency, seed, resolution, 10, 20)
	assignments := result.Assignments
	grouped := map[int][]string{}
	for nodeID, cid := range assignments {
		grouped[cid] = append(grouped[cid], nodeID)
	}
	members := map[string][]string{}
	sizes := map[string]int{}
	for cid, ids := range grouped {
		sort.SliceStable(ids, func(i, j int) bool {
			a := store.Nodes[ids[i]]
			b := store.Nodes[ids[j]]
			nameA, nameB := "", ""
			if a != nil {
				nameA = a.Name
			}
			if b != nil {
				nameB = b.Name
			}
			return toLowerName(nameA) < toLowerName(nameB)
		})
		key := strconv.Itoa(cid)
		members[key] = ids
		sizes[key] = len(ids)
	}
	store.Communities = graph.Communities{
		Algorithm: "louvain", Seed: seed, Resolution: resolution,
		Modularity: result.Modularity, Levels: result.Levels,
		Assignments: assignments, Members: members,
	}
	store.Summaries = map[string]*graph.Summary{}
	return BuildInfo{
		Communities: len(members), Modularity: result.Modularity, Levels: result.Levels,
		Seed: seed, Resolution: resolution, Sizes: sizes,
	}
}

func toLowerName(name string) string {
	out := []byte(name)
	for i := range out {
		if out[i] >= 'A' && out[i] <= 'Z' {
			out[i] += 'a' - 'A'
		}
	}
	return string(out)
}
