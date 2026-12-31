package folderqa

import (
	"path/filepath"
	"strings"
	"testing"
)

func docsDir() string {
	return filepath.Join("..", "..", "..", "examples", "docs")
}

func TestRunAnswersFromFolder(t *testing.T) {
	result, err := Run(Options{
		DocsDir: docsDir(), Question: "Which system stores Cedar audit logs?",
		Mode: "offline", UseGraph: true, KChunks: 4, Hops: 2, MaxChunks: 4, MaxPaths: 8, MaxTokens: 120,
	})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if result.Abstained {
		t.Fatalf("unexpected abstain: %+v", result)
	}
	if !strings.Contains(result.Answer, "Ledger") {
		t.Errorf("answer = %q, want Ledger", result.Answer)
	}
	found := false
	for _, citation := range result.Citations {
		if citation == "ledger#0000" {
			found = true
		}
	}
	if !found {
		t.Errorf("citations = %v, want ledger#0000", result.Citations)
	}
}

func TestRunAbstainsOnUnknownQuestion(t *testing.T) {
	result, err := Run(Options{
		DocsDir: docsDir(), Question: "Who won the 1998 World Cup?",
		Mode: "offline", UseGraph: true, KChunks: 4, Hops: 2, MaxChunks: 4, MaxPaths: 8, MaxTokens: 120,
	})
	if err != nil {
		t.Fatalf("Run: %v", err)
	}
	if !result.Abstained || result.Answer != "I cannot answer from the corpus evidence." {
		t.Errorf("answer = %q abstained=%v", result.Answer, result.Abstained)
	}
}

func TestRunRejectsMissingFolder(t *testing.T) {
	if _, err := Run(Options{DocsDir: filepath.Join(t.TempDir(), "missing"), Question: "q"}); err == nil {
		t.Fatalf("expected error for missing docs folder")
	}
}
