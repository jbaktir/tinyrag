package embed

import (
	"strings"
	"unicode"
)

func isCJKRune(r rune) bool {
	return (r >= 0x4E00 && r <= 0x9FFF) || (r >= 0x3400 && r <= 0x4DBF) ||
		(r >= 0x20000 && r <= 0x2A6DF) || (r >= 0x2A700 && r <= 0x2B73F) ||
		(r >= 0x2B740 && r <= 0x2B81F) || (r >= 0x2B820 && r <= 0x2CEAF) ||
		(r >= 0xF900 && r <= 0xFAFF) || (r >= 0x2F800 && r <= 0x2FA1F)
}

func isPunct(r rune) bool {
	if (r >= 33 && r <= 47) || (r >= 58 && r <= 64) || (r >= 91 && r <= 96) || (r >= 123 && r <= 126) {
		return true
	}
	return unicode.IsPunct(r)
}

func normalizeRune(r rune) string {
	if mapped, ok := normalizeTable[r]; ok {
		return mapped
	}
	lower := unicode.ToLower(r)
	if lower == r {
		return string(r)
	}
	if mapped, ok := normalizeTable[lower]; ok {
		return mapped
	}
	return string(lower)
}

// normalizeText applies BERT basic normalization: strip control characters,
// map whitespace to a space, split CJK characters, strip accents, lowercase.
func normalizeText(text string) string {
	var b strings.Builder
	b.Grow(len(text))
	for _, r := range text {
		if r == 0 || r == 0xFFFD {
			continue
		}
		if r == '\t' || r == '\n' || r == '\r' || unicode.IsSpace(r) {
			b.WriteByte(' ')
			continue
		}
		if r < 32 || (r >= 127 && r < 160) {
			continue
		}
		if isCJKRune(r) {
			b.WriteByte(' ')
			b.WriteString(string(r))
			b.WriteByte(' ')
			continue
		}
		b.WriteString(normalizeRune(r))
	}
	return b.String()
}

// wordpieceIDs splits normalized text with BertPreTokenizer then greedy
// longest-match WordPiece.
func (m *Model) wordpieceIDs(normalized string) []int32 {
	ids := make([]int32, 0, 32)
	for _, token := range strings.Fields(normalized) {
		// Split punctuation into separate tokens.
		parts := make([]string, 0, 1)
		var cur strings.Builder
		for _, r := range token {
			if isPunct(r) {
				if cur.Len() > 0 {
					parts = append(parts, cur.String())
					cur.Reset()
				}
				parts = append(parts, string(r))
			} else {
				cur.WriteRune(r)
			}
		}
		if cur.Len() > 0 {
			parts = append(parts, cur.String())
		}
		for _, word := range parts {
			runes := []rune(word)
			if len(runes) > 100 {
				ids = append(ids, int32(m.h.unkID))
				continue
			}
			start := 0
			bad := false
			sub := make([]int32, 0, 4)
			for start < len(runes) {
				end := len(runes)
				found := int32(-1)
				for start < end {
					piece := string(runes[start:end])
					if start > 0 {
						piece = "##" + piece
					}
					if id, ok := m.vocab[piece]; ok {
						found = id
						break
					}
					end--
				}
				if found < 0 {
					bad = true
					break
				}
				sub = append(sub, found)
				start = end
			}
			if bad {
				ids = append(ids, int32(m.h.unkID))
			} else {
				ids = append(ids, sub...)
			}
		}
	}
	return ids
}

// tokenize returns CLS + padded WordPiece ids + SEP, truncated to maxLen.
func (m *Model) tokenize(text string, maxLen int) []int32 {
	pieces := m.wordpieceIDs(normalizeText(text))
	if maxLen <= 0 || maxLen > m.h.maxPos {
		maxLen = m.h.maxPos
	}
	if maxLen < 2 {
		maxLen = 2
	}
	if len(pieces) > maxLen-2 {
		pieces = pieces[:maxLen-2]
	}
	ids := make([]int32, 0, len(pieces)+2)
	ids = append(ids, int32(m.h.clsID))
	ids = append(ids, pieces...)
	ids = append(ids, int32(m.h.sepID))
	return ids
}
