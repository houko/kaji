//go:build !js

package server

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/yldm-ai/kaji/packages/client"
	"github.com/yldm-ai/kaji/packages/protocol"
)

type gwRoundTripFunc func(*http.Request) (*http.Response, error)

func (fn gwRoundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) { return fn(req) }

func gwJSONResp(req *http.Request, status int, body string) *http.Response {
	return &http.Response{
		Request:    req,
		StatusCode: status,
		Header:     http.Header{"Content-Type": []string{"application/json"}},
		Body:       io.NopCloser(strings.NewReader(body)),
	}
}

func TestGoogleWorkRPCRoundTrip(t *testing.T) {
	home := t.TempDir()
	d, err := Start(Options{HomeDir: home, ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()

	var forceStatus int
	var draftVersion = "v1"
	var sentCount int

	d.googlework.httpClient = &http.Client{Transport: gwRoundTripFunc(func(req *http.Request) (*http.Response, error) {
		if req.URL.Host == "oauth2.googleapis.com" {
			_ = req.ParseForm()
			if req.Form.Get("grant_type") == "refresh_token" {
				return gwJSONResp(req, 200, `{"access_token":"refreshed","token_type":"Bearer","expires_in":3600}`), nil
			}
			return gwJSONResp(req, 200, `{"access_token":"tok1","token_type":"Bearer","refresh_token":"ref1","expires_in":3600,"scope":"openid https://www.googleapis.com/auth/userinfo.email https://www.googleapis.com/auth/drive.metadata.readonly https://www.googleapis.com/auth/drive.file https://www.googleapis.com/auth/gmail.metadata https://www.googleapis.com/auth/gmail.compose"}`), nil
		}
		if strings.Contains(req.URL.Path, "/userinfo") {
			return gwJSONResp(req, 200, `{"email":"ceo@example.org"}`), nil
		}
		if forceStatus != 0 {
			code := forceStatus
			return gwJSONResp(req, code, `{"error":{"code":`+strconv.Itoa(code)+`,"message":"forced"}}`), nil
		}
		switch {
		case req.Method == "GET" && strings.Contains(req.URL.Path, "/files"):
			return gwJSONResp(req, 200, `{"files":[{"name":"Roadmap","modifiedTime":"2026-12-01T12:00:00Z","webViewLink":"https://drive.google.com/file/d/1"}]}`), nil
		case req.Method == "POST" && strings.HasSuffix(req.URL.Path, "/files"):
			return gwJSONResp(req, 200, `{"webViewLink":"https://drive.google.com/drive/folders/abc"}`), nil
		case req.Method == "POST" && strings.HasSuffix(req.URL.Path, "/drafts"):
			return gwJSONResp(req, 200, `{"id":"draft-1","message":{"id":"v1"}}`), nil
		case req.Method == "GET" && strings.Contains(req.URL.Path, "/drafts/draft-1"):
			return gwJSONResp(req, 200, `{"id":"draft-1","message":{"id":"`+draftVersion+`"}}`), nil
		case req.Method == "POST" && strings.HasSuffix(req.URL.Path, "/drafts/send"):
			var payload struct{ Message struct{ Raw string } }
			_ = json.NewDecoder(req.Body).Decode(&payload)
			sentCount++
			return gwJSONResp(req, 200, `{"id":"sent-1"}`), nil
		default:
			return gwJSONResp(req, 404, `{"error":{"code":404,"message":"not found"}}`), nil
		}
	})}

	doneCh := make(chan protocol.GoogleWorkConnectDoneEvent, 4)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	cl := client.New(client.Options{URL: d.WSURL(), AuthToken: d.localCredential}, client.EventHandlers{
		OnGoogleWorkConnectDone: func(ev protocol.GoogleWorkConnectDoneEvent) {
			doneCh <- ev
		},
	})
	if err := cl.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	defer cl.Close()

	// 1. Initial status is disconnected.
	st, err := cl.GoogleWorkStatus(ctx)
	if err != nil || st.Connected || st.ClientID != "" {
		t.Fatalf("unexpected initial status: %+v err=%v", st, err)
	}

	// 2. Invalid client JSON returns structured GoogleWorkErrClient.
	_, err = cl.GoogleWorkImportClient(ctx, []byte(`{"web":{}}`))
	var ge *protocol.GoogleWorkError
	if !errors.As(err, &ge) || ge.Code != protocol.GoogleWorkErrClient {
		t.Fatalf("expected GoogleWorkErrClient, got %v", err)
	}

	// 3. Valid desktop client JSON imports and persists ClientID.
	imp, err := cl.GoogleWorkImportClient(ctx, []byte(`{"installed":{"client_id":"kaji.apps.googleusercontent.com","client_secret":"shh"}}`))
	if err != nil || imp.ClientID != "kaji.apps.googleusercontent.com" {
		t.Fatalf("import failed: %+v err=%v", imp, err)
	}

	// Internal secret must never be exposed by secret.list.
	listed, err := d.secrets.List(protocol.SecretScopeDaemon, "")
	if err != nil || len(listed) != 0 {
		t.Fatalf("internal googlework secret leaked into daemon secret.list: %+v err=%v", listed, err)
	}

	// 4. Start connect and cancel it via connect_cancel.
	startCancel, err := cl.GoogleWorkConnectStart(ctx, protocol.GoogleWorkAccess{Files: true})
	if err != nil || startCancel.FlowID == "" || startCancel.AuthURL == "" {
		t.Fatalf("connect_start failed: %+v err=%v", startCancel, err)
	}
	cresp, err := cl.GoogleWorkConnectCancel(ctx, startCancel.FlowID)
	if err != nil || !cresp.Canceled {
		t.Fatalf("connect_cancel failed: %+v err=%v", cresp, err)
	}
	select {
	case ev := <-doneCh:
		if ev.FlowID != startCancel.FlowID || ev.OK || ev.ErrorCode != protocol.GoogleWorkErrCanceled {
			t.Fatalf("unexpected cancel event: %+v", ev)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for cancel event")
	}

	// 5. Start connect and complete loopback OAuth callback.
	started, err := cl.GoogleWorkConnectStart(ctx, protocol.GoogleWorkAccess{Files: true, Mail: true})
	if err != nil || started.FlowID == "" || started.AuthURL == "" {
		t.Fatalf("connect_start failed: %+v err=%v", started, err)
	}
	u, err := url.Parse(started.AuthURL)
	if err != nil {
		t.Fatal(err)
	}
	q := u.Query()
	cbRes, err := http.Get(q.Get("redirect_uri") + "?code=unit-code&state=" + url.QueryEscape(q.Get("state")))
	if err != nil {
		t.Fatal(err)
	}
	cbRes.Body.Close()

	select {
	case ev := <-doneCh:
		if ev.FlowID != started.FlowID || !ev.OK || ev.Email != "ceo@example.org" || !ev.Access.Files || !ev.Access.Mail {
			t.Fatalf("unexpected connect_done event: %+v", ev)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for connect_done event")
	}

	// 6. Status now reflects connected account.
	st, err = cl.GoogleWorkStatus(ctx)
	if err != nil || !st.Connected || st.Email != "ceo@example.org" {
		t.Fatalf("unexpected connected status: %+v err=%v", st, err)
	}

	// 7. Recent + Create Drive item.
	rec, err := cl.GoogleWorkRecent(ctx, protocol.GoogleWorkDrive)
	if err != nil || len(rec.Items) != 1 || rec.Items[0].Title != "Roadmap" {
		t.Fatalf("recent drive failed: %+v err=%v", rec, err)
	}
	created, err := cl.GoogleWorkCreate(ctx, protocol.GoogleWorkCreateRequest{Product: protocol.GoogleWorkDrive, Title: "Q4"})
	if err != nil || !protocol.SafeGoogleLink(created.Item.URL) {
		t.Fatalf("create drive failed: %+v err=%v", created, err)
	}

	// 8. Gmail Draft -> Review -> Changed error -> Send.
	draftResp, err := cl.GoogleWorkMailDraft(ctx, protocol.GoogleWorkMailDraftRequest{
		To:      "team@example.org",
		Subject: "Weekly Update",
		Body:    "All green.",
	})
	if err != nil || draftResp.Draft.ID != "draft-1" {
		t.Fatalf("mail_draft failed: %+v err=%v", draftResp, err)
	}
	if rev, err := cl.GoogleWorkMailReview(ctx, draftResp.Draft); err != nil || !rev.OK {
		t.Fatalf("mail_review failed: %+v err=%v", rev, err)
	}
	draftVersion = "v2"
	_, err = cl.GoogleWorkMailSend(ctx, draftResp.Draft)
	if !errors.As(err, &ge) || ge.Code != protocol.GoogleWorkErrChanged || sentCount != 0 {
		t.Fatalf("expected GoogleWorkErrChanged, got %v sent=%d", err, sentCount)
	}
	draftVersion = "v1"
	if sent, err := cl.GoogleWorkMailSend(ctx, draftResp.Draft); err != nil || !sent.Sent || sentCount != 1 {
		t.Fatalf("mail_send failed: %+v err=%v sent=%d", sent, err, sentCount)
	}

	// 9. Structured 401 and 403 error mapping without googleapi on the client.
	forceStatus = http.StatusUnauthorized
	_, err = cl.GoogleWorkRecent(ctx, protocol.GoogleWorkDrive)
	if !errors.As(err, &ge) || ge.Code != protocol.GoogleWorkErrAuth {
		t.Fatalf("expected GoogleWorkErrAuth for 401, got %v", err)
	}
	forceStatus = http.StatusForbidden
	_, err = cl.GoogleWorkRecent(ctx, protocol.GoogleWorkDrive)
	if !errors.As(err, &ge) || ge.Code != protocol.GoogleWorkErrForbidden {
		t.Fatalf("expected GoogleWorkErrForbidden for 403, got %v", err)
	}
	forceStatus = 0

	// 10. Disconnect wipes credentials.
	if disc, err := cl.GoogleWorkDisconnect(ctx); err != nil || !disc.Disconnected {
		t.Fatalf("disconnect failed: %+v err=%v", disc, err)
	}
	st, err = cl.GoogleWorkStatus(ctx)
	if err != nil || st.Connected || st.Email != "" {
		t.Fatalf("expected disconnected after disconnect, got %+v err=%v", st, err)
	}
}

func TestGoogleWorkUpdateGate(t *testing.T) {
	home := t.TempDir()
	d, err := Start(Options{HomeDir: home, ListenAddr: "127.0.0.1:0"})
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	var pushed []protocol.DaemonBusy
	var pushCh = make(chan protocol.DaemonBusy, 16)
	cl := client.New(client.Options{URL: d.WSURL(), AuthToken: d.localCredential}, client.EventHandlers{
		OnEvent: func(sm protocol.SessionMessage) {
			if sm.Type == protocol.MsgDaemonBusyChanged {
				var b protocol.DaemonBusy
				if json.Unmarshal(sm.Data, &b) == nil {
					select {
					case pushCh <- b:
					default:
					}
				}
			}
		},
	})
	if err := cl.Connect(ctx); err != nil {
		t.Fatal(err)
	}
	defer cl.Close()

	feats := cl.ServerInfo().Features
	if !feats.GoogleWork || !feats.Kiln || !feats.DemoWorkspace {
		t.Fatalf("expected GoogleWork, Kiln, DemoWorkspace features true; got %+v", feats)
	}

	if _, err := cl.GoogleWorkImportClient(ctx, []byte(`{"installed":{"client_id":"kaji.apps.googleusercontent.com","client_secret":"shh"}}`)); err != nil {
		t.Fatal(err)
	}

	started, err := cl.GoogleWorkConnectStart(ctx, protocol.GoogleWorkAccess{Files: true})
	if err != nil || started.FlowID == "" {
		t.Fatalf("connect_start failed: %+v err=%v", started, err)
	}

	b, err := cl.DaemonBusy(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !b.Busy || b.OAuthFlows != 1 || len(b.Work) != 1 || b.Work[0].Kind != protocol.BusyWorkOAuth || b.Work[0].ID != started.FlowID {
		t.Fatalf("unexpected busy state during OAuth flow: %+v", b)
	}
	if len(b.Reasons) != 1 || b.Reasons[0] != "1 OAuth flow" {
		t.Fatalf("unexpected busy reasons: %v", b.Reasons)
	}

	// prepare_restart waits while the OAuth flow is active and refuses new connect_start requests.
	prepDone := make(chan protocol.DaemonPrepareRestartResponse, 1)
	go func() {
		res, perr := cl.PrepareRestart(ctx, time.Now().Add(15*time.Second))
		if perr != nil {
			t.Errorf("PrepareRestart: %v", perr)
		}
		prepDone <- res
	}()

	holdDeadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(holdDeadline) {
		b, err = cl.DaemonBusy(ctx)
		if err == nil && b.PreparingRestart {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if !b.PreparingRestart {
		t.Fatalf("expected PreparingRestart=true, got %+v", b)
	}

	if _, err := cl.GoogleWorkConnectStart(ctx, protocol.GoogleWorkAccess{Files: true}); err == nil || !strings.Contains(err.Error(), "preparing to restart") {
		t.Fatalf("expected restart hold error for new connect_start, got %v", err)
	}

	select {
	case res := <-prepDone:
		t.Fatalf("PrepareRestart answered while OAuth flow was active: %+v", res)
	case <-time.After(200 * time.Millisecond):
	}

	if cresp, err := cl.GoogleWorkConnectCancel(ctx, started.FlowID); err != nil || !cresp.Canceled {
		t.Fatalf("connect_cancel failed: %+v err=%v", cresp, err)
	}

	select {
	case res := <-prepDone:
		if !res.Ready || res.Busy.Busy || res.Busy.OAuthFlows != 0 || !res.Busy.PreparingRestart {
			t.Fatalf("PrepareRestart once OAuth flow canceled = %+v", res)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for PrepareRestart after OAuth flow canceled")
	}

	// Drain pushed events and verify we saw OAuthFlows=1.
	sawOAuthPush := false
	for {
		select {
		case p := <-pushCh:
			pushed = append(pushed, p)
			if p.OAuthFlows == 1 && p.Busy {
				sawOAuthPush = true
			}
		default:
			goto doneDrain
		}
	}
doneDrain:
	if !sawOAuthPush {
		t.Fatalf("expected daemon.busy.changed push with OAuthFlows=1, got %+v", pushed)
	}

	if _, err := cl.CancelPrepareRestart(ctx); err != nil {
		t.Fatal(err)
	}
}
