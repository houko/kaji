package state

import (
	"slices"
	"testing"
)

func TestOnboardingFirstRunSteps(t *testing.T) {
	if got := OnboardingFirstRunSteps(true); !slices.Equal(got, []int{OnboardingLanguage, OnboardingCompany, OnboardingAppearance, OnboardingProviders, OnboardingProjects, OnboardingPhone}) {
		t.Fatalf("first run with a new company = %v", got)
	}
	if got := OnboardingFirstRunSteps(false); slices.Contains(got, OnboardingCompany) || got[0] != OnboardingLanguage || len(got) != OnboardingStepCount-1 {
		t.Fatalf("first run on a set-up host = %v", got)
	}
}

func TestOnboardingMovesThroughItsOwnSteps(t *testing.T) {
	sh := newKeymapShell(nil)
	sh.StartOnboarding(OnboardingFirstRunSteps(false))
	if !sh.OnboardingOpen.GetUntracked() || sh.OnboardingStep.GetUntracked() != OnboardingLanguage {
		t.Fatal("the wizard did not open on its first step")
	}
	if sh.MoveOnboarding(-1) {
		t.Fatal("moved before the first step")
	}
	if !sh.MoveOnboarding(1) || sh.OnboardingStep.GetUntracked() != OnboardingAppearance {
		t.Fatalf("next from Language on a set-up host went to %d, want Appearance", sh.OnboardingStep.GetUntracked())
	}
	for sh.MoveOnboarding(1) {
	}
	if sh.OnboardingStep.GetUntracked() != OnboardingPhone {
		t.Fatalf("the last step is %d, want Phone", sh.OnboardingStep.GetUntracked())
	}
	sh.FinishOnboarding("0.2.0")
	if sh.OnboardingOpen.GetUntracked() || !sh.OnboardingCompleted.GetUntracked() || sh.LastSeenRelease.GetUntracked() != "0.2.0" {
		t.Fatal("finishing the first-run wizard did not complete onboarding")
	}
	if !slices.Equal(sh.OnboardingSteps.GetUntracked(), onboardingReplay) || sh.OnboardingStep.GetUntracked() != OnboardingAppearance {
		t.Fatal("a closed wizard is not ready for the replay tour")
	}
}

func TestCompanyOnlyOnboardingKeepsTheClientsProgress(t *testing.T) {
	sh := newKeymapShell(map[string]string{"kaji.onboardingCompleted": `{"version":0,"value":true}`, "kaji.lastSeenRelease": `{"version":0,"value":"0.1.0"}`})
	sh.StartOnboarding([]int{OnboardingCompany})
	if !sh.OnboardingCompanyOnly() || sh.OnboardingPosition() != 0 || sh.MoveOnboarding(1) {
		t.Fatal("the company-only wizard is not a single Company step")
	}
	sh.FinishOnboarding("0.2.0")
	if sh.OnboardingOpen.GetUntracked() || sh.LastSeenRelease.GetUntracked() != "0.1.0" || sh.KeymapNoticeSeen.GetUntracked() {
		t.Fatal("closing the company-only wizard marked release notes or the key comparison as seen")
	}
	if sh.OnboardingCompanyOnly() {
		t.Fatal("the next wizard would still be company-only")
	}
}
