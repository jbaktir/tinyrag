// Package qualify classifies questions that ask about exceptions,
// limitations, conditions, or eligibility. It uses a fixed word list and no
// model.
package qualify

import (
	"regexp"
	"strings"
)

// Keywords are the single words that mark a qualification-seeking question.
var Keywords = []string{
	"except", "excepts", "exception", "exceptions",
	"unless",
	"exempt", "exempted", "exempts", "exemption", "exemptions",
	"exclude", "excludes", "excluded", "excluding", "exclusion",
	"limit", "limits", "limited", "limiting", "limitation", "limitations",
	"condition", "conditions", "conditional", "conditionally",
	"qualify", "qualifies", "qualified", "qualifying", "qualification", "qualifications",
	"eligibility", "eligible", "ineligible",
}

// Phrases are multi-word markers from the same list.
var Phrases = []string{
	"does not apply", "do not apply", "doesn't apply", "don't apply", "not apply",
	"only if", "subject to",
}

// Negations mark a negated form when a qualification root follows nearby.
var Negations = []string{
	"not", "no", "never", "without", "cannot", "can't", "doesn't", "don't",
	"isn't", "aren't", "won't", "doesnt", "dont", "isnt", "arent",
}

var negationRoots = map[string]bool{
	"apply": true, "applies": true, "exempt": true, "exempted": true,
	"eligible": true, "qualify": true, "qualifies": true, "qualified": true,
	"limit": true, "limits": true, "limited": true, "limitation": true,
	"condition": true, "conditions": true, "exclude": true, "excluded": true,
	"covered": true, "allowed": true, "permitted": true, "included": true,
}

var wordRE = regexp.MustCompile(`[a-z0-9']+`)

func containsWord(words []string, target string) bool {
	for _, word := range words {
		if word == target {
			return true
		}
	}
	return false
}

// IsQualificationSeeking reports whether the question asks about an
// exception, limitation, condition, eligibility, or a negated form.
func IsQualificationSeeking(question string) bool {
	lower := strings.ToLower(question)
	tokens := wordRE.FindAllString(lower, -1)
	if len(tokens) == 0 {
		return false
	}
	for _, token := range tokens {
		if containsWord(Keywords, token) {
			return true
		}
	}
	padded := " " + strings.Join(tokens, " ") + " "
	for _, phrase := range Phrases {
		if strings.Contains(padded, " "+phrase+" ") {
			return true
		}
	}
	for i, token := range tokens {
		if !containsWord(Negations, token) {
			continue
		}
		for j := i + 1; j <= i+2 && j < len(tokens); j++ {
			if negationRoots[tokens[j]] {
				return true
			}
		}
	}
	return false
}
