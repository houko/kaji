//go:build (darwin && !ios) || windows || (linux && !android)

package googlework

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

type trace func(*http.Request) string

func (fn trace) RoundTrip(req *http.Request) (*http.Response, error) {
	return &http.Response{Request: req, StatusCode: 200, Header: http.Header{"Content-Type": []string{"application/json"}}, Body: io.NopCloser(strings.NewReader(fn(req)))}, nil
}
func TestGoogleProducts(t *testing.T) {
	ctx := t.Context()
	s := Service{Access: Access{Files: true, Events: true}, Client: &http.Client{Transport: trace(func(r *http.Request) string {
		if r.Method == "GET" {
			if strings.Contains(r.URL.Path, "events") {
				return `{"items":[{"summary":"Team","hangoutLink":"https://meet.google.com/a","htmlLink":"https://calendar.google.com/a"}]}`
			}
			return `{"files":[{"name":"Brief","modifiedTime":"2026-12-01T12:00:00Z","webViewLink":"https://drive.google.com/a"}]}`
		}
		if r.Method != "POST" {
			t.Fatal(r.Method)
		}
		switch {
		case strings.HasSuffix(r.URL.Path, "/files"):
			return `{"webViewLink":"https://drive.google.com/a"}`
		case strings.HasSuffix(r.URL.Path, "/documents"):
			return `{"documentId":"d"}`
		case strings.HasSuffix(r.URL.Path, "/spreadsheets"):
			return `{"spreadsheetUrl":"https://docs.google.com/spreadsheets/d/s"}`
		case strings.HasSuffix(r.URL.Path, "/presentations"):
			return `{"presentationId":"p"}`
		case strings.HasSuffix(r.URL.Path, "/events"):
			raw, _ := io.ReadAll(r.Body)
			if r.URL.Query().Get("sendUpdates") != "none" || strings.Contains(string(raw), "attendees") || strings.Contains(string(raw), "hangoutsMeet") != strings.Contains(string(raw), "Meet") {
				t.Fatal("incorrect meeting parameters")
			}
			return `{"htmlLink":"https://calendar.google.com/a","hangoutLink":"https://meet.google.com/a"}`
		default:
			t.Fatal(r.URL.Path)
			return ""
		}
	})}}
	for _, p := range []Product{Drive, Docs, Sheets, Slides, Calendar, Meet} {
		items, err := s.Recent(ctx, p)
		if err != nil || len(items) != 1 || !SafeLink(items[0].URL) {
			t.Fatal(p, err, items)
		}
		item, err := s.Create(ctx, p, string(p), time.Now().Add(time.Hour), time.Hour)
		if err != nil || !SafeLink(item.URL) {
			t.Fatal(p, err, item)
		}
	}
	if _, err := s.Recent(ctx, Gmail); !errors.Is(err, ErrConsent) {
		t.Fatal("mail without permission")
	}
}
func TestGmailConfirmation(t *testing.T) {
	ctx := t.Context()
	version := "first"
	sends := 0
	var original string
	s := Service{Email: "author@example.org", Access: Access{Mail: true}, Client: &http.Client{Transport: trace(func(r *http.Request) string {
		if r.Method == "GET" {
			switch {
			case strings.HasSuffix(r.URL.Path, "/messages"):
				return `{"messages":[{"id":"in"}]}`
			case strings.HasSuffix(r.URL.Path, "/messages/in"):
				if r.URL.Query().Get("format") != "metadata" {
					t.Fatal("unexpected mail body request")
				}
				return `{"threadId":"t","payload":{"headers":[{"name":"Subject","value":"Project"}]}}`
			default:
				return `{"id":"d","message":{"id":"` + version + `"}}`
			}
		}
		var payload struct{ Message struct{ Raw string } }
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
			t.Fatal(err)
		}
		if strings.HasSuffix(r.URL.Path, "/drafts/send") {
			sends++
			if payload.Message.Raw != original {
				t.Fatal("unreviewed content")
			}
			return `{"id":"sent"}`
		}
		if !strings.HasSuffix(r.URL.Path, "/drafts") {
			t.Fatal(r.URL.Path)
		}
		original = payload.Message.Raw
		return `{"id":"d","message":{"id":"first"}}`
	})}}
	items, err := s.Recent(ctx, Gmail)
	if err != nil || len(items) != 1 || items[0].Title != "Project" {
		t.Fatal(err)
	}
	draft, err := s.Draft(ctx, Draft{To: "team@example.org", Subject: "开发进展", Body: "已检查"})
	if err != nil {
		t.Fatal(err)
	}
	raw, err := base64.RawURLEncoding.DecodeString(original)
	if err != nil || !strings.Contains(string(raw), "To: <team@example.org>") {
		t.Fatal("invalid outgoing MIME")
	}
	if err := s.Review(ctx, draft); err != nil || sends != 0 {
		t.Fatal("premature send")
	}
	version = "edited"
	if err := s.SendConfirmed(ctx, draft); !errors.Is(err, ErrChanged) || sends != 0 {
		t.Fatal("sent after external edit")
	}
	version = "first"
	if err := s.SendConfirmed(ctx, draft); err != nil || sends != 1 {
		t.Fatal("confirmed send failed", err)
	}
	draft.Subject = "x\r\nBcc: other@example.org"
	if _, err := draft.encode(); !errors.Is(err, ErrInput) {
		t.Fatal("invalid header accepted")
	}
}
