// Package folderqa answers one question from a folder of text files in a
// temporary store and index. It is the one-shot entry point for outside
// harnesses (see the qa command in README).
package folderqa

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/jbaktir/tinyrag/internal/answer"
	"github.com/jbaktir/tinyrag/internal/embed"
	"github.com/jbaktir/tinyrag/internal/graph"
	"github.com/jbaktir/tinyrag/internal/index"
	"github.com/jbaktir/tinyrag/internal/llm"
	"github.com/jbaktir/tinyrag/internal/pipeline"
	"github.com/jbaktir/tinyrag/internal/retrieve"
)

// Options controls one folder question.
type Options struct {
	DocsDir   string
	Question  string
	Mode      string
	Client    *llm.Client
	UseGraph  bool
	NoExpand  bool
	KChunks   int
	Hops      int
	MaxChunks int
	MaxPaths  int
	MaxTokens int
	// EmbedModel enables dense/hybrid retrieval; it also embeds chunks offline.
	EmbedModel    *embed.Model
	RetrievalMode string
	HybridWeight  float64
}

// Run indexes the folder of .txt/.md/.markdown files and answers the question.
// It never writes into DocsDir; state goes into a temporary folder.
func Run(opts Options) (answer.Result, error) {
	info, err := os.Stat(opts.DocsDir)
	if err != nil || !info.IsDir() {
		return answer.Result{}, fmt.Errorf("docs folder not found: %s", opts.DocsDir)
	}
	if strings.TrimSpace(opts.Question) == "" {
		return answer.Result{}, fmt.Errorf("question is required")
	}
	temp, err := os.MkdirTemp("", "tinyrag-qa-")
	if err != nil {
		return answer.Result{}, err
	}
	defer os.RemoveAll(temp)

	storePath := filepath.Join(temp, "store.json")
	if _, err := pipeline.IngestCorpus(opts.DocsDir, storePath, pipeline.Options{}); err != nil {
		return answer.Result{}, err
	}
	store, err := graph.LoadForIndex(storePath)
	if err != nil {
		return answer.Result{}, err
	}
	indexPath := filepath.Join(temp, "graph.idx")
	var vectors map[string][]float32
	if opts.EmbedModel != nil {
		chunks := store.AllChunks()
		texts := make([]string, len(chunks))
		for i, chunk := range chunks {
			texts[i] = chunk.Text
		}
		embedded := opts.EmbedModel.EmbedBatch(texts, runtime.NumCPU())
		vectors = make(map[string][]float32, len(chunks))
		for i, chunk := range chunks {
			vectors[chunk.ID] = embedded[i]
		}
	}
	if _, _, err := index.BuildIndexWithVectors(store, indexPath, vectors); err != nil {
		return answer.Result{}, err
	}
	view, err := index.Open(indexPath)
	if err != nil {
		return answer.Result{}, err
	}
	defer view.Close()

	retrieval := retrieve.DefaultOptions()
	retrieval.UseGraph = opts.UseGraph
	retrieval.NoExpand = opts.NoExpand
	retrieval.RetrievalMode = opts.RetrievalMode
	retrieval.HybridWeight = opts.HybridWeight
	if opts.EmbedModel != nil {
		retrieval.QueryEmbedder = opts.EmbedModel
	}
	if opts.KChunks > 0 {
		retrieval.KChunks = opts.KChunks
	}
	if opts.Hops >= 0 {
		retrieval.Hops = opts.Hops
	}
	if opts.MaxChunks > 0 {
		retrieval.MaxChunks = opts.MaxChunks
	}
	if opts.MaxPaths > 0 {
		retrieval.MaxPaths = opts.MaxPaths
	}
	mode := opts.Mode
	if mode == "" {
		mode = "offline"
	}
	maxTokens := opts.MaxTokens
	if maxTokens == 0 {
		maxTokens = 120
	}
	result, err := answer.Question(view, opts.Question, mode, opts.Client, answer.Options{Retrieve: retrieval, MaxTokens: maxTokens})
	if err != nil {
		return answer.Result{}, err
	}
	// Evidence strings point into the mapped index. Copy the result into owned
	// memory before the deferred view.Close and temp folder cleanup run.
	raw, err := json.Marshal(result)
	if err != nil {
		return answer.Result{}, err
	}
	var owned answer.Result
	if err := json.Unmarshal(raw, &owned); err != nil {
		return answer.Result{}, err
	}
	return owned, nil
}
