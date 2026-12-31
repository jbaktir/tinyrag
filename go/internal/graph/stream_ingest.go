package graph

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
)

// StoreInfo describes an existing store without decoding its documents.
type StoreInfo struct {
	Exists  bool
	Version int
	Seed    int64
	DocSHAs map[string]string
}

// ScanStore streams the store header and document sha256 hashes. A missing
// file returns Exists false with an empty DocSHAs map.
func ScanStore(path string) (StoreInfo, error) {
	info := StoreInfo{Version: StoreVersion, DocSHAs: map[string]string{}}
	file, err := os.Open(path)
	if err != nil {
		if os.IsNotExist(err) {
			return info, nil
		}
		return info, err
	}
	defer file.Close()
	info.Exists = true
	info.Version = 0
	decoder := json.NewDecoder(bufio.NewReaderSize(file, 1<<20))
	tok, err := decoder.Token()
	if err != nil {
		return info, fmt.Errorf("store %s is not valid JSON: %w", path, err)
	}
	if delim, ok := tok.(json.Delim); !ok || delim != '{' {
		return info, fmt.Errorf("store %s is not a JSON object", path)
	}
	for decoder.More() {
		keyTok, err := decoder.Token()
		if err != nil {
			return info, fmt.Errorf("store %s is not valid JSON: %w", path, err)
		}
		key, _ := keyTok.(string)
		switch key {
		case "version":
			if err := decoder.Decode(&info.Version); err != nil {
				return info, fmt.Errorf("store %s version: %w", path, err)
			}
		case "seed":
			if err := decoder.Decode(&info.Seed); err != nil {
				return info, fmt.Errorf("store %s seed: %w", path, err)
			}
		case "documents":
			docs := map[string]struct {
				SHA256 string `json:"sha256"`
			}{}
			if err := decoder.Decode(&docs); err != nil {
				return info, fmt.Errorf("store %s documents: %w", path, err)
			}
			for id, doc := range docs {
				info.DocSHAs[id] = doc.SHA256
			}
		default:
			if err := SkipJSONValue(decoder); err != nil {
				return info, fmt.Errorf("store %s field %s: %w", path, key, err)
			}
		}
	}
	return info, nil
}

// IngestMode selects what StreamIngest does with one document id.
const (
	KeepOld    = iota // copy the old document, entities and relations
	ReplaceDoc        // use the decision records
	RemoveDoc         // leave the document out
)

// IngestDecision tells StreamIngest what to do with one document id.
type IngestDecision struct {
	Mode      int
	Document  *Document
	Entities  []DocEntity
	Relations []DocRelation
}

// sectionReader reads one top-level JSON object field in key order.
type sectionReader struct {
	file    *os.File
	decoder *json.Decoder
	cur     string
	hasCur  bool
	done    bool
}

func openSection(path, section string) (*sectionReader, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	decoder := json.NewDecoder(bufio.NewReaderSize(file, 1<<20))
	tok, err := decoder.Token()
	if err != nil {
		file.Close()
		return nil, fmt.Errorf("store %s is not valid JSON: %w", path, err)
	}
	if delim, ok := tok.(json.Delim); !ok || delim != '{' {
		file.Close()
		return nil, fmt.Errorf("store %s is not a JSON object", path)
	}
	for decoder.More() {
		keyTok, err := decoder.Token()
		if err != nil {
			file.Close()
			return nil, err
		}
		key, _ := keyTok.(string)
		if key == section {
			// Consume the opening brace so decoder.More() and Token() work
			// inside the section object.
			valueTok, err := decoder.Token()
			if err != nil {
				file.Close()
				return nil, err
			}
			if delim, ok := valueTok.(json.Delim); !ok || delim != '{' {
				file.Close()
				return nil, fmt.Errorf("store %s field %s is not an object", path, section)
			}
			return &sectionReader{file: file, decoder: decoder}, nil
		}
		if err := SkipJSONValue(decoder); err != nil {
			file.Close()
			return nil, err
		}
	}
	file.Close()
	return &sectionReader{done: true}, nil
}

func (r *sectionReader) close() {
	if r.file != nil {
		r.file.Close()
	}
}

func (r *sectionReader) advance() error {
	if r.done || r.hasCur {
		return nil
	}
	if r.decoder != nil && r.decoder.More() {
		tok, err := r.decoder.Token()
		if err != nil {
			return err
		}
		key, _ := tok.(string)
		r.cur = key
		r.hasCur = true
		return nil
	}
	r.done = true
	return nil
}

// take positions the reader at docID. When it returns true the caller must
// consume the value (Decode or SkipJSONValue) and call consume.
func (r *sectionReader) take(docID string) (bool, error) {
	for {
		if err := r.advance(); err != nil {
			return false, err
		}
		if r.done {
			return false, nil
		}
		if r.cur == docID {
			return true, nil
		}
		if r.cur > docID {
			return false, nil
		}
		if err := SkipJSONValue(r.decoder); err != nil {
			return false, err
		}
		r.hasCur = false
	}
}

func (r *sectionReader) consume() {
	r.hasCur = false
}

// sectionSpool collects formatted map entries for one store section on disk.
type sectionSpool struct {
	file   *os.File
	writer *bufio.Writer
	first  bool
	path   string
}

func newSpool(path string) (*sectionSpool, error) {
	file, err := os.Create(path)
	if err != nil {
		return nil, err
	}
	return &sectionSpool{file: file, writer: bufio.NewWriterSize(file, 1<<20), first: true, path: path}, nil
}

func (s *sectionSpool) add(key string, value any) error {
	raw, err := json.MarshalIndent(value, "    ", "  ")
	if err != nil {
		return err
	}
	return writeEntryRaw(s.writer, &s.first, key, raw)
}

func (s *sectionSpool) finish() error {
	if s.writer != nil {
		if err := s.writer.Flush(); err != nil {
			return err
		}
		s.writer = nil
	}
	if s.file != nil {
		err := s.file.Close()
		s.file = nil
		return err
	}
	return nil
}

func (s *sectionSpool) copyTo(destination io.Writer) error {
	file, err := os.Open(s.path)
	if err != nil {
		return err
	}
	defer file.Close()
	_, err = io.Copy(destination, file)
	return err
}

func writeEntryRaw(writer *bufio.Writer, first *bool, key string, raw []byte) error {
	if !*first {
		if _, err := writer.WriteString(",\n"); err != nil {
			return err
		}
	}
	*first = false
	rawKey, err := json.Marshal(key)
	if err != nil {
		return err
	}
	if _, err := writer.WriteString("    "); err != nil {
		return err
	}
	if _, err := writer.Write(rawKey); err != nil {
		return err
	}
	if _, err := writer.WriteString(": "); err != nil {
		return err
	}
	_, err = writer.Write(raw)
	return err
}

func readMeta(path string) (Communities, map[string]*Summary, error) {
	communities := Communities{Assignments: map[string]int{}, Members: map[string][]string{}}
	summaries := map[string]*Summary{}
	file, err := os.Open(path)
	if err != nil {
		return communities, summaries, err
	}
	defer file.Close()
	decoder := json.NewDecoder(bufio.NewReaderSize(file, 1<<20))
	tok, err := decoder.Token()
	if err != nil {
		return communities, summaries, err
	}
	if delim, ok := tok.(json.Delim); !ok || delim != '{' {
		return communities, summaries, fmt.Errorf("store %s is not a JSON object", path)
	}
	for decoder.More() {
		keyTok, err := decoder.Token()
		if err != nil {
			return communities, summaries, err
		}
		key, _ := keyTok.(string)
		switch key {
		case "communities":
			if err := decoder.Decode(&communities); err != nil {
				return communities, summaries, err
			}
		case "summaries":
			if err := decoder.Decode(&summaries); err != nil {
				return communities, summaries, err
			}
		default:
			if err := SkipJSONValue(decoder); err != nil {
				return communities, summaries, err
			}
		}
	}
	if communities.Assignments == nil {
		communities.Assignments = map[string]int{}
	}
	if communities.Members == nil {
		communities.Members = map[string][]string{}
	}
	if summaries == nil {
		summaries = map[string]*Summary{}
	}
	return communities, summaries, nil
}

func writeRawValue(writer *bufio.Writer, name string, raw []byte) error {
	rawName, err := json.Marshal(name)
	if err != nil {
		return err
	}
	if _, err := writer.WriteString("  "); err != nil {
		return err
	}
	if _, err := writer.Write(rawName); err != nil {
		return err
	}
	if _, err := writer.WriteString(": "); err != nil {
		return err
	}
	_, err = writer.Write(raw)
	return err
}

func writeSpoolSection(writer *bufio.Writer, name string, spool *sectionSpool) error {
	if spool.first {
		return writeRawValue(writer, name, []byte("{}"))
	}
	rawName, err := json.Marshal(name)
	if err != nil {
		return err
	}
	if _, err := writer.WriteString("  "); err != nil {
		return err
	}
	if _, err := writer.Write(rawName); err != nil {
		return err
	}
	if _, err := writer.WriteString(": {\n"); err != nil {
		return err
	}
	if err := spool.copyTo(writer); err != nil {
		return err
	}
	_, err = writer.WriteString("\n  }")
	return err
}

func writeSortedRecords(writer *bufio.Writer, name string, keys []string, value func(string) (any, error)) error {
	if len(keys) == 0 {
		return writeRawValue(writer, name, []byte("{}"))
	}
	rawName, err := json.Marshal(name)
	if err != nil {
		return err
	}
	if _, err := writer.WriteString("  "); err != nil {
		return err
	}
	if _, err := writer.Write(rawName); err != nil {
		return err
	}
	if _, err := writer.WriteString(": {\n"); err != nil {
		return err
	}
	first := true
	for _, key := range keys {
		item, err := value(key)
		if err != nil {
			return err
		}
		raw, err := json.MarshalIndent(item, "    ", "  ")
		if err != nil {
			return err
		}
		if err := writeEntryRaw(writer, &first, key, raw); err != nil {
			return err
		}
	}
	_, err = writer.WriteString("\n  }")
	return err
}

// StreamIngest rewrites the store at storePath atomically. ids must be sorted
// and include every old and new doc id. Old sections are read one document at a
// time: unchanged docs are copied, replaced docs use the decision records, and
// removed docs are left out. When preserveMeta is false, communities and
// summaries are cleared as PutDocument does; when true they are copied from
// the old store.
func StreamIngest(storePath string, version int, seed int64, ids []string, preserveMeta bool, next func(docID string) (IngestDecision, error)) (Stats, error) {
	stats := Stats{}
	info, err := ScanStore(storePath)
	if err != nil {
		return stats, err
	}
	if dir := filepath.Dir(storePath); dir != "" {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return stats, err
		}
	}
	tempDir, err := os.MkdirTemp("", "tinyrag-ingest-")
	if err != nil {
		return stats, err
	}
	defer os.RemoveAll(tempDir)

	docSpool, err := newSpool(filepath.Join(tempDir, "documents"))
	if err != nil {
		return stats, err
	}
	entSpool, err := newSpool(filepath.Join(tempDir, "doc_entities"))
	if err != nil {
		return stats, err
	}
	relSpool, err := newSpool(filepath.Join(tempDir, "doc_relations"))
	if err != nil {
		return stats, err
	}
	spools := []*sectionSpool{docSpool, entSpool, relSpool}
	closeSpools := func() {
		for _, spool := range spools {
			spool.finish()
			spool.file = nil
		}
	}
	defer func() {
		for _, spool := range spools {
			if spool.file != nil || spool.writer != nil {
				spool.finish()
			}
		}
	}()

	var docSec, entSec, relSec *sectionReader
	if info.Exists {
		docSec, err = openSection(storePath, "documents")
		if err != nil {
			return stats, err
		}
		defer docSec.close()
		entSec, err = openSection(storePath, "doc_entities")
		if err != nil {
			return stats, err
		}
		defer entSec.close()
		relSec, err = openSection(storePath, "doc_relations")
		if err != nil {
			return stats, err
		}
		defer relSec.close()
	}

	folder := NewFolder()
	for _, docID := range ids {
		decision, err := next(docID)
		if err != nil {
			return stats, err
		}
		// Always advance the old readers past this doc id and drop old values
		// unless this doc is kept.
		oldDocument := Document{}
		hasOldDocument := false
		if docSec != nil {
			found, err := docSec.take(docID)
			if err != nil {
				return stats, fmt.Errorf("store %s documents: %w", storePath, err)
			}
			if found {
				if decision.Mode == KeepOld {
					if err := docSec.decoder.Decode(&oldDocument); err != nil {
						return stats, fmt.Errorf("store %s documents: %w", storePath, err)
					}
					hasOldDocument = true
				} else if err := SkipJSONValue(docSec.decoder); err != nil {
					return stats, fmt.Errorf("store %s documents: %w", storePath, err)
				}
				docSec.consume()
			}
		}
		oldEntities := []DocEntity{}
		hasOldEntities := false
		if entSec != nil {
			found, err := entSec.take(docID)
			if err != nil {
				return stats, fmt.Errorf("store %s doc_entities: %w", storePath, err)
			}
			if found {
				if decision.Mode == KeepOld {
					if err := entSec.decoder.Decode(&oldEntities); err != nil {
						return stats, fmt.Errorf("store %s doc_entities: %w", storePath, err)
					}
					hasOldEntities = true
				} else if err := SkipJSONValue(entSec.decoder); err != nil {
					return stats, fmt.Errorf("store %s doc_entities: %w", storePath, err)
				}
				entSec.consume()
			}
		}
		oldRelations := []DocRelation{}
		hasOldRelations := false
		if relSec != nil {
			found, err := relSec.take(docID)
			if err != nil {
				return stats, fmt.Errorf("store %s doc_relations: %w", storePath, err)
			}
			if found {
				if decision.Mode == KeepOld {
					if err := relSec.decoder.Decode(&oldRelations); err != nil {
						return stats, fmt.Errorf("store %s doc_relations: %w", storePath, err)
					}
					hasOldRelations = true
				} else if err := SkipJSONValue(relSec.decoder); err != nil {
					return stats, fmt.Errorf("store %s doc_relations: %w", storePath, err)
				}
				relSec.consume()
			}
		}

		switch decision.Mode {
		case KeepOld:
			if !hasOldDocument {
				return stats, fmt.Errorf("store %s has no document %s to keep", storePath, docID)
			}
			if err := docSpool.add(docID, oldDocument); err != nil {
				return stats, err
			}
			if hasOldEntities {
				if err := entSpool.add(docID, oldEntities); err != nil {
					return stats, err
				}
				folder.AddEntities(oldEntities)
			}
			if hasOldRelations {
				if err := relSpool.add(docID, oldRelations); err != nil {
					return stats, err
				}
				folder.AddRelations(oldRelations)
			}
			stats.Documents++
			stats.Chunks += len(oldDocument.Chunks)
		case ReplaceDoc:
			document := decision.Document
			if document == nil {
				return stats, fmt.Errorf("store ingest: replace for %s has no document", docID)
			}
			if document.Chunks == nil {
				document.Chunks = []Chunk{}
			}
			entities := decision.Entities
			if entities == nil {
				entities = []DocEntity{}
			}
			relations := decision.Relations
			if relations == nil {
				relations = []DocRelation{}
			}
			if err := docSpool.add(docID, document); err != nil {
				return stats, err
			}
			if err := entSpool.add(docID, entities); err != nil {
				return stats, err
			}
			if err := relSpool.add(docID, relations); err != nil {
				return stats, err
			}
			folder.AddEntities(entities)
			folder.AddRelations(relations)
			stats.Documents++
			stats.Chunks += len(document.Chunks)
		case RemoveDoc:
			// Nothing to write or fold.
		default:
			return stats, fmt.Errorf("store ingest: unknown mode %d for %s", decision.Mode, docID)
		}
	}
	closeSpools()

	nodes, edges := folder.Finish()
	stats.Nodes = len(nodes)
	stats.Edges = len(edges)
	communities := Communities{Assignments: map[string]int{}, Members: map[string][]string{}}
	summaries := map[string]*Summary{}
	if preserveMeta && info.Exists {
		communities, summaries, err = readMeta(storePath)
		if err != nil {
			return stats, err
		}
	}
	stats.Communities = len(communities.Members)
	stats.Summaries = len(summaries)

	target := storePath + ".tmp"
	out, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		return stats, err
	}
	writer := bufio.NewWriterSize(out, 1<<20)
	fail := func(err error) (Stats, error) {
		out.Close()
		os.Remove(target)
		return stats, err
	}
	write := func(text string) error {
		_, err := writer.WriteString(text)
		return err
	}
	if err := write("{\n"); err != nil {
		return fail(err)
	}
	if err := write(fmt.Sprintf("  \"version\": %d,\n", version)); err != nil {
		return fail(err)
	}
	if err := write(fmt.Sprintf("  \"seed\": %d,\n", seed)); err != nil {
		return fail(err)
	}
	sectionNames := []string{"documents", "doc_entities", "doc_relations"}
	sectionSpools := []*sectionSpool{docSpool, entSpool, relSpool}
	for i, name := range sectionNames {
		if err := writeSpoolSection(writer, name, sectionSpools[i]); err != nil {
			return fail(err)
		}
		if err := write(",\n"); err != nil {
			return fail(err)
		}
	}
	nodeIDs := make([]string, 0, len(nodes))
	for id := range nodes {
		nodeIDs = append(nodeIDs, id)
	}
	sort.Strings(nodeIDs)
	if err := writeSortedRecords(writer, "nodes", nodeIDs, func(key string) (any, error) { return nodes[key], nil }); err != nil {
		return fail(err)
	}
	if err := write(",\n"); err != nil {
		return fail(err)
	}
	edgeKeys := make([]string, 0, len(edges))
	for key := range edges {
		edgeKeys = append(edgeKeys, key)
	}
	sort.Strings(edgeKeys)
	if err := writeSortedRecords(writer, "edges", edgeKeys, func(key string) (any, error) { return edges[key], nil }); err != nil {
		return fail(err)
	}
	if err := write(",\n"); err != nil {
		return fail(err)
	}
	rawCommunities, err := json.MarshalIndent(communities, "  ", "  ")
	if err != nil {
		return fail(err)
	}
	if err := writeRawValue(writer, "communities", rawCommunities); err != nil {
		return fail(err)
	}
	if err := write(",\n"); err != nil {
		return fail(err)
	}
	rawSummaries, err := json.MarshalIndent(summaries, "  ", "  ")
	if err != nil {
		return fail(err)
	}
	if err := writeRawValue(writer, "summaries", rawSummaries); err != nil {
		return fail(err)
	}
	if err := write("\n}\n"); err != nil {
		return fail(err)
	}
	if err := writer.Flush(); err != nil {
		return fail(err)
	}
	if err := out.Close(); err != nil {
		os.Remove(target)
		return stats, err
	}
	if err := os.Rename(target, storePath); err != nil {
		os.Remove(target)
		return stats, err
	}
	return stats, nil
}
