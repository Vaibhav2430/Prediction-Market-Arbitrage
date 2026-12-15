package discovery

import (
	"regexp"
	"strings"

	"github.com/Vaibhav2430/Prediction-Market-Arbitrage/internal/matching"
)

// This is a narrow family guard, not extraction or proof of contract rules.
// Search results include companies, sale events and the surname Retailleau.
// Require an explicit aggregate US-retail-sales subject in a title or primary
// conditional rule; incidental mentions in descriptions do not qualify.
var retailSalesSubject = regexp.MustCompile(`(?i)^(?:will |what will |how much will |if )?(?:the )?(?:US|U\.S\.|United States)\s+retail(?:\s+(?:and|&)\s+food\s+services)?\s+sales\b`)

func retailSalesSupported(c matching.Contract) bool {
	first := strings.Split(c.RulesPrimary, "\n\n")[0]
	return retailSalesSubject.MatchString(strings.TrimSpace(c.Title)) || retailSalesSubject.MatchString(strings.TrimSpace(first))
}
