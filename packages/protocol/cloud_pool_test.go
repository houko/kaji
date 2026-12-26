package protocol

import (
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
)

func readCloudPool(t *testing.T, doc string) CloudPoolConfig {
	t.Helper()
	var c CloudPoolConfig
	if err := yaml.Unmarshal([]byte(doc), &c); err != nil {
		t.Fatal(err)
	}
	return c
}

func TestCloudPoolRefusesWhatItCannotUse(t *testing.T) {
	for doc, want := range map[string]string{
		"github: token":  "deploy_key or off",
		"projects: ['']": "projects",
	} {
		if err := readCloudPool(t, doc).Validate(); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v, want %q", doc, err, want)
		}
	}
}

// TestCloudPoolEmptyListIsAChoice: an empty list has to survive the way through the file, or it would turn back into the default.
func TestCloudPoolEmptyListIsAChoice(t *testing.T) {
	c := readCloudPool(t, "providers: []\n")
	b, err := yaml.Marshal(c)
	if err != nil {
		t.Fatal(err)
	}
	p, err := readCloudPool(t, string(b)).Resolve()
	if err != nil {
		t.Fatal(err)
	}
	if len(p.Providers) != 0 {
		t.Fatalf("pool = %+v", p)
	}
}
