package qualify

import "testing"

func TestQualificationKeywordsAndNegatedForms(t *testing.T) {
	seeking := []string{
		"What exception applies to this rule?",
		"What limitation or condition applies to this rule?",
		"Unless the tenant pays, can the unit be entered?",
		"Who is exempt from the fee?",
		"Which expenses are excluded from the total?",
		"Which items does the policy not apply to?",
		"What is the limit on nightly jobs?",
		"Is a permit required only if work exceeds the cap?",
		"Are these purchases subject to tax?",
		"Who does not qualify for the credit?",
		"Which items are not eligible for refund?",
		"Do not apply the discount when the order is small.",
	}
	for _, question := range seeking {
		if !IsQualificationSeeking(question) {
			t.Errorf("question should be qualification-seeking: %q", question)
		}
	}
	normal := []string{
		"Who maintains Orbit?",
		"Which region does Orbit run in?",
		"What catalog number is assigned to the 2025 edition of IRS Publication 17?",
		"Where does Helios store job state?",
		"What is the capital of France?",
	}
	for _, question := range normal {
		if IsQualificationSeeking(question) {
			t.Errorf("question should be normal: %q", question)
		}
	}
}
