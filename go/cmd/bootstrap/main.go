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

	"github.com/jbaktir/tinyrag/internal/httpapi"
	"github.com/jbaktir/tinyrag/internal/index"
	"github.com/jbaktir/tinyrag/internal/lambda"
)

func envOr(key, fallback string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return fallback
}

func main() {
	serveAddr := flag.String("serve", "", "serve plain HTTP on this address, for example :8080")
	indexPath := flag.String("index", envOr("TINYRAG_INDEX", "data/graph.idx"), "binary graph index path")
	flag.Parse()

	view, err := index.Open(*indexPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "tinyrag: cannot open index %s: %v\n", *indexPath, err)
		os.Exit(1)
	}
	defer view.Close()
	cfg := httpapi.DefaultConfig()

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
