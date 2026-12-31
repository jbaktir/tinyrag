// Package examples holds runnable examples for the tinyrag extension points.
package examples

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/jbaktir/tinyrag/internal/config"
)

// Example_configFile loads the checked-in example config file.
func Example_configFile() {
	cfg, warnings := config.Load("../../tinyrag.example.json")
	fmt.Println(cfg.Index, cfg.Mode, cfg.KChunks, len(warnings))
	// Output: data/graph.idx offline 4 0
}

// Example_configBadValue shows one bad optional value falling back with one warning.
func Example_configBadValue() {
	dir, err := os.MkdirTemp("", "tinyrag-config-")
	if err != nil {
		panic(err)
	}
	defer os.RemoveAll(dir)
	path := filepath.Join(dir, "tinyrag.json")
	if err := os.WriteFile(path, []byte(`{"k_chunks": -1}`), 0o644); err != nil {
		panic(err)
	}
	cfg, warnings := config.Load(path)
	fmt.Println(cfg.KChunks, len(warnings))
	// Output: 4 1
}
