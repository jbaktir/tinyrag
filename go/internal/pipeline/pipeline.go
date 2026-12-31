// Package pipeline ingests a corpus folder: chunk, extract, update the graph
// incrementally by sha256.
package pipeline

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/jbaktir/tinyrag/internal/chunk"
	"github.com/jbaktir/tinyrag/internal/extract"
	"github.com/jbaktir/tinyrag/internal/graph"
	"github.com/jbaktir/tinyrag/internal/llm"
	"github.com/jbaktir/tinyrag/internal/textutil"
)

// Options controls ingestion.
type Options struct {
	Mode             string
	Client           *llm.Client
	MaxChars         int
	OverlapChars     int
	Seed             int64
	MaxExtractTokens int
}

// Tokens counts extraction tokens.
type Tokens struct {
	Prompt     int  `json:"prompt"`
	Completion int  `json:"completion"`
	Calls      int  `json:"calls"`
	Estimated  bool `json:"estimated"`
}

// Report describes one ingest run.
type Report struct {
	Corpus          string      `json:"corpus"`
	Store           string      `json:"store"`
	Extractor       string      `json:"extractor"`
	Added           []string    `json:"added"`
	Updated         []string    `json:"updated"`
	Skipped         []string    `json:"skipped"`
	Removed         []string    `json:"removed"`
	ChunksAdded     int         `json:"chunks_added"`
	Fallbacks       int         `json:"fallbacks"`
	FallbackReasons []string    `json:"fallback_reasons"`
	Tokens          Tokens      `json:"tokens"`
	LatencyMs       float64     `json:"latency_ms"`
	Stats           graph.Stats `json:"stats"`
}

// ListCorpusFiles returns sorted .md, .markdown and .txt files.
func ListCorpusFiles(corpusDir string) ([]string, error) {
	info, err := os.Stat(corpusDir)
	if err != nil || !info.IsDir() {
		return nil, fmt.Errorf("corpus folder not found: %s", corpusDir)
	}
	entries, err := os.ReadDir(corpusDir)
	if err != nil {
		return nil, err
	}
	files := []string{}
	for _, entry := range entries {
		if entry.IsDir() {
			continue
		}
		lower := strings.ToLower(entry.Name())
		if strings.HasSuffix(lower, ".md") || strings.HasSuffix(lower, ".markdown") || strings.HasSuffix(lower, ".txt") {
			files = append(files, filepath.Join(corpusDir, entry.Name()))
		}
	}
	sort.Strings(files)
	return files, nil
}

// DocIDFor maps a file path to its document id.
func DocIDFor(path string) string {
	base := filepath.Base(path)
	ext := filepath.Ext(base)
	return textutil.Slugify(strings.TrimSuffix(base, ext))
}

func extractRecords(chunks []graph.Chunk, opts Options) ([]graph.DocEntity, []graph.DocRelation, []string, Tokens) {
	entityOrder := []string{}
	entityMap := map[string]*graph.DocEntity{}
	relations := []graph.DocRelation{}
	seenRelations := map[string]bool{}
	fallbacks := []string{}
	tokens := Tokens{}

	addEntity := func(name, entityType, chunkID string) {
		key := strings.ToLower(name)
		record := entityMap[key]
		if record == nil {
			if entityType == "" {
				entityType = "entity"
			}
			record = &graph.DocEntity{Name: name, Type: entityType, ChunkIDs: []string{}}
			entityMap[key] = record
			entityOrder = append(entityOrder, key)
		} else if entityType != "" && entityType != "entity" && record.Type == "entity" {
			record.Type = entityType
		}
		for _, existing := range record.ChunkIDs {
			if existing == chunkID {
				return
			}
		}
		record.ChunkIDs = append(record.ChunkIDs, chunkID)
	}

	for _, item := range chunks {
		var result *extract.Result
		if opts.Mode == "llm" && opts.Client != nil {
			extracted, err, reply := llm.ExtractWithLLM(item.Text, opts.Client, opts.MaxExtractTokens)
			if reply != nil {
				tokens.Prompt += reply.PromptTokens
				tokens.Completion += reply.CompletionTokens
				tokens.Calls++
				if reply.Estimated {
					tokens.Estimated = true
				}
			}
			if err != nil {
				fallbacks = append(fallbacks, fmt.Sprintf("%s: %s", item.ID, err.Error()))
			} else if len(extracted.Entities) == 0 && len(extracted.Relations) == 0 {
				fallbacks = append(fallbacks, fmt.Sprintf("%s: empty extraction from model", item.ID))
			} else {
				result = &extracted
			}
		}
		if result == nil {
			offline := extract.ExtractOffline(item.Text)
			result = &offline
		}
		for _, ent := range result.Entities {
			addEntity(ent.Name, ent.Type, item.ID)
		}
		for _, rel := range result.Relations {
			addEntity(rel.Source, "entity", item.ID)
			addEntity(rel.Target, "entity", item.ID)
			key := strings.ToLower(rel.Source) + "|" + rel.Type + "|" + strings.ToLower(rel.Target)
			if seenRelations[key] {
				continue
			}
			seenRelations[key] = true
			evidence := rel.Evidence
			if evidence == "" {
				evidence = item.Text
				if len(evidence) > 160 {
					evidence = evidence[:160]
				}
			}
			relations = append(relations, graph.DocRelation{
				Source: rel.Source, Type: rel.Type, Target: rel.Target,
				ChunkID: item.ID, Evidence: evidence,
			})
		}
	}
	entities := []graph.DocEntity{}
	for _, key := range entityOrder {
		entities = append(entities, *entityMap[key])
	}
	return entities, relations, fallbacks, tokens
}

// IngestCorpus reads corpusDir and updates the store at storePath.
func IngestCorpus(corpusDir, storePath string, opts Options) (Report, error) {
	started := time.Now()
	if opts.MaxChars == 0 {
		opts.MaxChars = 480
	}
	if opts.OverlapChars == 0 {
		opts.OverlapChars = 80
	}
	if opts.Seed == 0 {
		opts.Seed = 42
	}
	if opts.MaxExtractTokens == 0 {
		opts.MaxExtractTokens = 260
	}
	files, err := ListCorpusFiles(corpusDir)
	if err != nil {
		return Report{}, err
	}
	extractorName := "offline-rules"
	if opts.Mode == "llm" {
		extractorName = "llm"
	}
	report := Report{
		Corpus: corpusDir, Store: storePath, Extractor: extractorName,
		Added: []string{}, Updated: []string{}, Skipped: []string{}, Removed: []string{},
		FallbackReasons: []string{},
	}
	// Read each corpus file once to hash it; changed files are read again when
	// they are extracted, so no corpus text is held across documents.
	type corpusDoc struct {
		path  string
		docID string
		sha   string
	}
	corpusDocs := []corpusDoc{}
	corpusByID := map[string]corpusDoc{}
	for _, path := range files {
		docID := DocIDFor(path)
		if _, exists := corpusByID[docID]; exists {
			return Report{}, fmt.Errorf("two corpus files map to the same doc id: %s", docID)
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			return Report{}, err
		}
		item := corpusDoc{path: path, docID: docID, sha: textutil.SHA256Text(string(raw))}
		corpusDocs = append(corpusDocs, item)
		corpusByID[docID] = item
	}
	info, err := graph.ScanStore(storePath)
	if err != nil {
		return Report{}, err
	}
	const (
		classAdded   = "added"
		classUpdated = "updated"
		classSkipped = "skipped"
		classRemoved = "removed"
	)
	classification := map[string]string{}
	changed := false
	for _, item := range corpusDocs {
		oldSHA, oldPresent := info.DocSHAs[item.docID]
		switch {
		case oldSHA != "" && oldSHA == item.sha:
			classification[item.docID] = classSkipped
			report.Skipped = append(report.Skipped, item.docID)
		case oldPresent:
			classification[item.docID] = classUpdated
			report.Updated = append(report.Updated, item.docID)
			changed = true
		default:
			classification[item.docID] = classAdded
			report.Added = append(report.Added, item.docID)
			changed = true
		}
	}
	oldIDs := make([]string, 0, len(info.DocSHAs))
	for docID := range info.DocSHAs {
		oldIDs = append(oldIDs, docID)
	}
	sort.Strings(oldIDs)
	for _, docID := range oldIDs {
		if _, inCorpus := corpusByID[docID]; !inCorpus {
			classification[docID] = classRemoved
			report.Removed = append(report.Removed, docID)
			changed = true
		}
	}
	idSet := map[string]bool{}
	for docID := range info.DocSHAs {
		idSet[docID] = true
	}
	for docID := range corpusByID {
		idSet[docID] = true
	}
	ids := make([]string, 0, len(idSet))
	for docID := range idSet {
		ids = append(ids, docID)
	}
	sort.Strings(ids)
	version := info.Version
	if !info.Exists {
		version = graph.StoreVersion
	}
	seed := info.Seed
	if len(info.DocSHAs) == 0 {
		seed = opts.Seed
	}
	stats, err := graph.StreamIngest(storePath, version, seed, ids, !changed, func(docID string) (graph.IngestDecision, error) {
		switch classification[docID] {
		case classSkipped:
			return graph.IngestDecision{Mode: graph.KeepOld}, nil
		case classRemoved:
			return graph.IngestDecision{Mode: graph.RemoveDoc}, nil
		}
		item := corpusByID[docID]
		raw, err := os.ReadFile(item.path)
		if err != nil {
			return graph.IngestDecision{}, err
		}
		text := string(raw)
		chunks, err := chunk.ChunkDocument(docID, text, opts.MaxChars, opts.OverlapChars)
		if err != nil {
			return graph.IngestDecision{}, err
		}
		entities, relations, fallbacks, tokens := extractRecords(chunks, opts)
		relPath, err := filepath.Rel(corpusDir, item.path)
		if err != nil {
			relPath = filepath.Base(item.path)
		}
		report.ChunksAdded += len(chunks)
		report.Fallbacks += len(fallbacks)
		report.FallbackReasons = append(report.FallbackReasons, fallbacks...)
		report.Tokens.Prompt += tokens.Prompt
		report.Tokens.Completion += tokens.Completion
		report.Tokens.Calls += tokens.Calls
		if tokens.Estimated {
			report.Tokens.Estimated = true
		}
		return graph.IngestDecision{
			Mode:     graph.ReplaceDoc,
			Document: &graph.Document{ID: docID, Path: relPath, SHA256: item.sha, Extractor: extractorName, Chunks: chunks},
			Entities: entities, Relations: relations,
		}, nil
	})
	if err != nil {
		return Report{}, err
	}
	report.LatencyMs = float64(time.Since(started).Microseconds()) / 1000.0
	report.Stats = stats
	return report, nil
}
