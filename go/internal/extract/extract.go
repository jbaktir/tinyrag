// Package extract holds deterministic rule-based entity and relation
// extraction plus defensive parsing of model JSON.
package extract

import (
	"encoding/json"
	"regexp"
	"sort"
	"strings"

	"github.com/jbaktir/tinyrag/internal/textutil"
)

var capStopwords = makeSet(`
	the a an this that these those it its in on at for to from by with as if when while after
	before each every all some most many both one two three also however but and or so then
	there here he she they we you his her their our your my no not
`)

var orgSuffixes = makeSet(`labs lab institute inc corp company university foundation group`)

var capRe = regexp.MustCompile(`\b([A-Z][A-Za-z0-9'-]*(?:\s+[A-Z][A-Za-z0-9'-]*)*)`)
var clauseSplitRe = regexp.MustCompile(`;\s+|,\s+and\s+`)
var fenceRe = regexp.MustCompile("(?is)```(?:json)?\\s*(.*?)```")
var wsRunRe = regexp.MustCompile(`\s+`)
var nonAlnumRe = regexp.MustCompile(`[^A-Za-z0-9]+`)

// Cue is one relation cue phrase.
type Cue struct {
	Phrase  string
	Rel     string
	Passive bool
}

var cueTable = []Cue{
	{"is maintained by", "MAINTAINS", true},
	{"was maintained by", "MAINTAINS", true},
	{"is used by", "USES", true},
	{"is owned by", "OWNS", true},
	{"is built by", "BUILT", true},
	{"was built by", "BUILT", true},
	{"is led by", "LEADS", true},
	{"is designed by", "DESIGNED", true},
	{"was designed by", "DESIGNED", true},
	{"is employed by", "EMPLOYS", true},
	{"is indexed by", "INDEXES", true},
	{"is replaced by", "REPLACES", true},
	{"built by", "BUILT", true},
	{"designed by", "DESIGNED", true},
	{"maintained by", "MAINTAINS", true},
	{"depends on", "DEPENDS_ON", false},
	{"relies on", "DEPENDS_ON", false},
	{"is part of", "PART_OF", false},
	{"reads from", "READS_FROM", false},
	{"delivers to", "DELIVERS_TO", false},
	{"sends to", "SENDS_TO", false},
	{"writes to", "WRITES_TO", false},
	{"runs in", "RUNS_IN", false},
	{"runs on", "RUNS_ON", false},
	{"works from", "WORKS_FROM", false},
	{"works at", "WORKS_AT", false},
	{"is a", "IS_A", false},
	{"uses", "USES", false},
	{"use", "USES", false},
	{"maintains", "MAINTAINS", false},
	{"maintain", "MAINTAINS", false},
	{"stores", "STORES", false},
	{"store", "STORES", false},
	{"keeps", "STORES", false},
	{"indexes", "INDEXES", false},
	{"hosts", "HOSTS", false},
	{"employs", "EMPLOYS", false},
	{"employ", "EMPLOYS", false},
	{"leads", "LEADS", false},
	{"lead", "LEADS", false},
	{"owns", "OWNS", false},
	{"wrote", "WROTE", false},
	{"writes", "WRITES", false},
	{"designed", "DESIGNED", false},
	{"designs", "DESIGNS", false},
	{"built", "BUILT", false},
	{"reads", "READS", false},
	{"delivers", "DELIVERS_TO", false},
	{"shows", "SHOWS", false},
	{"replaced", "REPLACED", false},
	{"reviews", "REVIEWS", false},
	{"reviewed", "REVIEWS", false},
	{"contains", "CONTAINS", false},
	{"issues", "ISSUES", false},
}

var cueOrder = func() []Cue {
	out := append([]Cue{}, cueTable...)
	sort.SliceStable(out, func(i, j int) bool { return len(out[i].Phrase) > len(out[j].Phrase) })
	return out
}()

// Entity is one extracted entity.
type Entity struct {
	Name string `json:"name"`
	Type string `json:"type"`
}

// Relation is one extracted relation.
type Relation struct {
	Source   string `json:"source"`
	Type     string `json:"type"`
	Target   string `json:"target"`
	Evidence string `json:"evidence"`
}

// Result is the shared extraction output shape.
type Result struct {
	Entities  []Entity   `json:"entities"`
	Relations []Relation `json:"relations"`
	Method    string     `json:"method"`
}

type mention struct {
	name  string
	start int
	end   int
}

func makeSet(text string) map[string]bool {
	out := map[string]bool{}
	for _, word := range strings.Fields(text) {
		out[word] = true
	}
	return out
}

func isLowerWord(word string) bool {
	hasCased := false
	for _, r := range word {
		if r >= 'a' && r <= 'z' {
			hasCased = true
		} else if r >= 'A' && r <= 'Z' {
			return false
		}
	}
	return hasCased
}

func cleanCandidate(raw string) string {
	words := strings.Fields(raw)
	for len(words) > 0 && capStopwords[strings.ToLower(words[0])] && !isLowerWord(words[0]) {
		words = words[1:]
	}
	for len(words) > 0 && capStopwords[strings.ToLower(words[len(words)-1])] {
		words = words[:len(words)-1]
	}
	if len(words) == 0 {
		return ""
	}
	joined := strings.Trim(strings.Join(words, " "), " -'")
	if joined == "" {
		return ""
	}
	if len(words) == 1 && capStopwords[strings.ToLower(joined)] {
		return ""
	}
	return joined
}

// GuessType returns ORG for names with an organisation suffix.
func GuessType(name string) string {
	words := strings.Fields(name)
	if len(words) > 0 {
		last := strings.ToLower(strings.Trim(words[len(words)-1], ".,"))
		if orgSuffixes[last] {
			return "ORG"
		}
	}
	return "entity"
}

// ExtractEntitiesFromText returns (name, start, end) mentions in text order.
func ExtractEntitiesFromText(text string) []mention {
	found := []mention{}
	seen := map[string]bool{}
	lowerText := strings.ToLower(text)
	for _, loc := range capRe.FindAllStringSubmatchIndex(text, -1) {
		raw := text[loc[2]:loc[3]]
		cleaned := cleanCandidate(raw)
		if cleaned == "" {
			continue
		}
		start := loc[2]
		end := loc[3]
		lowerCleaned := strings.ToLower(cleaned)
		if strings.HasPrefix(lowerText[start:], lowerCleaned) {
			end = start + len(cleaned)
		} else {
			limit := loc[3] + 1
			if limit > len(lowerText) {
				limit = len(lowerText)
			}
			if start > limit {
				continue
			}
			pos := strings.Index(lowerText[start:limit], lowerCleaned)
			if pos < 0 {
				continue
			}
			start = start + pos
			end = start + len(cleaned)
		}
		key := lowerCleaned + "|" + itoa(start) + "|" + itoa(end)
		if seen[key] {
			continue
		}
		seen[key] = true
		found = append(found, mention{cleaned, start, end})
	}
	sort.SliceStable(found, func(i, j int) bool {
		if found[i].start != found[j].start {
			return found[i].start < found[j].start
		}
		return found[i].end < found[j].end
	})
	return found
}

func itoa(value int) string {
	if value == 0 {
		return "0"
	}
	digits := []byte{}
	neg := value < 0
	if neg {
		value = -value
	}
	for value > 0 {
		digits = append([]byte{byte('0' + value%10)}, digits...)
		value /= 10
	}
	if neg {
		return "-" + string(digits)
	}
	return string(digits)
}

func isLetterByte(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z')
}

func findPhraseCI(textLower, phraseLower string) []int {
	starts := []int{}
	from := 0
	for {
		idx := strings.Index(textLower[from:], phraseLower)
		if idx < 0 {
			return starts
		}
		start := from + idx
		end := start + len(phraseLower)
		beforeOK := start == 0 || !isLetterByte(textLower[start-1])
		afterOK := end == len(textLower) || !isLetterByte(textLower[end])
		if beforeOK && afterOK {
			starts = append(starts, start)
		}
		from = start + 1
		if from >= len(textLower) {
			return starts
		}
	}
}

type cueHit struct {
	start   int
	end     int
	rel     string
	passive bool
	phrase  string
}

func splitClauses(sentence string) []string {
	out := []string{}
	for _, part := range clauseSplitRe.Split(sentence, -1) {
		part = strings.TrimSpace(part)
		if part != "" {
			out = append(out, part)
		}
	}
	return out
}

func findCues(clause string) []cueHit {
	lower := strings.ToLower(clause)
	cues := []cueHit{}
	for _, cue := range cueOrder {
		phraseLower := strings.ToLower(cue.Phrase)
		for _, start := range findPhraseCI(lower, phraseLower) {
			cues = append(cues, cueHit{start, start + len(phraseLower), cue.Rel, cue.Passive, cue.Phrase})
		}
	}
	sort.SliceStable(cues, func(i, j int) bool {
		if cues[i].start != cues[j].start {
			return cues[i].start < cues[j].start
		}
		return (cues[i].end - cues[i].start) > (cues[j].end - cues[j].start)
	})
	return cues
}

// ExtractFromSentence extracts entities and relations from one sentence.
func ExtractFromSentence(sentence string) Result {
	entities := []Entity{}
	relations := []Relation{}
	for _, clause := range splitClauses(sentence) {
		ents := ExtractEntitiesFromText(clause)
		if len(ents) == 0 {
			continue
		}
		for _, ent := range ents {
			entities = append(entities, Entity{Name: ent.name, Type: GuessType(ent.name)})
		}
		cues := findCues(clause)
		if len(ents) < 2 || len(cues) == 0 {
			continue
		}
		for i := range ents {
			for j := range ents {
				if i == j {
					continue
				}
				subj := ents[i]
				obj := ents[j]
				if subj.start >= obj.start {
					continue
				}
				var best *cueHit
				for k := range cues {
					cue := &cues[k]
					if cue.start >= subj.end && cue.end <= obj.start {
						best = cue
					}
				}
				if best == nil {
					continue
				}
				source, target := subj.name, obj.name
				if best.passive {
					source, target = obj.name, subj.name
				}
				if strings.ToLower(source) == strings.ToLower(target) {
					continue
				}
				relations = append(relations, Relation{Source: source, Type: best.rel, Target: target, Evidence: clause})
			}
		}
	}
	seenEntities := map[string]bool{}
	uniqueEntities := []Entity{}
	for _, item := range entities {
		key := strings.ToLower(item.Name)
		if seenEntities[key] {
			continue
		}
		seenEntities[key] = true
		uniqueEntities = append(uniqueEntities, item)
	}
	seenRelations := map[string]bool{}
	uniqueRelations := []Relation{}
	for _, item := range relations {
		key := strings.ToLower(item.Source) + "|" + item.Type + "|" + strings.ToLower(item.Target)
		if seenRelations[key] {
			continue
		}
		seenRelations[key] = true
		uniqueRelations = append(uniqueRelations, item)
	}
	return Result{Entities: uniqueEntities, Relations: uniqueRelations}
}

// ExtractOffline extracts entities and relations with deterministic rules.
func ExtractOffline(text string) Result {
	entities := []Entity{}
	relations := []Relation{}
	seenEntities := map[string]bool{}
	seenRelations := map[string]bool{}
	for _, sentence := range textutil.SplitSentences(text) {
		result := ExtractFromSentence(sentence)
		for _, item := range result.Entities {
			key := strings.ToLower(item.Name)
			if seenEntities[key] {
				continue
			}
			seenEntities[key] = true
			entities = append(entities, item)
		}
		for _, item := range result.Relations {
			key := strings.ToLower(item.Source) + "|" + item.Type + "|" + strings.ToLower(item.Target)
			if seenRelations[key] {
				continue
			}
			seenRelations[key] = true
			relations = append(relations, item)
		}
	}
	return Result{Entities: entities, Relations: relations, Method: "offline-rules"}
}

// ExtractSystem is the prompt for model extraction.
const ExtractSystem = "You extract a small knowledge graph from text. Reply with JSON only, no prose: " +
	`{"entities":[{"name":"...","type":"..."}],"relations":[{"source":"...","type":"UPPER_SNAKE","target":"...","evidence":"short quote"}]}. ` +
	"Use entity names exactly as written in the text. Keep it small: at most 6 entities and 6 relations. " +
	"Relation types are short verbs like USES, MAINTAINS, STORES, DEPENDS_ON, PART_OF, LEADS, WORKS_AT."

func truncateRunes(s string, limit int) string {
	runes := []rune(s)
	if len(runes) <= limit {
		return s
	}
	return string(runes[:limit])
}

func emptyResult() Result {
	return Result{Entities: []Entity{}, Relations: []Relation{}, Method: "llm"}
}

// ParseExtractionJSON parses model output defensively. It never panics.
func ParseExtractionJSON(raw string) (Result, error) {
	if strings.TrimSpace(raw) == "" {
		return emptyResult(), errorf("empty model output")
	}
	text := strings.TrimSpace(raw)
	if fence := fenceRe.FindStringSubmatch(text); fence != nil {
		text = strings.TrimSpace(fence[1])
	}
	var payload any
	found := false
	for index := 0; index < len(text); index++ {
		if text[index] != '{' && text[index] != '[' {
			continue
		}
		decoder := json.NewDecoder(strings.NewReader(text[index:]))
		decoder.UseNumber()
		var candidate any
		if err := decoder.Decode(&candidate); err == nil {
			payload = candidate
			found = true
			break
		}
	}
	if !found {
		return emptyResult(), errorf("no JSON object found in model output")
	}
	if list, ok := payload.([]any); ok {
		payload = map[string]any{"entities": list, "relations": []any{}}
	}
	obj, ok := payload.(map[string]any)
	if !ok {
		return emptyResult(), errorf("JSON root is not an object")
	}
	entities := []Entity{}
	seenEntities := map[string]bool{}
	if rawEntities, ok := obj["entities"].([]any); ok {
		for _, item := range rawEntities {
			entry, ok := item.(map[string]any)
			if !ok {
				continue
			}
			name, ok := entry["name"].(string)
			if !ok {
				continue
			}
			name = strings.TrimSpace(wsRunRe.ReplaceAllString(name, " "))
			if name == "" || textutil.RuneLen(name) > 80 {
				continue
			}
			key := strings.ToLower(name)
			if seenEntities[key] {
				continue
			}
			seenEntities[key] = true
			entityType, ok := entry["type"].(string)
			entityType = strings.TrimSpace(entityType)
			if !ok || entityType == "" {
				entityType = "entity"
			}
			entities = append(entities, Entity{Name: name, Type: truncateRunes(entityType, 24)})
		}
	}
	relations := []Relation{}
	seenRelations := map[string]bool{}
	if rawRelations, ok := obj["relations"].([]any); ok {
		for _, item := range rawRelations {
			entry, ok := item.(map[string]any)
			if !ok {
				continue
			}
			source, okSource := entry["source"].(string)
			target, okTarget := entry["target"].(string)
			if !okSource || !okTarget {
				continue
			}
			source = strings.TrimSpace(wsRunRe.ReplaceAllString(source, " "))
			target = strings.TrimSpace(wsRunRe.ReplaceAllString(target, " "))
			if source == "" || target == "" || strings.ToLower(source) == strings.ToLower(target) {
				continue
			}
			relType, ok := entry["type"].(string)
			relType = strings.TrimSpace(relType)
			if !ok || relType == "" {
				relType = "RELATED_TO"
			}
			relType = strings.ToUpper(strings.Trim(nonAlnumRe.ReplaceAllString(relType, "_"), "_"))
			if relType == "" {
				relType = "RELATED_TO"
			}
			key := strings.ToLower(source) + "|" + relType + "|" + strings.ToLower(target)
			if seenRelations[key] {
				continue
			}
			seenRelations[key] = true
			evidence, ok := entry["evidence"].(string)
			if !ok {
				evidence = ""
			}
			evidence = truncateRunes(strings.TrimSpace(wsRunRe.ReplaceAllString(evidence, " ")), 240)
			relations = append(relations, Relation{Source: source, Type: relType, Target: target, Evidence: evidence})
		}
	}
	return Result{Entities: entities, Relations: relations, Method: "llm"}, nil
}

type parseError string

func (e parseError) Error() string { return string(e) }

func errorf(message string) error {
	return parseError(message)
}
