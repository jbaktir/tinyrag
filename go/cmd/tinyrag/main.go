// Command tinyrag is the build and query CLI: ingest, build, summarize, ask,
// eval, export and bench. Query commands read the mapped binary index.
package main

import (
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"

	"github.com/jbaktir/tinyrag/internal/answer"
	"github.com/jbaktir/tinyrag/internal/community"
	"github.com/jbaktir/tinyrag/internal/config"
	"github.com/jbaktir/tinyrag/internal/embed"
	"github.com/jbaktir/tinyrag/internal/eval"
	"github.com/jbaktir/tinyrag/internal/export"
	"github.com/jbaktir/tinyrag/internal/folderqa"
	"github.com/jbaktir/tinyrag/internal/graph"
	"github.com/jbaktir/tinyrag/internal/index"
	"github.com/jbaktir/tinyrag/internal/llm"
	"github.com/jbaktir/tinyrag/internal/pipeline"
	"github.com/jbaktir/tinyrag/internal/retrieve"
	"github.com/jbaktir/tinyrag/internal/summarize"
)

// Version is the v0.2.0 Go runtime version.
const Version = "0.2.0"

const (
	defaultStore   = "data/store.json"
	defaultIndex   = "data/graph.idx"
	defaultCorpus  = "corpus"
	defaultGold    = "eval/gold.jsonl"
	defaultExports = "data/exports"
)

type commonFlags struct {
	mode    string
	baseURL string
	model   string
	jsonOut bool
}

func addCommon(fs *flag.FlagSet) *commonFlags {
	common := &commonFlags{}
	fs.StringVar(&common.mode, "mode", "", "offline (default), llm, or auto")
	fs.StringVar(&common.baseURL, "base-url", "", "OpenAI-compatible base URL")
	fs.StringVar(&common.model, "model", "", "model name")
	fs.BoolVar(&common.jsonOut, "json", false, "print machine-readable JSON")
	return common
}

func prepareMode(mode, baseURL, model string) (string, *llm.Client, string, error) {
	requested := strings.ToLower(strings.TrimSpace(mode))
	if requested == "" {
		requested = strings.ToLower(strings.TrimSpace(os.Getenv("TINYRAG_MODE")))
	}
	if requested == "" {
		requested = "offline"
	}
	if requested == "offline" || requested == "none" || requested == "fake" {
		return "offline", nil, "offline mode (no model calls)", nil
	}
	url := baseURL
	if url == "" {
		url = os.Getenv("TINYRAG_BASE_URL")
	}
	if url == "" {
		url = llm.DefaultBaseURL
	}
	client := llm.New(url, model)
	if err := client.Check(); err != nil {
		if errors.Is(err, llm.ErrUnauthorized) {
			return "", nil, "", fmt.Errorf("model endpoint %s: %w", client.BaseURL, err)
		}
		return "offline", nil, "fallback to offline: " + err.Error(), nil
	}
	modelName, err := client.ResolveModel()
	if err != nil {
		if errors.Is(err, llm.ErrUnauthorized) {
			return "", nil, "", fmt.Errorf("model endpoint %s: %w", client.BaseURL, err)
		}
		return "offline", nil, "fallback to offline: " + err.Error(), nil
	}
	return "llm", client, fmt.Sprintf("using model %s at %s", modelName, client.BaseURL), nil
}

// parseArgs lets flags appear before or after positional arguments. Go's flag
// package stops at the first positional, so reorder them here.
func parseArgs(fs *flag.FlagSet, args []string) []string {
	positional := []string{}
	flags := []string{}
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if strings.HasPrefix(arg, "-") && arg != "-" {
			flags = append(flags, arg)
			name := strings.TrimLeft(arg, "-")
			if strings.Contains(name, "=") {
				continue
			}
			defined := fs.Lookup(name)
			if defined == nil {
				continue
			}
			if boolFlag, ok := defined.Value.(interface{ IsBoolFlag() bool }); ok && boolFlag.IsBoolFlag() {
				continue
			}
			if i+1 < len(args) {
				flags = append(flags, args[i+1])
				i++
			}
		} else {
			positional = append(positional, arg)
		}
	}
	_ = fs.Parse(append(flags, positional...))
	return fs.Args()
}

func printJSON(value any) {
	raw, err := json.MarshalIndent(value, "", "  ")
	if err != nil {
		fmt.Fprintln(os.Stderr, "json error:", err)
		os.Exit(1)
	}
	fmt.Println(string(raw))
}

func fail(format string, args ...any) {
	fmt.Fprintf(os.Stderr, format+"\n", args...)
	os.Exit(1)
}

func openIndexOrFail(path string) *index.View {
	view, err := index.Open(path)
	if err != nil {
		fail("cannot open index %s: %v (run 'tinyrag build' first)", path, err)
	}
	return view
}

func loadStoreOrFail(path string) *graph.Store {
	info, err := os.Stat(path)
	if err != nil || info.IsDir() {
		fail("store not found: %s (run 'tinyrag ingest' first)", path)
	}
	store, err := graph.LoadStore(path)
	if err != nil {
		fail("%v", err)
	}
	if len(store.Documents) == 0 {
		fail("store is empty: %s (run 'tinyrag ingest' first)", path)
	}
	return store
}

// loadConfig loads the optional config file and prints each warning once.
func loadConfig(configPath string) config.Config {
	cfg, warnings := config.Load(config.Path(configPath))
	for _, warning := range warnings {
		fmt.Fprintln(os.Stderr, "warning:", warning)
	}
	return cfg
}

func cmdIngest(args []string) {
	fs := flag.NewFlagSet("ingest", flag.ExitOnError)
	storePath := fs.String("store", defaultStore, "store JSON path")
	maxChars := fs.Int("max-chars", 480, "max characters per chunk")
	overlap := fs.Int("overlap", 80, "overlap characters between chunks")
	seed := fs.Int64("seed", 42, "store seed")
	maxExtract := fs.Int("max-extract-tokens", 260, "max tokens for an LLM extraction reply")
	common := addCommon(fs)
	positional := parseArgs(fs, args)
	corpusDir := defaultCorpus
	if len(positional) > 0 {
		corpusDir = positional[0]
	}
	mode, client, note, err := prepareMode(common.mode, common.baseURL, common.model)
	if err != nil {
		fail("error: %v", err)
	}
	if !common.jsonOut {
		fmt.Printf("mode: %s (%s)\n", mode, note)
	}
	report, err := pipeline.IngestCorpus(corpusDir, *storePath, pipeline.Options{
		Mode: mode, Client: client, MaxChars: *maxChars, OverlapChars: *overlap,
		Seed: *seed, MaxExtractTokens: *maxExtract,
	})
	if err != nil {
		fail("error: %v", err)
	}
	if common.jsonOut {
		printJSON(report)
		return
	}
	fmt.Printf("extractor: %s\n", report.Extractor)
	fmt.Printf("added: %s\n", listOrNone(report.Added))
	fmt.Printf("updated: %s\n", listOrNone(report.Updated))
	fmt.Printf("skipped (unchanged): %s\n", listOrNone(report.Skipped))
	fmt.Printf("removed: %s\n", listOrNone(report.Removed))
	if report.Fallbacks > 0 {
		reasons := report.FallbackReasons
		if len(reasons) > 3 {
			reasons = reasons[:3]
		}
		fmt.Printf("extraction fallbacks: %d (%s)\n", report.Fallbacks, strings.Join(reasons, "; "))
	}
	fmt.Printf("store: %d documents, %d chunks, %d nodes, %d edges\n",
		report.Stats.Documents, report.Stats.Chunks, report.Stats.Nodes, report.Stats.Edges)
	fmt.Printf("tokens: prompt=%d completion=%d calls=%d estimated=%t\n",
		report.Tokens.Prompt, report.Tokens.Completion, report.Tokens.Calls, report.Tokens.Estimated)
	fmt.Printf("latency: %.1f ms\n", report.LatencyMs)
}

func listOrNone(items []string) string {
	if len(items) == 0 {
		return "none"
	}
	return strings.Join(items, ", ")
}

// resolveEmbedModelPath picks the embedding model path: flag, env, config.
func resolveEmbedModelPath(flagValue string, cfg config.Config) string {
	if value := strings.TrimSpace(flagValue); value != "" {
		return value
	}
	if value := strings.TrimSpace(os.Getenv("TINYRAG_EMBED_MODEL")); value != "" {
		return value
	}
	return strings.TrimSpace(cfg.EmbedModel)
}

func resolveRetrievalMode(flagValue string, cfg config.Config) string {
	if value := strings.ToLower(strings.TrimSpace(flagValue)); value != "" {
		return value
	}
	if value := strings.ToLower(strings.TrimSpace(cfg.Retrieval)); value != "" {
		return value
	}
	return "bm25"
}

func resolveHybridWeight(flagValue float64, cfg config.Config) float64 {
	if flagValue > 0 {
		return flagValue
	}
	if cfg.HybridWeight > 0 {
		return cfg.HybridWeight
	}
	return retrieve.DefaultHybridWeight
}

func loadEmbedModelOrFail(path string) *embed.Model {
	if strings.TrimSpace(path) == "" {
		return nil
	}
	model, err := embed.Load(path)
	if err != nil {
		fail("cannot load embedding model %s: %v", path, err)
	}
	return model
}

// chunkVectors embeds every store chunk with the Go model in parallel.
func chunkVectors(model *embed.Model, store *graph.Store) map[string][]float32 {
	chunks := store.AllChunks()
	texts := make([]string, len(chunks))
	for i, chunk := range chunks {
		texts[i] = chunk.Text
	}
	vectors := model.EmbedBatch(texts, runtime.NumCPU())
	out := make(map[string][]float32, len(chunks))
	for i, chunk := range chunks {
		out[chunk.ID] = vectors[i]
	}
	return out
}

// buildVectorInput loads chunk vectors from a vectors file or the Go model.
func buildVectorInput(embedModelPath, embedVectorsPath string, store *graph.Store) map[string][]float32 {
	modelPath := strings.TrimSpace(embedModelPath)
	vectorsPath := strings.TrimSpace(embedVectorsPath)
	if modelPath != "" && vectorsPath != "" {
		fail("give --embed-model or --embed-vectors, not both")
	}
	if vectorsPath != "" {
		vectors, _, err := embed.LoadVectorsFile(vectorsPath)
		if err != nil {
			fail("cannot load vectors %s: %v", vectorsPath, err)
		}
		return vectors
	}
	if modelPath != "" {
		model := loadEmbedModelOrFail(modelPath)
		defer model.Close()
		return chunkVectors(model, store)
	}
	return nil
}

func cmdBuild(args []string) {
	fs := flag.NewFlagSet("build", flag.ExitOnError)
	storePath := fs.String("store", defaultStore, "store JSON path")
	graphPath := fs.String("graph", "", "portable graph.jsonl file (replaces extracted nodes and edges)")
	indexPath := fs.String("index", defaultIndex, "binary index output path")
	embedModel := fs.String("embed-model", "", "embedding model file for offline chunk vectors")
	embedVectors := fs.String("embed-vectors", "", "precomputed chunk vectors file (TINYVEC1)")
	seed := fs.Int64("seed", -1, "Louvain seed (default: store seed)")
	resolution := fs.Float64("resolution", 1.0, "Louvain resolution")
	exportFormat := fs.String("export", "none", "none, cypher or all")
	outDir := fs.String("out-dir", defaultExports, "export folder")
	common := addCommon(fs)
	parseArgs(fs, args)
	// Stream only nodes and edges for communities, then only chunks, nodes and
	// edges for the index. The full store is never decoded into memory.
	store, err := graph.LoadForCommunities(*storePath)
	if err != nil {
		fail("read store %s: %v (run 'tinyrag ingest' first)", *storePath, err)
	}
	var seedPtr *int64
	if *seed >= 0 {
		seedPtr = seed
	}
	info := community.DetectCommunities(store, seedPtr, *resolution)
	if err := graph.WriteCommunities(*storePath, store.Communities); err != nil {
		fail("cannot save communities: %v", err)
	}
	input, err := graph.LoadForIndex(*storePath)
	if err != nil {
		fail("read store %s: %v", *storePath, err)
	}
	if len(input.Documents) == 0 {
		fail("store is empty: %s (run 'tinyrag ingest' first)", *storePath)
	}
	if strings.TrimSpace(*graphPath) != "" {
		if err := graph.LoadGraphFile(*graphPath, input); err != nil {
			fail("%v", err)
		}
	}
	vectors := buildVectorInput(*embedModel, *embedVectors, input)
	header, size, err := index.BuildIndexWithVectors(input, *indexPath, vectors)
	if err != nil {
		fail("cannot build index: %v", err)
	}
	var exportPath string
	if *exportFormat != "" && *exportFormat != "none" {
		path, err := export.ExportCypher(input, *outDir)
		if err != nil {
			fail("export failed: %v", err)
		}
		exportPath = path
	}
	if common.jsonOut {
		printJSON(map[string]any{
			"build": info, "index": map[string]any{"path": *indexPath, "bytes": size, "nodes": header.NodeCount, "edges": header.EdgeCount, "chunks": header.ChunkCount}, "export": exportPath,
		})
		return
	}
	fmt.Printf("communities: %d (louvain, seed=%d, resolution=%.2f, modularity=%.4f, levels=%d)\n",
		info.Communities, info.Seed, info.Resolution, info.Modularity, info.Levels)
	cids := make([]int, 0, len(info.Sizes))
	for cid := range info.Sizes {
		value, _ := strconv.Atoi(cid)
		cids = append(cids, value)
	}
	sort.Ints(cids)
	parts := []string{}
	for _, cid := range cids {
		parts = append(parts, fmt.Sprintf("%d:%d", cid, info.Sizes[strconv.Itoa(cid)]))
	}
	fmt.Printf("sizes: %s\n", strings.Join(parts, ", "))
	fmt.Printf("index: %s (%d nodes, %d edges, %d chunks, %d bytes)\n", *indexPath, header.NodeCount, header.EdgeCount, header.ChunkCount, size)
	if exportPath != "" {
		fmt.Printf("exports written: %s\n", exportPath)
	}
}

func cmdIndex(args []string) {
	fs := flag.NewFlagSet("index", flag.ExitOnError)
	storePath := fs.String("store", defaultStore, "store JSON path")
	graphPath := fs.String("graph", "", "portable graph.jsonl file (replaces extracted nodes and edges)")
	outPath := fs.String("out", defaultIndex, "binary index output path")
	embedModel := fs.String("embed-model", "", "embedding model file for offline chunk vectors")
	embedVectors := fs.String("embed-vectors", "", "precomputed chunk vectors file (TINYVEC1)")
	common := addCommon(fs)
	parseArgs(fs, args)
	store, err := graph.LoadForIndex(*storePath)
	if err != nil {
		fail("read store %s: %v (run 'tinyrag ingest' first)", *storePath, err)
	}
	if len(store.Documents) == 0 {
		fail("store is empty: %s (run 'tinyrag ingest' first)", *storePath)
	}
	if strings.TrimSpace(*graphPath) != "" {
		if err := graph.LoadGraphFile(*graphPath, store); err != nil {
			fail("%v", err)
		}
	}
	vectors := buildVectorInput(*embedModel, *embedVectors, store)
	header, size, err := index.BuildIndexWithVectors(store, *outPath, vectors)
	if err != nil {
		fail("cannot build index: %v", err)
	}
	if common.jsonOut {
		printJSON(map[string]any{"path": *outPath, "bytes": size, "nodes": header.NodeCount, "edges": header.EdgeCount, "chunks": header.ChunkCount, "terms": header.TermCount})
		return
	}
	fmt.Printf("index: %s (%d nodes, %d edges, %d chunks, %d terms, %d bytes)\n", *outPath, header.NodeCount, header.EdgeCount, header.ChunkCount, header.TermCount, size)
}

func cmdSummarize(args []string) {
	fs := flag.NewFlagSet("summarize", flag.ExitOnError)
	storePath := fs.String("store", defaultStore, "store JSON path")
	maxTokens := fs.Int("max-tokens", 110, "max tokens per LLM summary")
	common := addCommon(fs)
	parseArgs(fs, args)
	store := loadStoreOrFail(*storePath)
	mode, client, note, err := prepareMode(common.mode, common.baseURL, common.model)
	if err != nil {
		fail("error: %v", err)
	}
	if !common.jsonOut {
		fmt.Printf("mode: %s (%s)\n", mode, note)
	}
	report, err := summarize.SummarizeStore(store, mode, client, *maxTokens)
	if err != nil {
		fail("error: %v", err)
	}
	if err := store.Save(*storePath); err != nil {
		fail("cannot save store: %v", err)
	}
	if common.jsonOut {
		printJSON(map[string]any{"report": report, "summaries": store.Summaries})
		return
	}
	cids := make([]int, 0, len(store.Summaries))
	for cid := range store.Summaries {
		value, _ := strconv.Atoi(cid)
		cids = append(cids, value)
	}
	sort.Ints(cids)
	for _, cid := range cids {
		summary := store.Summaries[strconv.Itoa(cid)]
		fmt.Printf("community %d [%s]: %s\n", cid, summary.Method, summary.Text)
	}
	fmt.Printf("communities: %d, method: %s, llm_calls: %d, fallbacks: %d\n", report.Communities, report.Method, report.LLMCalls, report.Fallbacks)
	fmt.Printf("tokens: prompt=%d completion=%d calls=%d estimated=%t\n", report.PromptTokens, report.CompletionTokens, report.LLMCalls, report.EstimatedTokens)
	fmt.Printf("latency: %.1f ms\n", report.LatencyMs)
}

func printAnswer(result answer.Result, query string) {
	fmt.Printf("Q: %s\n", query)
	fmt.Printf("Answer: %s\n", result.Answer)
	citationText := listOrNone(result.Citations)
	if len(result.CitationDetails) > 0 {
		parts := []string{}
		for _, detail := range result.CitationDetails {
			kind := detail.Kind
			if kind == "" {
				kind = "lexical"
			}
			if detail.RelationType != "" {
				parts = append(parts, fmt.Sprintf("%s [%s] (%s from %s)", detail.ChunkID, kind, detail.RelationType, detail.SourceChunk))
			} else {
				parts = append(parts, fmt.Sprintf("%s [%s]", detail.ChunkID, kind))
			}
		}
		citationText = strings.Join(parts, ", ")
	}
	fmt.Printf("Citations: %s\n", citationText)
	if len(result.Paths) > 0 {
		fmt.Println("Graph paths:")
		for _, path := range result.Paths {
			fmt.Printf("  - %s\n", path)
		}
	}
	if len(result.Retrieval.Seeds) > 0 {
		fmt.Printf("Seed entities: %s\n", strings.Join(result.Retrieval.Seeds, ", "))
	}
	fmt.Println("Evidence chunks:")
	for _, item := range result.Evidence {
		text := strings.ReplaceAll(item.Text, "\n", " ")
		if len(text) > 140 {
			text = strings.TrimRight(text[:140], " ") + " ..."
		}
		why := ""
		for _, pull := range item.PulledBy {
			why += fmt.Sprintf(" [%s from %s]", pull.RelationType, pull.SourceChunk)
		}
		kind := item.Kind
		if kind == "" {
			kind = "lexical"
		}
		fmt.Printf("  [%s] %s %s%s (score %.3f) %s\n", item.ChunkID, kind, strings.Join(item.Sources, ", "), why, item.Score, text)
	}
	if result.Fallback != "" {
		fmt.Printf("fallback: %s\n", result.Fallback)
	}
	fmt.Printf("answer mode: %s | tokens: prompt=%d completion=%d | latency: %.1f ms\n",
		result.Mode, result.Tokens.Prompt, result.Tokens.Completion, result.LatencyMs)
}

func cmdAsk(args []string) {
	fs := flag.NewFlagSet("ask", flag.ExitOnError)
	configPath := fs.String("config", "", "config JSON path (default: TINYRAG_CONFIG or tinyrag.json)")
	indexPath := fs.String("index", "", "binary index path (default: config index, data/graph.idx)")
	embedModel := fs.String("embed-model", "", "embedding model file for dense or hybrid retrieval")
	retrievalFlag := fs.String("retrieval", "", "bm25, dense or hybrid (default: config retrieval)")
	hybridWeight := fs.Float64("hybrid-weight", 0, "BM25 weight in hybrid fusion (default: config hybrid_weight, 0.5)")
	noGraph := fs.Bool("no-graph", false, "lexical-only baseline (no graph traversal)")
	noExpand := fs.Bool("no-expand", false, "turn off the 1-hop related chunk pull (for comparison)")
	kChunks := fs.Int("k-chunks", 0, "lexical search hits (default: config k_chunks, 4)")
	maxChunks := fs.Int("chunks", 0, "max evidence chunks (default: config max_chunks, 4)")
	hops := fs.Int("hops", -1, "max graph traversal hops (default: config hops, 2)")
	maxTokens := fs.Int("max-tokens", 0, "max tokens for an LLM answer (default: config max_tokens, 120)")
	common := addCommon(fs)
	positional := parseArgs(fs, args)
	if len(positional) == 0 {
		fail("usage: tinyrag ask \"question\" [flags]")
	}
	question := positional[0]
	cfg := loadConfig(*configPath)
	index := *indexPath
	if index == "" {
		index = cfg.Index
	}
	k := *kChunks
	if k <= 0 {
		k = cfg.KChunks
	}
	chunks := *maxChunks
	if chunks <= 0 {
		chunks = cfg.MaxChunks
	}
	h := *hops
	if h < 0 {
		h = cfg.Hops
	}
	tokens := *maxTokens
	if tokens <= 0 {
		tokens = cfg.MaxTokens
	}
	modeInput := common.mode
	if strings.TrimSpace(modeInput) == "" && strings.TrimSpace(os.Getenv("TINYRAG_MODE")) == "" {
		modeInput = cfg.Mode
	}
	mode, client, note, err := prepareMode(modeInput, common.baseURL, common.model)
	if err != nil {
		fail("error: %v", err)
	}
	if !common.jsonOut {
		fmt.Printf("mode: %s (%s)\n", mode, note)
	}
	view := openIndexOrFail(index)
	defer view.Close()
	retrievalMode := resolveRetrievalMode(*retrievalFlag, cfg)
	modelPath := resolveEmbedModelPath(*embedModel, cfg)
	model := loadEmbedModelOrFail(modelPath)
	if model != nil {
		defer model.Close()
	}
	if retrievalMode != "bm25" && (model == nil || !view.HasEmbeddings()) {
		fail("retrieval %s needs --embed-model and an index built with embeddings", retrievalMode)
	}
	opts := answer.DefaultOptions()
	opts.Retrieve = retrieve.Options{
		KChunks: k, Hops: h, MaxChunks: chunks, MaxPaths: cfg.MaxPaths, UseGraph: !*noGraph, NoExpand: *noExpand,
		QueryEmbedder: model, RetrievalMode: retrievalMode, HybridWeight: resolveHybridWeight(*hybridWeight, cfg),
	}
	opts.MaxTokens = tokens
	result, err := answer.Question(view, question, mode, client, opts)
	if err != nil {
		fail("error: %v", err)
	}
	if common.jsonOut {
		printJSON(result)
		return
	}
	printAnswer(result, question)
}

func cmdEval(args []string) {
	fs := flag.NewFlagSet("eval", flag.ExitOnError)
	configPath := fs.String("config", "", "config JSON path (default: TINYRAG_CONFIG or tinyrag.json)")
	indexPath := fs.String("index", "", "binary index path (default: config index, data/graph.idx)")
	goldPath := fs.String("gold", defaultGold, "gold QA jsonl")
	kChunks := fs.Int("k-chunks", 0, "lexical search hits (default: config k_chunks, 4)")
	maxChunks := fs.Int("chunks", 0, "max evidence chunks (default: config max_chunks, 4)")
	hops := fs.Int("hops", -1, "max graph traversal hops (default: config hops, 2)")
	maxTokens := fs.Int("max-tokens", 0, "max tokens for an LLM answer (default: config max_tokens, 120)")
	outPath := fs.String("out", "", "write the full JSON report here")
	verbose := fs.Bool("verbose", false, "print every answer with citations")
	docsDir := fs.String("docs", "", "retrieval eval: folder of text files to index")
	storePath := fs.String("store", "", "retrieval eval: JSON store to index")
	noGraph := fs.Bool("no-graph", false, "retrieval eval: lexical-only baseline")
	noExpand := fs.Bool("no-expand", false, "turn off the 1-hop related chunk pull (for comparison)")
	embedModel := fs.String("embed-model", "", "embedding model file for dense or hybrid retrieval")
	retrievalFlag := fs.String("retrieval", "", "bm25, dense or hybrid (default: config retrieval)")
	hybridWeight := fs.Float64("hybrid-weight", 0, "BM25 weight in hybrid fusion (default: config hybrid_weight, 0.5)")
	common := addCommon(fs)
	parseArgs(fs, args)
	if _, err := os.Stat(*goldPath); err != nil {
		fail("gold file not found: %s", *goldPath)
	}
	cfg := loadConfig(*configPath)
	if *docsDir != "" || *storePath != "" {
		if *docsDir != "" && *storePath != "" {
			fail("give --docs or --store, not both")
		}
		cmdRetrievalEval(*docsDir, *storePath, *goldPath, *outPath, !*noGraph, *noExpand, *kChunks, *maxChunks, *hops, cfg, common.jsonOut, *embedModel, *retrievalFlag, *hybridWeight)
		return
	}
	index := *indexPath
	if index == "" {
		index = cfg.Index
	}
	k := *kChunks
	if k <= 0 {
		k = cfg.KChunks
	}
	chunks := *maxChunks
	if chunks <= 0 {
		chunks = cfg.MaxChunks
	}
	h := *hops
	if h < 0 {
		h = cfg.Hops
	}
	tokens := *maxTokens
	if tokens <= 0 {
		tokens = cfg.MaxTokens
	}
	modeInput := common.mode
	if strings.TrimSpace(modeInput) == "" && strings.TrimSpace(os.Getenv("TINYRAG_MODE")) == "" {
		modeInput = cfg.Mode
	}
	mode, client, note, err := prepareMode(modeInput, common.baseURL, common.model)
	if err != nil {
		fail("error: %v", err)
	}
	if !common.jsonOut {
		fmt.Printf("mode: %s (%s)\n", mode, note)
	}
	view := openIndexOrFail(index)
	defer view.Close()
	retrievalMode := resolveRetrievalMode(*retrievalFlag, cfg)
	modelPath := resolveEmbedModelPath(*embedModel, cfg)
	model := loadEmbedModelOrFail(modelPath)
	if model != nil {
		defer model.Close()
	}
	if retrievalMode != "bm25" && (model == nil || !view.HasEmbeddings()) {
		fail("retrieval %s needs --embed-model and an index built with embeddings", retrievalMode)
	}
	opts := retrieve.Options{
		KChunks: k, Hops: h, MaxChunks: chunks, MaxPaths: cfg.MaxPaths, UseGraph: true, NoExpand: *noExpand,
		QueryEmbedder: model, RetrievalMode: retrievalMode, HybridWeight: resolveHybridWeight(*hybridWeight, cfg),
	}
	report, err := eval.RunComparison(view, *goldPath, mode, client, opts, tokens)
	if err != nil {
		fail("error: %v", err)
	}
	if *outPath != "" {
		raw, err := json.MarshalIndent(report, "", "  ")
		if err != nil {
			fail("json error: %v", err)
		}
		if dir := filepath.Dir(*outPath); dir != "" {
			if err := os.MkdirAll(dir, 0o755); err != nil {
				fail("cannot create output folder: %v", err)
			}
		}
		if err := os.WriteFile(*outPath, append(raw, '\n'), 0o644); err != nil {
			fail("cannot write report: %v", err)
		}
	}
	if common.jsonOut {
		printJSON(report)
		return
	}
	fmt.Printf("mode: %s (%s)\n", mode, note)
	fmt.Printf("gold: %s (%d questions), k_chunks=%d, hops=%d, max_chunks=%d\n", *goldPath, report.Graph.Aggregate.N, k, h, chunks)
	printAggregate(report.Graph.Label, report.Graph.Aggregate)
	printAggregate(report.NoGraph.Label, report.NoGraph.Aggregate)
	for _, part := range []eval.EvalReport{report.Graph, report.NoGraph} {
		for _, row := range part.Rows {
			mark := "MISS"
			if row.Correct {
				mark = "ok  "
			}
			fmt.Printf("  %s %s [%s] %s\n", mark, part.Label, row.ID, row.Question)
		}
	}
	if *verbose {
		for _, part := range []eval.EvalReport{report.Graph, report.NoGraph} {
			for _, row := range part.Rows {
				fmt.Printf("--- %s %s\n    answer: %s\n    cited: %s | gold: %s\n", part.Label, row.ID, row.Answer, listOrNone(row.Citations), listOrNone(row.GoldChunks))
			}
		}
	}
	if mode == "llm" && client != nil {
		fmt.Printf("llm totals: calls=%d prompt_tokens=%d completion_tokens=%d\n", client.Stats.Calls, client.Stats.PromptTokens, client.Stats.CompletionTokens)
	}
	fmt.Printf("mean latency: graph=%.1f ms no-graph=%.1f ms\n", report.Graph.Aggregate.MeanLatencyMs, report.NoGraph.Aggregate.MeanLatencyMs)
	if *outPath != "" {
		fmt.Printf("report written: %s\n", *outPath)
	}
}

func printAggregate(label string, agg eval.Aggregate) {
	fmt.Printf("%-22s accuracy=%.2f  exact_evidence=%.2f  contains_answer=%.2f  recall=%.2f  abstain=%.2f\n",
		label, agg.Accuracy, agg.ExactEvidenceRate, agg.ContainsAnswerRate, agg.MeanEvidenceRecall, agg.AbstainRate)
}

func cmdQA(args []string) {
	fs := flag.NewFlagSet("qa", flag.ExitOnError)
	docsDir := fs.String("docs", "", "folder of .txt/.md/.markdown files to index")
	question := fs.String("question", "", "question to answer")
	configPath := fs.String("config", "", "config JSON path (default: TINYRAG_CONFIG or tinyrag.json)")
	noGraph := fs.Bool("no-graph", false, "lexical-only baseline (no graph traversal)")
	noExpand := fs.Bool("no-expand", false, "turn off the 1-hop related chunk pull (for comparison)")
	kChunks := fs.Int("k-chunks", 0, "lexical search hits (default: config k_chunks, 4)")
	maxChunks := fs.Int("chunks", 0, "max evidence chunks (default: config max_chunks, 4)")
	hops := fs.Int("hops", -1, "max graph traversal hops (default: config hops, 2)")
	maxTokens := fs.Int("max-tokens", 0, "max tokens for an LLM answer (default: config max_tokens, 120)")
	embedModel := fs.String("embed-model", "", "embedding model file for dense or hybrid retrieval")
	retrievalFlag := fs.String("retrieval", "", "bm25, dense or hybrid (default: config retrieval)")
	hybridWeight := fs.Float64("hybrid-weight", 0, "BM25 weight in hybrid fusion (default: config hybrid_weight, 0.5)")
	common := addCommon(fs)
	parseArgs(fs, args)
	if strings.TrimSpace(*docsDir) == "" || strings.TrimSpace(*question) == "" {
		fail("usage: tinyrag qa --docs DIR --question \"question\"")
	}
	cfg := loadConfig(*configPath)
	k := *kChunks
	if k <= 0 {
		k = cfg.KChunks
	}
	chunks := *maxChunks
	if chunks <= 0 {
		chunks = cfg.MaxChunks
	}
	h := *hops
	if h < 0 {
		h = cfg.Hops
	}
	tokens := *maxTokens
	if tokens <= 0 {
		tokens = cfg.MaxTokens
	}
	modeInput := common.mode
	if strings.TrimSpace(modeInput) == "" && strings.TrimSpace(os.Getenv("TINYRAG_MODE")) == "" {
		modeInput = cfg.Mode
	}
	mode, client, note, err := prepareMode(modeInput, common.baseURL, common.model)
	if err != nil {
		fail("error: %v", err)
	}
	if !common.jsonOut {
		fmt.Fprintf(os.Stderr, "mode: %s (%s)\n", mode, note)
	}
	retrievalMode := resolveRetrievalMode(*retrievalFlag, cfg)
	model := loadEmbedModelOrFail(resolveEmbedModelPath(*embedModel, cfg))
	if model != nil {
		defer model.Close()
	}
	if retrievalMode != "bm25" && model == nil {
		fail("retrieval %s needs --embed-model", retrievalMode)
	}
	result, err := folderqa.Run(folderqa.Options{
		DocsDir: *docsDir, Question: *question, Mode: mode, Client: client, UseGraph: !*noGraph, NoExpand: *noExpand,
		KChunks: k, Hops: h, MaxChunks: chunks, MaxPaths: cfg.MaxPaths, MaxTokens: tokens,
		EmbedModel: model, RetrievalMode: retrievalMode, HybridWeight: resolveHybridWeight(*hybridWeight, cfg),
	})
	if err != nil {
		fail("error: %v", err)
	}
	printJSON(result)
}

// cmdRetrievalEval scores chunk retrieval (recall@1, recall@3, recall@5, MRR)
// against a gold JSONL and a folder or store. JSON goes to stdout; the small
// table goes to stderr unless --json is set.
func cmdRetrievalEval(docsDir, storePath, goldPath, outPath string, useGraph, noExpand bool, kFlag, chunksFlag, hopsFlag int, cfg config.Config, jsonOut bool, embedModelFlag, retrievalFlag string, hybridWeightFlag float64) {
	retrievalMode := resolveRetrievalMode(retrievalFlag, cfg)
	hybridWeight := resolveHybridWeight(hybridWeightFlag, cfg)
	model := loadEmbedModelOrFail(resolveEmbedModelPath(embedModelFlag, cfg))
	if model != nil {
		defer model.Close()
	}
	k := kFlag
	if k <= 0 {
		k = cfg.KChunks
	}
	chunks := chunksFlag
	if chunks <= 0 {
		chunks = cfg.MaxChunks
	}
	h := hopsFlag
	if h < 0 {
		h = cfg.Hops
	}
	temp, err := os.MkdirTemp("", "tinyrag-eval-")
	if err != nil {
		fail("cannot create temp folder: %v", err)
	}
	defer os.RemoveAll(temp)
	indexPath := filepath.Join(temp, "graph.idx")
	source := ""
	if docsDir != "" {
		tempStore := filepath.Join(temp, "store.json")
		if _, err := pipeline.IngestCorpus(docsDir, tempStore, pipeline.Options{}); err != nil {
			fail("ingest %s: %v", docsDir, err)
		}
		store, err := graph.LoadForIndex(tempStore)
		if err != nil {
			fail("read store: %v", err)
		}
		if len(store.Documents) == 0 {
			fail("no documents found in %s", docsDir)
		}
		var vectors map[string][]float32
		if model != nil {
			vectors = chunkVectors(model, store)
		}
		if _, _, err := index.BuildIndexWithVectors(store, indexPath, vectors); err != nil {
			fail("cannot build index: %v", err)
		}
		source = "docs:" + docsDir
	} else {
		store, err := graph.LoadForIndex(storePath)
		if err != nil {
			fail("read store %s: %v", storePath, err)
		}
		if len(store.Documents) == 0 {
			fail("store is empty: %s", storePath)
		}
		var vectors map[string][]float32
		if model != nil {
			vectors = chunkVectors(model, store)
		}
		if _, _, err := index.BuildIndexWithVectors(store, indexPath, vectors); err != nil {
			fail("cannot build index: %v", err)
		}
		source = "store:" + storePath
	}
	view, err := index.Open(indexPath)
	if err != nil {
		fail("cannot open index: %v", err)
	}
	defer view.Close()
	if retrievalMode != "bm25" && (model == nil || !view.HasEmbeddings()) {
		fail("retrieval %s needs --embed-model and an index built with embeddings", retrievalMode)
	}
	items, err := eval.LoadRetrievalGold(goldPath)
	if err != nil {
		fail("gold: %v", err)
	}
	opts := retrieve.Options{
		KChunks: k, Hops: h, MaxChunks: chunks, MaxPaths: cfg.MaxPaths, UseGraph: useGraph, NoExpand: noExpand,
		QueryEmbedder: model, RetrievalMode: retrievalMode, HybridWeight: hybridWeight,
	}
	report := eval.RunRetrieval(view, items, opts)
	report.Gold = goldPath
	report.Source = source
	if outPath != "" {
		raw, err := json.MarshalIndent(report, "", "  ")
		if err != nil {
			fail("json error: %v", err)
		}
		if dir := filepath.Dir(outPath); dir != "" {
			if err := os.MkdirAll(dir, 0o755); err != nil {
				fail("cannot create output folder: %v", err)
			}
		}
		if err := os.WriteFile(outPath, append(raw, '\n'), 0o644); err != nil {
			fail("cannot write report: %v", err)
		}
	}
	printJSON(report)
	if !jsonOut {
		fmt.Fprintf(os.Stderr, "retrieval eval: n=%d source=%s graph=%t unresolved=%d\n", report.Questions, report.Source, report.Graph, report.Unresolved)
		fmt.Fprintln(os.Stderr, "metric    score")
		fmt.Fprintf(os.Stderr, "recall@1  %.4f\n", report.RecallAt1)
		fmt.Fprintf(os.Stderr, "recall@3  %.4f\n", report.RecallAt3)
		fmt.Fprintf(os.Stderr, "recall@5  %.4f\n", report.RecallAt5)
		fmt.Fprintf(os.Stderr, "MRR       %.4f\n", report.MRR)
		for _, row := range report.Rows {
			mark := "MISS"
			if row.Rank > 0 {
				mark = "ok  "
			}
			fmt.Fprintf(os.Stderr, "  %s %-6s rank=%d gold=%s\n", mark, row.ID, row.Rank, listOrNone(row.GoldChunks))
		}
	}
}

func cmdExport(args []string) {
	fs := flag.NewFlagSet("export", flag.ExitOnError)
	storePath := fs.String("store", defaultStore, "store JSON path")
	outDir := fs.String("out-dir", defaultExports, "export folder")
	common := addCommon(fs)
	parseArgs(fs, args)
	store := loadStoreOrFail(*storePath)
	path, err := export.ExportCypher(store, *outDir)
	if err != nil {
		fail("export failed: %v", err)
	}
	if common.jsonOut {
		printJSON(map[string]any{"written": []string{path}})
		return
	}
	fmt.Printf("exports written: %s\n", path)
}

func cmdBench(args []string) {
	fs := flag.NewFlagSet("bench", flag.ExitOnError)
	indexPath := fs.String("index", defaultIndex, "binary index path")
	goldPath := fs.String("gold", defaultGold, "gold QA jsonl for the question mix")
	iterations := fs.Int("iterations", 500, "repetitions per mode")
	outPath := fs.String("out", "", "write the JSON report here")
	common := addCommon(fs)
	parseArgs(fs, args)
	view := openIndexOrFail(*indexPath)
	defer view.Close()
	items, err := eval.LoadGold(*goldPath)
	if err != nil {
		fail("error: %v", err)
	}
	questions := make([]string, len(items))
	for i, item := range items {
		questions[i] = item.Question
	}
	opts := retrieve.DefaultOptions()
	measure := func(useGraph bool) map[string]any {
		local := opts
		local.UseGraph = useGraph
		for _, question := range questions {
			_, _ = answer.Question(view, question, "offline", nil, answer.Options{Retrieve: local, MaxTokens: 120})
		}
		latencies := make([]float64, 0, *iterations)
		for i := 0; i < *iterations; i++ {
			question := questions[i%len(questions)]
			result, _ := answer.Question(view, question, "offline", nil, answer.Options{Retrieve: local, MaxTokens: 120})
			latencies = append(latencies, result.LatencyMs)
		}
		sorted := append([]float64{}, latencies...)
		sort.Float64s(sorted)
		sum := 0.0
		for _, value := range sorted {
			sum += value
		}
		return map[string]any{
			"iterations": len(sorted), "min_ms": sorted[0], "p50_ms": sorted[len(sorted)/2],
			"p95_ms": sorted[(len(sorted)*95)/100], "max_ms": sorted[len(sorted)-1],
			"mean_ms": sum / float64(len(sorted)),
		}
	}
	report := map[string]any{
		"index": *indexPath, "index_bytes": view.Size(),
		"graph": measure(true), "no_graph": measure(false),
	}
	if *outPath != "" {
		raw, err := json.MarshalIndent(report, "", "  ")
		if err != nil {
			fail("json error: %v", err)
		}
		if err := os.WriteFile(*outPath, append(raw, '\n'), 0o644); err != nil {
			fail("cannot write report: %v", err)
		}
	}
	if common.jsonOut {
		printJSON(report)
		return
	}
	printJSON(report)
}

func cmdVersion(args []string) {
	fmt.Printf("tinyrag %s (go runtime)\n", Version)
}

func usage() {
	fmt.Fprintln(os.Stderr, `usage: tinyrag <command> [flags]
commands: ingest, build, index, summarize, ask, qa, eval, export, bench, version`)
}

func main() {
	if len(os.Args) < 2 {
		usage()
		os.Exit(2)
	}
	switch os.Args[1] {
	case "ingest":
		cmdIngest(os.Args[2:])
	case "build":
		cmdBuild(os.Args[2:])
	case "index":
		cmdIndex(os.Args[2:])
	case "summarize":
		cmdSummarize(os.Args[2:])
	case "ask":
		cmdAsk(os.Args[2:])
	case "qa":
		cmdQA(os.Args[2:])
	case "eval":
		cmdEval(os.Args[2:])
	case "export":
		cmdExport(os.Args[2:])
	case "bench":
		cmdBench(os.Args[2:])
	case "version", "--version":
		cmdVersion(os.Args[2:])
	default:
		usage()
		os.Exit(2)
	}
}
