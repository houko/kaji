package protocol

import "testing"

func TestResolveShipPolicy(t *testing.T) {
	no := false
	cases := []struct {
		name    string
		repo    *ShipPolicy
		project *Project
		want    ShipPolicy
		wantErr bool
	}{
		{name: "default", want: ShipPolicy{Mode: ShipBranchPR, Prompt: ShipBranchPrompt}},
		{name: "project trunk", project: &Project{ShipMode: ShipTrunk}, want: ShipPolicy{Mode: ShipTrunk, Prompt: ShipTrunkPrompt}},
		{name: "project custom", project: &Project{ShipMode: ShipCustom, ShipPrompt: " ship-staging "}, want: ShipPolicy{Mode: ShipCustom, Prompt: "ship-staging"}},
		{name: "repo wins", repo: &ShipPolicy{Mode: ShipTrunk, TestCommand: " go test ./... ", Confirm: &no}, project: &Project{ShipMode: ShipCustom, ShipPrompt: "x"}, want: ShipPolicy{Mode: ShipTrunk, Prompt: ShipTrunkPrompt, TestCommand: "go test ./...", Confirm: &no}},
		{name: "repo prompt only", repo: &ShipPolicy{Prompt: "release"}, want: ShipPolicy{Mode: ShipBranchPR, Prompt: "release"}},
		{name: "custom without prompt", project: &Project{ShipMode: ShipCustom}, wantErr: true},
		{name: "unknown mode", repo: &ShipPolicy{Mode: "ftp"}, wantErr: true},
		{name: "invalid prompt name", repo: &ShipPolicy{Mode: ShipCustom, Prompt: "Ship It"}, wantErr: true},
	}
	for _, c := range cases {
		got, err := ResolveShipPolicy(c.repo, c.project)
		if c.wantErr {
			if err == nil {
				t.Errorf("%s: want an error, got %+v", c.name, got)
			}
			continue
		}
		if err != nil {
			t.Errorf("%s: %v", c.name, err)
			continue
		}
		if got.Mode != c.want.Mode || got.Prompt != c.want.Prompt || got.TestCommand != c.want.TestCommand || got.Confirms() != c.want.Confirms() {
			t.Errorf("%s: got %+v, want %+v", c.name, got, c.want)
		}
	}
}

func TestShipTargetDescribe(t *testing.T) {
	cases := []struct {
		target ShipTarget
		want   string
	}{
		{ShipTarget{Mode: ShipTrunk, Base: "main", Remote: "origin"}, "Push to main on origin after replaying onto it"},
		{ShipTarget{Mode: ShipBranchPR, Branch: "feat-x", Base: "main"}, "Push branch feat-x and open a pull request into main"},
		{ShipTarget{Mode: ShipBranchPR, Branch: "feat-x", Base: "main", PullRequestURL: "https://example.com/pr/7"}, "Push branch feat-x and update its pull request https://example.com/pr/7"},
		{ShipTarget{Mode: ShipCustom, Prompt: "ship-staging", Branch: "feat-x"}, "Run the saved prompt ship-staging on feat-x"},
	}
	for _, c := range cases {
		if got := c.target.Describe(); got != c.want {
			t.Errorf("Describe(%+v) = %q, want %q", c.target, got, c.want)
		}
	}
}

func TestProjectValidateShip(t *testing.T) {
	if err := (Project{}).ValidateShip(); err != nil {
		t.Fatalf("unset ship settings: %v", err)
	}
	if err := (Project{ShipMode: ShipCustom}).ValidateShip(); err == nil {
		t.Fatal("a custom ship mode without a prompt should be rejected")
	}
	if err := (Project{ShipMode: "ftp"}).ValidateShip(); err == nil {
		t.Fatal("an unknown ship mode should be rejected")
	}
}
