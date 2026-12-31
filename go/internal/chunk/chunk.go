// Package chunk implements deterministic markdown chunking.
// Each chunk has a stable id: "<doc_id>#<index:04d>".
package chunk

import (
	"fmt"
	"strings"

	"github.com/jbaktir/tinyrag/internal/graph"
	"github.com/jbaktir/tinyrag/internal/textutil"
)

func hardSplit(text string, maxChars int) []string {
	pieces := []string{}
	rest := text
	for textutil.RuneLen(rest) > maxChars {
		prefixEnd := textutil.RunePrefixBytes(rest, maxChars)
		cut := strings.LastIndex(rest[:prefixEnd], " ")
		if cut <= 0 {
			cut = prefixEnd
		}
		pieces = append(pieces, strings.TrimSpace(rest[:cut]))
		rest = strings.TrimSpace(rest[cut:])
	}
	if rest != "" {
		pieces = append(pieces, rest)
	}
	return pieces
}

func packSentences(paragraph string, maxChars int) []string {
	pieces := []string{}
	current := ""
	for _, sentence := range textutil.SplitSentences(paragraph) {
		if textutil.RuneLen(sentence) > maxChars {
			if current != "" {
				pieces = append(pieces, current)
				current = ""
			}
			pieces = append(pieces, hardSplit(sentence, maxChars)...)
			continue
		}
		candidate := strings.TrimSpace(current + " " + sentence)
		if current != "" && textutil.RuneLen(candidate) > maxChars {
			pieces = append(pieces, current)
			current = sentence
		} else {
			current = candidate
		}
	}
	if current != "" {
		pieces = append(pieces, current)
	}
	return pieces
}

func tailOverlap(text string, overlapChars int) string {
	if overlapChars <= 0 {
		return ""
	}
	sentences := textutil.SplitSentences(text)
	picked := []string{}
	total := 0
	for i := len(sentences) - 1; i >= 0; i-- {
		sentence := sentences[i]
		if total+textutil.RuneLen(sentence)+1 > overlapChars {
			break
		}
		picked = append([]string{sentence}, picked...)
		total += textutil.RuneLen(sentence) + 1
	}
	if len(picked) > 0 {
		return strings.Join(picked, " ")
	}
	if textutil.RuneLen(text) <= overlapChars {
		return text
	}
	prefixEnd := textutil.RunePrefixBytes(text, overlapChars)
	cut := strings.LastIndex(text[:prefixEnd], " ")
	if cut <= 0 {
		cut = prefixEnd
	}
	return strings.TrimSpace(text[:cut])
}

func markdownUnits(text string) [][2]string {
	units := [][2]string{}
	blocks := [][2]string{}
	heading := ""
	buffer := []string{}
	flush := func() {
		if len(buffer) > 0 {
			blocks = append(blocks, [2]string{heading, strings.TrimSpace(strings.Join(buffer, "\n"))})
			buffer = []string{}
		}
	}
	for _, raw := range strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n") {
		line := strings.TrimRight(raw, " \t\r")
		trimmedLeft := strings.TrimLeft(line, " \t")
		if strings.HasPrefix(trimmedLeft, "#") {
			flush()
			newHeading := strings.TrimSpace(strings.TrimLeft(trimmedLeft, "#"))
			if newHeading != "" {
				heading = newHeading
			}
			continue
		}
		buffer = append(buffer, line)
	}
	flush()
	for _, block := range blocks {
		for _, paragraph := range textutil.SplitParagraphs(block[1]) {
			units = append(units, [2]string{block[0], paragraph})
		}
	}
	return units
}

// ChunkDocument splits text into chunks by heading and paragraph.
func ChunkDocument(docID, text string, maxChars, overlapChars int) ([]graph.Chunk, error) {
	if maxChars < 40 {
		return nil, fmt.Errorf("max_chars must be at least 40")
	}
	if overlapChars < 0 || overlapChars >= maxChars {
		return nil, fmt.Errorf("overlap_chars must be >= 0 and < max_chars")
	}
	chunks := []graph.Chunk{}
	parts := []string{}
	partLen := 0
	currentHeading := ""

	flush := func() {
		if len(parts) == 0 {
			return
		}
		body := strings.TrimSpace(strings.Join(parts, "\n\n"))
		if body != "" {
			index := len(chunks)
			chunks = append(chunks, graph.Chunk{
				ID:      fmt.Sprintf("%s#%04d", docID, index),
				DocID:   docID,
				Index:   index,
				Heading: currentHeading,
				Text:    body,
			})
		}
		parts = []string{}
		partLen = 0
	}

	for _, unit := range markdownUnits(text) {
		heading := unit[0]
		paragraph := unit[1]
		pieces := []string{paragraph}
		if textutil.RuneLen(paragraph) > maxChars {
			pieces = packSentences(paragraph, maxChars)
		}
		for _, piece := range pieces {
			if len(parts) > 0 && heading != currentHeading {
				flush()
			}
			if len(parts) > 0 && partLen+textutil.RuneLen(piece)+2 > maxChars {
				previous := strings.Join(parts, "\n\n")
				flush()
				overlap := tailOverlap(previous, overlapChars)
				if overlap != "" && textutil.RuneLen(overlap)+textutil.RuneLen(piece)+2 <= maxChars {
					currentHeading = heading
					parts = []string{overlap}
					partLen = textutil.RuneLen(overlap)
				}
			}
			if len(parts) == 0 {
				currentHeading = heading
			}
			parts = append(parts, piece)
			partLen += textutil.RuneLen(piece) + 2
		}
	}
	flush()
	return chunks, nil
}
