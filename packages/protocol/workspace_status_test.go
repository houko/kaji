package protocol

import "testing"

func TestWorkspaceProvenance(t *testing.T) {
	run := map[string]string{LabelScheduleRun: "run-1"}
	cases := []struct {
		name     string
		ws       Workspace
		sessions []SessionSnapshot
		want     WorkspaceProvenance
	}{
		{"legacy", Workspace{ID: "w"}, nil, ProvenanceUser},
		{"recorded", Workspace{ID: "w", CreatedBy: ProvenanceCLI}, nil, ProvenanceCLI},
		{"arena wins", Workspace{ID: "w", CreatedBy: ProvenanceUser, ArenaGroupID: "arena-1"}, nil, ProvenanceArena},
		{"schedule run", Workspace{ID: "w"}, []SessionSnapshot{{WorkspaceID: "w", Labels: run}, {WorkspaceID: "x"}}, ProvenanceSchedule},
		{"schedule ran in a user workspace", Workspace{ID: "w"}, []SessionSnapshot{{WorkspaceID: "w", Labels: run}, {WorkspaceID: "w"}}, ProvenanceUser},
		{"recorded creator beats schedule labels", Workspace{ID: "w", CreatedBy: ProvenanceUser}, []SessionSnapshot{{WorkspaceID: "w", Labels: run}}, ProvenanceUser},
	}
	for _, tc := range cases {
		if got := tc.ws.Provenance(tc.sessions); got != tc.want {
			t.Errorf("%s: %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestWorkspaceCreatorFor(t *testing.T) {
	cases := []struct {
		client   ClientType
		platform string
		want     WorkspaceProvenance
	}{
		{ClientDesktop, "darwin", ProvenanceUser},
		{ClientDesktop, "ios", ProvenanceOtherClient},
		{ClientDesktop, "js", ProvenanceOtherClient},
		{ClientCLI, "linux", ProvenanceCLI},
		{ClientMCP, "", ProvenanceMCPSession},
		{ClientMobile, "", ProvenanceOtherClient},
		{"", "", ProvenanceUser},
	}
	for _, tc := range cases {
		if got := WorkspaceCreatorFor(tc.client, tc.platform); got != tc.want {
			t.Errorf("%s/%s: %q, want %q", tc.client, tc.platform, got, tc.want)
		}
	}
}

func TestNormalizeWorkspaceComment(t *testing.T) {
	if got, err := NormalizeWorkspaceComment("  testing the fix \n"); err != nil || got != "testing the fix" {
		t.Fatalf("trim: %q %v", got, err)
	}
	long := make([]rune, MaxWorkspaceCommentRunes+1)
	for i := range long {
		long[i] = '界'
	}
	if _, err := NormalizeWorkspaceComment(string(long)); err == nil {
		t.Fatal("oversized comment accepted")
	}
}
