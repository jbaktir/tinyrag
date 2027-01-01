// Command bootstrap is the tinyrag Lambda handler and HTTP server. It maps
// the binary graph index read-only and answers questions from it.
//
//	bootstrap -serve :8080 -index data/graph.idx
//	bootstrap                 (Lambda runtime loop from AWS_LAMBDA_RUNTIME_API)
package main

import (
	"flag"
	"fmt"
	"net/http"
	"os"
	"time"

	"github.com/jbaktir/tinyrag/internal/config"
	"github.com/jbaktir/tinyrag/internal/embed"
	"github.com/jbaktir/tinyrag/internal/httpapi"
	"github.com/jbaktir/tinyrag/internal/index"
	"github.com/jbaktir/tinyrag/internal/lambda"
	"github.com/jbaktir/tinyrag/internal/retrieve"
)

func main() {
	serveAddr := flag.String("serve", "", "serve plain HTTP on this address, for example :8080")
	indexPath := flag.String("index", "", "binary graph index path (default: TINYRAG_INDEX, config index, or data/graph.idx)")
	configPath := flag.String("config", "", "config JSON path (default: TINYRAG_CONFIG or tinyrag.json)")
	flag.Parse()

	fileCfg, warnings := config.Load(config.Path(*configPath))
	for _, warning := range warnings {
		fmt.Fprintln(os.Stderr, "tinyrag: warning:", warning)
	}
	resolvedIndex := *indexPath
	if resolvedIndex == "" {
		resolvedIndex = os.Getenv("TINYRAG_INDEX")
	}
	if resolvedIndex == "" {
		resolvedIndex = fileCfg.Index
	}

	view, err := index.Open(resolvedIndex)
	if err != nil {
		fmt.Fprintf(os.Stderr, "tinyrag: cannot open index %s: %v\n", resolvedIndex, err)
		os.Exit(1)
	}
	defer view.Close()

	embedModelPath := fileCfg.EmbedModel
	if value := os.Getenv("TINYRAG_EMBED_MODEL"); value != "" {
		embedModelPath = value
	}
	var model *embed.Model
	if embedModelPath != "" {
		model, err = embed.Load(embedModelPath)
		if err != nil {
			fmt.Fprintf(os.Stderr, "tinyrag: cannot load embedding model %s: %v\n", embedModelPath, err)
			os.Exit(1)
		}
		defer model.Close()
	}
	retrievalMode := fileCfg.Retrieval
	if value := os.Getenv("TINYRAG_RETRIEVAL"); value != "" {
		retrievalMode = value
	}
	if retrievalMode != "bm25" && (model == nil || !view.HasEmbeddings()) {
		fmt.Fprintf(os.Stderr, "tinyrag: retrieval %s needs an embedding model and an index with embeddings\n", retrievalMode)
		os.Exit(1)
	}
	cfg := httpapi.DefaultConfig()
	cfg.Mode = fileCfg.Mode
	cfg.Retrieve = retrieve.Options{
		KChunks: fileCfg.KChunks, Hops: fileCfg.Hops, MaxChunks: fileCfg.MaxChunks,
		MaxPaths: fileCfg.MaxPaths, UseGraph: true,
		QueryEmbedder: model, RetrievalMode: retrievalMode, HybridWeight: fileCfg.HybridWeight,
	}
	cfg.MaxTokens = fileCfg.MaxTokens

	if *serveAddr != "" {
		server := &http.Server{
			Addr:              *serveAddr,
			Handler:           httpapi.Handler(view, cfg),
			ReadHeaderTimeout: 5 * time.Second,
		}
		if err := server.ListenAndServe(); err != nil {
			fmt.Fprintf(os.Stderr, "tinyrag: server stopped: %v\n", err)
			os.Exit(1)
		}
		return
	}
	if os.Getenv("AWS_LAMBDA_RUNTIME_API") != "" {
		if err := lambda.Serve(view, cfg); err != nil {
			fmt.Fprintf(os.Stderr, "tinyrag: lambda loop stopped: %v\n", err)
			os.Exit(1)
		}
		return
	}
	if port := os.Getenv("PORT"); port != "" {
		// Cloud Run sets PORT. Serve plain HTTP on :PORT.
		server := &http.Server{
			Addr:              ":" + port,
			Handler:           httpapi.Handler(view, cfg),
			ReadHeaderTimeout: 5 * time.Second,
		}
		if err := server.ListenAndServe(); err != nil {
			fmt.Fprintf(os.Stderr, "tinyrag: server stopped: %v\n", err)
			os.Exit(1)
		}
		return
	}
	fmt.Fprintln(os.Stderr, "usage: bootstrap -serve :8080 [-index data/graph.idx]")
	fmt.Fprintln(os.Stderr, "       bootstrap    (when AWS_LAMBDA_RUNTIME_API or PORT is set)")
	os.Exit(2)
}
