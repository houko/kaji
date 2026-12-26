//go:build !js

package session

import (
	"regexp"
	"testing"
)

func TestUsageLimitMatcherParity(t *testing.T) {
	refUsage := regexp.MustCompile(`(?i)you(?:'|’)ve hit your (?:(?:session|weekly|5[- ]hour|usage) )?limit|usage[ _-]?limit|usagelimitexceeded|rate[ _-]?limit|too many requests`)
	refBilling := regexp.MustCompile(`(?i)insufficient_quota|billing_error|exceeded your current quota|credit balance (?:is )?too low|credits? (?:depleted|exhausted)|out of credits`)
	refAccount := regexp.MustCompile(`(?i)usage[ _-]?limit|hit your`)

	cases := []string{
		"",
		"You've hit your limit",
		"You’ve hit your weekly limit",
		"You've hit your 5-hour limit",
		"You've hit your 5 hour limit",
		"You've hit your session limit",
		"You've hit your usage limit",
		"You've hit your daily limit",
		"usage_limit_reached",
		"usage-limit",
		"usage limit",
		"usagelimit",
		"usageLimitExceeded",
		"rate_limit",
		"rate-limit",
		"rate limit",
		"ratelimit",
		"429 Too Many Requests",
		"insufficient_quota",
		"billing_error",
		"exceeded your current quota",
		"credit balance too low",
		"credit balance is too low",
		"credit depleted",
		"credits depleted",
		"credit exhausted",
		"credits exhausted",
		"out of credits",
		"credit card declined",
		"normal error message",
		"you hit your target",
		"API Error: 529 Overloaded",
	}
	for _, tc := range cases {
		if got, want := isUsageLimitText(tc), refUsage.MatchString(tc); got != want {
			t.Errorf("isUsageLimitText(%q) = %v, want %v", tc, got, want)
		}
		if got, want := isBillingDepletionText(tc), refBilling.MatchString(tc); got != want {
			t.Errorf("isBillingDepletionText(%q) = %v, want %v", tc, got, want)
		}
		if got, want := isAccountLimitText(tc), refAccount.MatchString(tc); got != want {
			t.Errorf("isAccountLimitText(%q) = %v, want %v", tc, got, want)
		}
	}
}
