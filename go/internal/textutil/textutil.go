// Package textutil holds shared text helpers. Standard library only.
package textutil

import (
	"crypto/sha256"
	"encoding/hex"
	"regexp"
	"strings"
	"unicode/utf8"
)

var stopwords = makeSet(`
	a an the and or but if then else of to in on at by for with from as is are was were be been
	being this that these those it its into over under about after before between during without
	within which who whom whose what when where why how does do did has have had not no yes can
	could should would will may might must than too very also just more most some any each every
	all both few many such other only own same so up down out off again further once here there
	i you he she we they them his her their our your my me him us
`)

var wordRe = regexp.MustCompile(`[A-Za-z0-9][A-Za-z0-9_'-]*`)
var tokenCountRe = regexp.MustCompile(`\w+|[^\w\s]`)
var paragraphSplitRe = regexp.MustCompile(`\n\s*\n`)
var spaceRunRe = regexp.MustCompile(`[ \t]+`)
var possRe = regexp.MustCompile(`'s\b`)
var nonAlnumRe = regexp.MustCompile(`[^a-z0-9]+`)

func makeSet(text string) map[string]bool {
	out := map[string]bool{}
	for _, word := range strings.Fields(text) {
		out[word] = true
	}
	return out
}

// IsStopword reports whether word is in the stopword list.
func IsStopword(word string) bool {
	return stopwords[word]
}

// Tokenize returns lowercase words matching [A-Za-z0-9][A-Za-z0-9_'-]*.
func Tokenize(text string) []string {
	raw := wordRe.FindAllString(text, -1)
	out := make([]string, len(raw))
	for i, word := range raw {
		out[i] = strings.ToLower(word)
	}
	return out
}

// ContentWords returns tokens that are not stopwords and are at least 2 chars
// (single digits are kept).
func ContentWords(text string) []string {
	out := []string{}
	for _, word := range Tokenize(text) {
		if stopwords[word] {
			continue
		}
		if len(word) < 2 && !isDigits(word) {
			continue
		}
		out = append(out, word)
	}
	return out
}

func isDigits(word string) bool {
	if word == "" {
		return false
	}
	for _, r := range word {
		if r < '0' || r > '9' {
			return false
		}
	}
	return true
}

// SplitParagraphs splits on blank lines and collapses runs of spaces/tabs.
func SplitParagraphs(text string) []string {
	text = strings.TrimSpace(text)
	if text == "" {
		return nil
	}
	parts := paragraphSplitRe.Split(text, -1)
	out := []string{}
	for _, part := range parts {
		part = strings.TrimSpace(spaceRunRe.ReplaceAllString(part, " "))
		if part != "" {
			out = append(out, part)
		}
	}
	return out
}

// SplitSentences collapses whitespace, then splits after . ! ? before an
// uppercase letter, digit, quote or opening parenthesis.
func SplitSentences(text string) []string {
	text = strings.Join(strings.Fields(text), " ")
	if text == "" {
		return nil
	}
	out := []string{}
	start := 0
	n := len(text)
	for i := 0; i < n; i++ {
		c := text[i]
		if c != '.' && c != '!' && c != '?' {
			continue
		}
		j := i + 1
		if j >= n || !isSpaceByte(text[j]) {
			continue
		}
		for j < n && isSpaceByte(text[j]) {
			j++
		}
		if j >= n {
			break
		}
		next := text[j]
		if (next >= 'A' && next <= 'Z') || (next >= '0' && next <= '9') || next == '"' || next == '\'' || next == '(' {
			piece := strings.TrimSpace(text[start : i+1])
			if piece != "" {
				out = append(out, piece)
			}
			start = j
			i = j - 1
		}
	}
	last := strings.TrimSpace(text[start:])
	if last != "" {
		out = append(out, last)
	}
	return out
}

func isSpaceByte(b byte) bool {
	return b == ' ' || b == '\t' || b == '\n' || b == '\r' || b == '\f' || b == '\v'
}

// EstimateTokens is a rough token count: words plus punctuation tokens.
func EstimateTokens(text string) int {
	if text == "" {
		return 0
	}
	return len(tokenCountRe.FindAllString(text, -1))
}

// SHA256Text returns the hex sha256 of text.
func SHA256Text(text string) string {
	sum := sha256.Sum256([]byte(text))
	return hex.EncodeToString(sum[:])
}

// NormalizeName lowercases, drops possessive 's, and reduces runs of
// non-alphanumerics to one space.
func NormalizeName(name string) string {
	name = strings.ToLower(strings.TrimSpace(name))
	name = strings.ReplaceAll(name, "\u2019", "'")
	name = possRe.ReplaceAllString(name, "")
	name = nonAlnumRe.ReplaceAllString(name, " ")
	return strings.TrimSpace(name)
}

// Slugify turns a name into an id like "kestrel_labs".
func Slugify(name string) string {
	base := NormalizeName(name)
	slug := strings.Trim(strings.ReplaceAll(nonAlnumRe.ReplaceAllString(base, "_"), " ", "_"), "_")
	if slug == "" {
		return "node"
	}
	return slug
}

// StemKey strips a common English suffix from a word.
func StemKey(word string) string {
	w := strings.ToLower(word)
	for _, suffix := range []string{"ing", "ed", "es", "s"} {
		if len(w) > len(suffix)+3 && strings.HasSuffix(w, suffix) {
			return w[:len(w)-len(suffix)]
		}
	}
	return w
}

// TermMatches is the forgiving lexical match used by retrieval and answers.
func TermMatches(term, word string) bool {
	if term == word {
		return true
	}
	if len(term) >= 3 && len(word) >= 3 {
		if strings.HasPrefix(word, term) || strings.HasPrefix(term, word) {
			return true
		}
	}
	if len(term) >= 5 && len(word) >= 5 && term[:5] == word[:5] {
		return true
	}
	return StemKey(term) == StemKey(word)
}

func isWordByte(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z') || (b >= '0' && b <= '9')
}

// HasPhrase reports whether phrase occurs in text with no ASCII letter or
// digit directly before or after it. Both strings must be lowercase.
func HasPhrase(textLower, phraseLower string) bool {
	if phraseLower == "" {
		return false
	}
	from := 0
	for {
		idx := strings.Index(textLower[from:], phraseLower)
		if idx < 0 {
			return false
		}
		start := from + idx
		end := start + len(phraseLower)
		beforeOK := start == 0 || !isWordByte(textLower[start-1])
		afterOK := end == len(textLower) || !isWordByte(textLower[end])
		if beforeOK && afterOK {
			return true
		}
		from = start + 1
		if from >= len(textLower) {
			return false
		}
	}
}

// NamedIn is HasPhrase with a minimum name length of 3.
func NamedIn(sentenceLower, name string) bool {
	lowered := strings.ToLower(name)
	if len(lowered) < 3 {
		return false
	}
	return HasPhrase(sentenceLower, lowered)
}

// RuneLen returns the number of runes in s.
func RuneLen(s string) int {
	return utf8.RuneCountInString(s)
}

// RunePrefixBytes returns the byte offset of the first n runes of s.
func RunePrefixBytes(s string, n int) int {
	if n <= 0 {
		return 0
	}
	count := 0
	for i := range s {
		if count == n {
			return i
		}
		count++
	}
	return len(s)
}
