package chunk

import (
	"strings"
	"testing"
)

func TestChunkDocumentStableIDsAndHeadings(t *testing.T) {
	text := "# Title\n\n" + strings.Repeat("Alpha uses Beta for work. ", 12) + "\n\n## Second\n\nGamma runs in Harbor.\n"
	chunks, err := ChunkDocument("doc", text, 120, 30)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(chunks) < 2 {
		t.Fatalf("expected at least 2 chunks, got %d", len(chunks))
	}
	for i, c := range chunks {
		wantID := "doc#" + pad4(i)
		if c.ID != wantID {
			t.Errorf("chunk %d id = %q, want %q", i, c.ID, wantID)
		}
		if c.DocID != "doc" || c.Index != i {
			t.Errorf("chunk %d doc/index = %q/%d", i, c.DocID, c.Index)
		}
		if c.Text == "" || len([]rune(c.Text)) > 120 {
			t.Errorf("chunk %d text length = %d", i, len([]rune(c.Text)))
		}
	}
	again, err := ChunkDocument("doc", text, 120, 30)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(again) != len(chunks) {
		t.Fatalf("chunking is not deterministic")
	}
	for i := range chunks {
		if again[i] != chunks[i] {
			t.Fatalf("chunk %d differs between runs", i)
		}
	}
	last := chunks[len(chunks)-1]
	if last.Heading != "Second" {
		t.Errorf("last chunk heading = %q, want Second", last.Heading)
	}
}

func TestChunkDocumentKeepsHeadingChange(t *testing.T) {
	text := "# One\n\nAlpha text.\n\n# Two\n\nBeta text.\n"
	chunks, err := ChunkDocument("doc", text, 400, 40)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(chunks) != 2 {
		t.Fatalf("expected 2 chunks, got %d", len(chunks))
	}
	if chunks[0].Heading != "One" || chunks[1].Heading != "Two" {
		t.Errorf("headings = %q, %q", chunks[0].Heading, chunks[1].Heading)
	}
	if !strings.Contains(chunks[0].Text, "Alpha text.") || !strings.Contains(chunks[1].Text, "Beta text.") {
		t.Errorf("chunk text lost content")
	}
}

func TestChunkDocumentTable(t *testing.T) {
	cases := []struct {
		name      string
		maxChars  int
		overlap   int
		wantError bool
	}{
		{"too small", 39, 0, true},
		{"negative overlap", 100, -1, true},
		{"overlap equals max", 100, 100, true},
		{"valid minimum", 40, 0, false},
		{"valid defaults", 480, 80, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := ChunkDocument("doc", "# H\n\nSome text here.", tc.maxChars, tc.overlap)
			if tc.wantError && err == nil {
				t.Fatalf("expected error")
			}
			if !tc.wantError && err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
		})
	}
}

func pad4(value int) string {
	digits := "0123456789"
	out := []byte{digits[(value/1000)%10], digits[(value/100)%10], digits[(value/10)%10], digits[value%10]}
	return string(out)
}
