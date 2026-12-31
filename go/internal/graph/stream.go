package graph

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"strings"
)

// SkipJSONValue consumes one JSON value from dec without keeping it in memory.
func SkipJSONValue(dec *json.Decoder) error {
	tok, err := dec.Token()
	if err != nil {
		return err
	}
	delim, ok := tok.(json.Delim)
	if !ok {
		return nil
	}
	switch delim {
	case '{':
		for dec.More() {
			if _, err := dec.Token(); err != nil {
				return err
			}
			if err := SkipJSONValue(dec); err != nil {
				return err
			}
		}
		_, err = dec.Token()
		return err
	case '[':
		for dec.More() {
			if err := SkipJSONValue(dec); err != nil {
				return err
			}
		}
		_, err = dec.Token()
		return err
	}
	return nil
}

// LoadForCommunities streams the store and keeps only seed, nodes and edges.
// Per-document records, chunks and summaries are skipped without decoding.
func LoadForCommunities(path string) (*Store, error) {
	return loadPartial(path, false)
}

// LoadForIndex streams the store and keeps only documents (chunks), nodes and
// edges. Per-document entity/relation records, communities and summaries are
// skipped without decoding, which keeps the index build small in memory.
func LoadForIndex(path string) (*Store, error) {
	return loadPartial(path, true)
}

func loadPartial(path string, keepDocuments bool) (*Store, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	decoder := json.NewDecoder(bufio.NewReaderSize(file, 1<<20))
	store := NewStore(42)
	store.Path = path
	tok, err := decoder.Token()
	if err != nil {
		return nil, fmt.Errorf("store %s is not valid JSON: %w", path, err)
	}
	if delim, ok := tok.(json.Delim); !ok || delim != '{' {
		return nil, fmt.Errorf("store %s is not a JSON object", path)
	}
	for decoder.More() {
		keyTok, err := decoder.Token()
		if err != nil {
			return nil, fmt.Errorf("store %s is not valid JSON: %w", path, err)
		}
		key, _ := keyTok.(string)
		switch key {
		case "seed":
			if err := decoder.Decode(&store.Seed); err != nil {
				return nil, fmt.Errorf("store %s seed: %w", path, err)
			}
		case "nodes":
			if err := decoder.Decode(&store.Nodes); err != nil {
				return nil, fmt.Errorf("store %s nodes: %w", path, err)
			}
		case "edges":
			if err := decoder.Decode(&store.Edges); err != nil {
				return nil, fmt.Errorf("store %s edges: %w", path, err)
			}
		case "documents":
			if !keepDocuments {
				if err := SkipJSONValue(decoder); err != nil {
					return nil, fmt.Errorf("store %s documents: %w", path, err)
				}
				continue
			}
			// Decode only the chunks of each document.
			var docs map[string]struct {
				Chunks []Chunk `json:"chunks"`
			}
			if err := decoder.Decode(&docs); err != nil {
				return nil, fmt.Errorf("store %s documents: %w", path, err)
			}
			for id, doc := range docs {
				chunks := doc.Chunks
				if chunks == nil {
					chunks = []Chunk{}
				}
				store.Documents[id] = &Document{ID: id, Chunks: chunks}
			}
		default:
			if err := SkipJSONValue(decoder); err != nil {
				return nil, fmt.Errorf("store %s field %s: %w", path, key, err)
			}
		}
	}
	return store, nil
}

func writeString(writer *bufio.Writer, text string) error {
	_, err := writer.WriteString(text)
	return err
}

func copyJSONValue(decoder *json.Decoder, writer *bufio.Writer, depth int) error {
	tok, err := decoder.Token()
	if err != nil {
		return err
	}
	switch value := tok.(type) {
	case json.Delim:
		indent := strings.Repeat("  ", depth+1)
		closer := strings.Repeat("  ", depth)
		switch value {
		case '{':
			if err := writer.WriteByte('{'); err != nil {
				return err
			}
			first := true
			for decoder.More() {
				if first {
					first = false
				} else if err := writer.WriteByte(','); err != nil {
					return err
				}
				if err := writeString(writer, "\n"+indent); err != nil {
					return err
				}
				keyTok, err := decoder.Token()
				if err != nil {
					return err
				}
				rawKey, err := json.Marshal(keyTok)
				if err != nil {
					return err
				}
				if _, err := writer.Write(rawKey); err != nil {
					return err
				}
				if err := writeString(writer, ": "); err != nil {
					return err
				}
				if err := copyJSONValue(decoder, writer, depth+1); err != nil {
					return err
				}
			}
			if _, err := decoder.Token(); err != nil {
				return err
			}
			if !first {
				if err := writeString(writer, "\n"+closer); err != nil {
					return err
				}
			}
			return writer.WriteByte('}')
		case '[':
			if err := writer.WriteByte('['); err != nil {
				return err
			}
			first := true
			for decoder.More() {
				if first {
					first = false
				} else if err := writer.WriteByte(','); err != nil {
					return err
				}
				if err := writeString(writer, "\n"+indent); err != nil {
					return err
				}
				if err := copyJSONValue(decoder, writer, depth+1); err != nil {
					return err
				}
			}
			if _, err := decoder.Token(); err != nil {
				return err
			}
			if !first {
				if err := writeString(writer, "\n"+closer); err != nil {
					return err
				}
			}
			return writer.WriteByte(']')
		}
		return fmt.Errorf("unexpected delimiter %q", value)
	case string:
		raw, err := json.Marshal(value)
		if err != nil {
			return err
		}
		_, err = writer.Write(raw)
		return err
	case json.Number:
		return writeString(writer, value.String())
	case bool:
		if value {
			return writeString(writer, "true")
		}
		return writeString(writer, "false")
	case nil:
		return writeString(writer, "null")
	}
	return fmt.Errorf("unexpected JSON token %T", tok)
}

// WriteCommunities replaces the top-level communities field and clears
// summaries in the store file, copying every other top-level field as a
// stream. The graph is never loaded into memory. The write is atomic.
func WriteCommunities(storePath string, communities Communities) error {
	in, err := os.Open(storePath)
	if err != nil {
		return err
	}
	defer in.Close()
	decoder := json.NewDecoder(bufio.NewReaderSize(in, 1<<20))
	decoder.UseNumber()
	tok, err := decoder.Token()
	if err != nil {
		return fmt.Errorf("store %s is not valid JSON: %w", storePath, err)
	}
	if delim, ok := tok.(json.Delim); !ok || delim != '{' {
		return fmt.Errorf("store %s is not a JSON object", storePath)
	}
	tmp := storePath + ".tmp"
	out, err := os.Create(tmp)
	if err != nil {
		return err
	}
	writer := bufio.NewWriterSize(out, 1<<20)
	fail := func(err error) error {
		out.Close()
		os.Remove(tmp)
		return err
	}
	if err := writeString(writer, "{\n"); err != nil {
		return fail(err)
	}
	first := true
	wroteCommunities := false
	wroteSummaries := false
	writeEntry := func(key string, value func() error) error {
		if !first {
			if err := writeString(writer, ",\n"); err != nil {
				return err
			}
		}
		first = false
		rawKey, err := json.Marshal(key)
		if err != nil {
			return err
		}
		if _, err := writer.Write(rawKey); err != nil {
			return err
		}
		if err := writeString(writer, ": "); err != nil {
			return err
		}
		return value()
	}
	for decoder.More() {
		keyTok, err := decoder.Token()
		if err != nil {
			return fail(err)
		}
		key, _ := keyTok.(string)
		switch key {
		case "communities":
			if err := SkipJSONValue(decoder); err != nil {
				return fail(err)
			}
			raw, err := json.MarshalIndent(communities, "  ", "  ")
			if err != nil {
				return fail(err)
			}
			if err := writeEntry(key, func() error { _, err := writer.Write(raw); return err }); err != nil {
				return fail(err)
			}
			wroteCommunities = true
		case "summaries":
			if err := SkipJSONValue(decoder); err != nil {
				return fail(err)
			}
			if err := writeEntry(key, func() error { return writeString(writer, "{}") }); err != nil {
				return fail(err)
			}
			wroteSummaries = true
		default:
			if err := writeEntry(key, func() error { return copyJSONValue(decoder, writer, 1) }); err != nil {
				return fail(err)
			}
		}
	}
	if _, err := decoder.Token(); err != nil {
		return fail(err)
	}
	if !wroteCommunities {
		raw, err := json.MarshalIndent(communities, "  ", "  ")
		if err != nil {
			return fail(err)
		}
		if err := writeEntry("communities", func() error { _, err := writer.Write(raw); return err }); err != nil {
			return fail(err)
		}
	}
	if !wroteSummaries {
		if err := writeEntry("summaries", func() error { return writeString(writer, "{}") }); err != nil {
			return fail(err)
		}
	}
	if !first {
		if err := writeString(writer, "\n"); err != nil {
			return fail(err)
		}
	}
	if err := writeString(writer, "}\n"); err != nil {
		return fail(err)
	}
	if err := writer.Flush(); err != nil {
		return fail(err)
	}
	if err := out.Close(); err != nil {
		os.Remove(tmp)
		return err
	}
	return os.Rename(tmp, storePath)
}
