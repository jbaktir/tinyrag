package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestDefaults(t *testing.T) {
	want := Config{Index: "data/graph.idx", Mode: "offline", KChunks: 4, Hops: 2, MaxChunks: 4, MaxPaths: 8, MaxTokens: 120, EmbedModel: "", Retrieval: "bm25", HybridWeight: 0.5}
	if got := Defaults(); got != want {
		t.Fatalf("defaults = %+v, want %+v", got, want)
	}
}

func TestLoadTable(t *testing.T) {
	dir := t.TempDir()
	write := func(name, body string) string {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		return path
	}
	cases := []struct {
		name         string
		path         string
		wantMode     string
		wantKChunks  int
		wantPaths    int
		wantWarnings int
	}{
		{"missing file", filepath.Join(dir, "missing.json"), "offline", 4, 8, 0},
		{"valid file", write("valid.json", `{"index":"x.idx","mode":"auto","k_chunks":6,"hops":0,"max_chunks":5,"max_paths":3,"max_tokens":80}`), "auto", 6, 3, 0},
		{"bad k_chunks", write("bad-int.json", `{"k_chunks":-2,"hops":1}`), "offline", 4, 8, 1},
		{"bad mode", write("bad-mode.json", `{"mode":"turbo"}`), "offline", 4, 8, 1},
		{"bad type", write("bad-type.json", `{"k_chunks":"many"}`), "offline", 4, 8, 1},
		{"bad json", write("bad-json.json", `{"k_chunks":`), "offline", 4, 8, 1},
		{"unknown key ignored", write("unknown.json", `{"k_chunks":7,"future_flag":true}`), "offline", 7, 8, 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cfg, warnings := Load(tc.path)
			if cfg.Mode != tc.wantMode || cfg.KChunks != tc.wantKChunks || cfg.MaxPaths != tc.wantPaths {
				t.Errorf("cfg = %+v", cfg)
			}
			if len(warnings) != tc.wantWarnings {
				t.Errorf("warnings = %v, want %d", warnings, tc.wantWarnings)
			}
			if tc.name == "valid file" && (cfg.Index != "x.idx" || cfg.Hops != 0 || cfg.MaxChunks != 5 || cfg.MaxTokens != 80) {
				t.Errorf("valid file fields wrong: %+v", cfg)
			}
		})
	}
}

func TestPathPrecedence(t *testing.T) {
	t.Setenv("TINYRAG_CONFIG", "env.json")
	if got := Path("flag.json"); got != "flag.json" {
		t.Errorf("flag path = %q", got)
	}
	if got := Path(""); got != "env.json" {
		t.Errorf("env path = %q", got)
	}
	t.Setenv("TINYRAG_CONFIG", "")
	if got := Path(""); got != "tinyrag.json" {
		t.Errorf("default path = %q", got)
	}
}
