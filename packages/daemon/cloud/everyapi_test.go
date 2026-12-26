//go:build !js

package cloud

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

// account is an EveryAPI account behind the commands of the everyapi CLI, with their output as version 3.48.2 prints it.
type account struct {
	names   []string // by ID, from 1; "" is revoked
	created []string
	calls   []string
}

func (a *account) run(_ context.Context, args ...string) (string, error) {
	a.calls = append(a.calls, strings.Join(args[:2], " "))
	switch strings.Join(args[:2], " ") {
	case "auth credential":
		return `{"version":1,"base_url":"https://gateway.example/v1","api_key":"sk-everyapi-account"}`, nil
	case "token list":
		out := fmt.Sprintf("You have %d tokens:\n", len(a.names))
		for i, name := range a.names {
			if name != "" {
				out += fmt.Sprintf("  [#%d] %s — Enabled, group=(auto)\n", i+1, name)
			}
		}
		return out + "Full keys: everyapi token key <id>\n", nil
	case "token create":
		a.created = args
		a.names = append(a.names, args[slices.Index(args, "--name")+1])
		return "Token created\n", nil
	case "token key":
		return "sk-everyapi-" + args[2] + "\n", nil
	case "token revoke":
		id, _ := strconv.Atoi(args[2])
		if args[3] != "-y" || a.names[id-1] == "" {
			return "", errors.New("not found")
		}
		a.names[id-1] = ""
		return "", nil
	}
	return "", errors.New("unexpected command")
}

func TestEveryAPITokens(t *testing.T) {
	// The second name begins with the one that is asked for.
	a := &account{names: []string{"laptop", "kaji-node-12"}}
	fake := &fakeCloud{t: t, handle: func(action string, r *http.Request, _ string) (int, string) {
		if action != "GET /api/status" || r.URL.Host != "gateway.example" || r.Header.Get("Authorization") != "" {
			t.Errorf("unexpected request %s at %s", action, r.URL.Host)
		}
		return 200, `{"data":{"quota_per_unit":500000}}`
	}}
	e := EveryAPI{Run: a.run, HTTP: &http.Client{Transport: fake}}
	token, err := e.Issue(t.Context(), "kaji-node-1", testAddress, 2.5)
	if err != nil || token != (Token{Key: "sk-everyapi-3", Gateway: "https://gateway.example"}) {
		t.Fatalf("token = %+v %v", token, err)
	}
	flag := func(name string) string { return a.created[slices.Index(a.created, name)+1] }
	expires, _ := strconv.ParseInt(flag("--expires"), 10, 64)
	if left := time.Until(time.Unix(expires, 0)); flag("--quota") != "1250000" || flag("--ip") != testAddress || left < tokenTTL-time.Hour || left > tokenTTL {
		t.Errorf("created with %v", a.created)
	}
	a.names = append(a.names, "kaji-node-1") // from a request whose answer was lost
	for range 2 {                            // nothing to revoke is no error
		if err := e.Revoke(t.Context(), "kaji-node-1"); err != nil {
			t.Fatal(err)
		}
	}
	if !slices.Equal(a.names, []string{"laptop", "kaji-node-12", "", ""}) {
		t.Fatalf("tokens = %v", a.names)
	}
	e.Run = func(context.Context, ...string) (string, error) { return "", errors.New("signed out") }
	if _, err := e.Issue(t.Context(), "kaji-node-1", testAddress, 1); err == nil {
		t.Error("a token without an account")
	}
	if err := e.Revoke(t.Context(), "kaji-node-1"); err == nil {
		t.Error("a list that cannot be read counts as revoked")
	}
}
