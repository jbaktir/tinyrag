// Package config loads the optional plain-JSON config file. Missing files give
// defaults. A bad optional value falls back to its default with one warning.
package config

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
)

// Config holds the tunable settings. The README has the defaults table.
type Config struct {
	Index        string  `json:"index"`
	Mode         string  `json:"mode"`
	KChunks      int     `json:"k_chunks"`
	Hops         int     `json:"hops"`
	MaxChunks    int     `json:"max_chunks"`
	MaxPaths     int     `json:"max_paths"`
	MaxTokens    int     `json:"max_tokens"`
	EmbedModel   string  `json:"embed_model"`
	Retrieval    string  `json:"retrieval"`
	HybridWeight float64 `json:"hybrid_weight"`
}

// Defaults returns the default config.
func Defaults() Config {
	return Config{
		Index: "data/graph.idx", Mode: "offline",
		KChunks: 4, Hops: 2, MaxChunks: 4, MaxPaths: 8, MaxTokens: 120,
		EmbedModel: "", Retrieval: "bm25", HybridWeight: 0.5,
	}
}

// Path resolves the config path: explicit flag, TINYRAG_CONFIG, then tinyrag.json.
func Path(flagValue string) string {
	if value := strings.TrimSpace(flagValue); value != "" {
		return value
	}
	if value := strings.TrimSpace(os.Getenv("TINYRAG_CONFIG")); value != "" {
		return value
	}
	return "tinyrag.json"
}

// Load reads path. It returns the effective config and any warnings. One bad
// optional value gives one warning and keeps that field at its default.
func Load(path string) (Config, []string) {
	cfg := Defaults()
	warnings := []string{}
	if strings.TrimSpace(path) == "" {
		return cfg, warnings
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			return cfg, warnings
		}
		return cfg, []string{fmt.Sprintf("config %s: %v; using defaults", path, err)}
	}
	var file struct {
		Index        *string  `json:"index"`
		Mode         *string  `json:"mode"`
		KChunks      *int     `json:"k_chunks"`
		Hops         *int     `json:"hops"`
		MaxChunks    *int     `json:"max_chunks"`
		MaxPaths     *int     `json:"max_paths"`
		MaxTokens    *int     `json:"max_tokens"`
		EmbedModel   *string  `json:"embed_model"`
		Retrieval    *string  `json:"retrieval"`
		HybridWeight *float64 `json:"hybrid_weight"`
	}
	if err := json.Unmarshal(raw, &file); err != nil {
		return cfg, []string{fmt.Sprintf("config %s: %v; using defaults", path, err)}
	}
	if file.Index != nil {
		if strings.TrimSpace(*file.Index) == "" {
			warnings = append(warnings, fmt.Sprintf("config %s: index is empty; using %q", path, cfg.Index))
		} else {
			cfg.Index = strings.TrimSpace(*file.Index)
		}
	}
	if file.Mode != nil {
		mode := strings.ToLower(strings.TrimSpace(*file.Mode))
		switch mode {
		case "offline", "llm", "auto":
			cfg.Mode = mode
		default:
			warnings = append(warnings, fmt.Sprintf("config %s: mode=%q is invalid; using %q", path, *file.Mode, cfg.Mode))
		}
	}
	applyInt := func(name string, value *int, minimum int, target *int) {
		if value == nil {
			return
		}
		if *value < minimum {
			warnings = append(warnings, fmt.Sprintf("config %s: %s=%d is invalid; using %d", path, name, *value, *target))
			return
		}
		*target = *value
	}
	applyInt("k_chunks", file.KChunks, 1, &cfg.KChunks)
	applyInt("hops", file.Hops, 0, &cfg.Hops)
	applyInt("max_chunks", file.MaxChunks, 1, &cfg.MaxChunks)
	applyInt("max_paths", file.MaxPaths, 1, &cfg.MaxPaths)
	applyInt("max_tokens", file.MaxTokens, 1, &cfg.MaxTokens)
	if file.EmbedModel != nil {
		cfg.EmbedModel = strings.TrimSpace(*file.EmbedModel)
	}
	if file.Retrieval != nil {
		mode := strings.ToLower(strings.TrimSpace(*file.Retrieval))
		switch mode {
		case "bm25", "dense", "hybrid":
			cfg.Retrieval = mode
		default:
			warnings = append(warnings, fmt.Sprintf("config %s: retrieval=%q is invalid; using %q", path, *file.Retrieval, cfg.Retrieval))
		}
	}
	if file.HybridWeight != nil {
		if *file.HybridWeight <= 0 || *file.HybridWeight > 1 {
			warnings = append(warnings, fmt.Sprintf("config %s: hybrid_weight=%v is invalid; using %v", path, *file.HybridWeight, cfg.HybridWeight))
		} else {
			cfg.HybridWeight = *file.HybridWeight
		}
	}
	return cfg, warnings
}
