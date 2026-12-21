//go:build !js

package googlework

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"golang.org/x/oauth2"
)

type memStore map[string]string

func (m memStore) Get(k string) (string, bool, error) { v, ok := m[k]; return v, ok, nil }
func (m memStore) Set(k, v string) error              { m[k] = v; return nil }
func (m memStore) Delete(k string) error              { delete(m, k); return nil }

func TestDesktopImport(t *testing.T) {
	c, err := Import(strings.NewReader(`{"installed":{"client_id":"desktop.apps.googleusercontent.com","client_secret":"example","auth_uri":"https://example.invalid","token_uri":"https://example.invalid"}}`))
	if err != nil {
		t.Fatal(err)
	}
	config := c.config(Access{Files: true})
	if config.Endpoint.TokenURL != "https://oauth2.googleapis.com/token" || strings.Contains(strings.Join(config.Scopes, " "), "gmail") {
		t.Fatal("endpoints or scopes")
	}
	for _, bad := range []string{`{"web":{}}`, `{"installed":{"client_id":"bad","client_secret":"test"}}`, strings.Repeat(" ", 65537)} {
		if _, err := Import(strings.NewReader(bad)); !errors.Is(err, ErrClient) {
			t.Fatal("invalid credentials accepted")
		}
	}
}
func TestLoopbackDenial(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	c := Client{"desktop.apps.googleusercontent.com", "example"}
	_, err := c.Connect(ctx, Access{Events: true}, func(link string) {
		target, e := url.Parse(link)
		if e != nil {
			t.Fatal(e)
		}
		q := target.Query()
		if target.Host != "accounts.google.com" || q.Get("code_challenge_method") != "S256" || len(q.Get("code_challenge")) < 43 || len(q.Get("state")) < 24 || q.Get("access_type") != "offline" {
			t.Fatal("invalid PKCE flow")
		}
		local, e := url.Parse(q.Get("redirect_uri"))
		if e != nil || local.Hostname() != "127.0.0.1" {
			t.Fatal("external listener")
		}
		for _, state := range []string{"wrong", q.Get("state")} {
			req, e := http.NewRequestWithContext(ctx, "GET", local.String()+"?error=access_denied&state="+url.QueryEscape(state), nil)
			if e != nil {
				t.Fatal(e)
			}
			res, e := http.DefaultClient.Do(req)
			if e != nil {
				t.Fatal(e)
			}
			res.Body.Close()
			if (res.StatusCode == 200) != (state == q.Get("state")) {
				t.Fatal("callback accepted wrong state")
			}
		}
	})
	if !errors.Is(err, ErrConsent) {
		t.Fatal(err)
	}
}
func TestCallbackHost(t *testing.T) {
	out := make(chan string, 1)
	rec := httptest.NewRecorder()
	callback("127.0.0.1:8888", "s", out)(rec, httptest.NewRequest("GET", "http://example.org/callback?state=s&code=x", nil))
	if rec.Code == 200 || len(out) > 0 {
		t.Fatal("wrong host accepted")
	}
}
func TestURLAllowlist(t *testing.T) {
	for _, link := range []string{"javascript:alert(1)", "https://docs.google.com.evil.invalid", "https://meet.google.com@evil.invalid", "http://docs.google.com/"} {
		if SafeLink(link) {
			t.Fatal(link)
		}
	}
	if !SafeLink("https://meet.google.com/abc") {
		t.Fatal("meeting link blocked")
	}
}

func TestConsentRefreshAndForget(t *testing.T) {
	store := make(memStore)
	transport := trace(func(req *http.Request) string {
		if req.URL.Host == "oauth2.googleapis.com" {
			if err := req.ParseForm(); err != nil {
				t.Fatal(err)
			}
			if req.Form.Get("grant_type") == "refresh_token" {
				if req.Form.Get("refresh_token") != "local-test" {
					t.Fatal("wrong refresh")
				}
				return `{"access_token":"next","token_type":"Bearer","expires_in":3600}`
			}
			if req.Form.Get("code_verifier") == "" || req.Form.Get("code") != "unit" {
				t.Fatal("invalid exchange")
			}
			return `{"access_token":"short","token_type":"Bearer","refresh_token":"local-test","expires_in":3600,"scope":"https://www.googleapis.com/auth/calendar.events.owned"}`
		}
		if req.Header.Get("Authorization") != "Bearer short" {
			t.Fatal("missing authorization")
		}
		return `{"email":"team@example.org"}`
	})
	ctx := context.WithValue(t.Context(), oauth2.HTTPClient, &http.Client{Transport: transport})
	ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	client := Client{"desktop.apps.googleusercontent.com", "example"}
	a, err := client.Connect(ctx, Access{Events: true}, func(link string) {
		u, _ := url.Parse(link)
		q := u.Query()
		res, err := http.Get(q.Get("redirect_uri") + "?code=unit&state=" + url.QueryEscape(q.Get("state")))
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
	})
	if err != nil || a.Email != "team@example.org" {
		t.Fatal(err)
	}
	a.Token.Expiry = time.Now().Add(-time.Hour)
	if err := a.Save(store); err != nil {
		t.Fatal(err)
	}
	restored, err := Load(store)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := restored.HTTP(ctx, store); err != nil {
		t.Fatal(err)
	}
	latest, err := Load(store)
	if err != nil || latest.Token.AccessToken != "next" || latest.Token.RefreshToken != "local-test" {
		t.Fatal("refresh did not persist")
	}
	if err := store.Delete(Key); err != nil {
		t.Fatal(err)
	}
	if empty, err := Load(store); err != nil || empty.Email != "" {
		t.Fatal("connection survived removal")
	}
}
