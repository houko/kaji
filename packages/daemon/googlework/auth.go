//go:build !js

package googlework

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"golang.org/x/oauth2"
	"golang.org/x/oauth2/endpoints"
	identity "google.golang.org/api/oauth2/v2"
	"google.golang.org/api/option"
)

var ErrClient = errors.New("invalid desktop client")
var ErrConsent = errors.New("authorization incomplete")
var ErrStorage = errors.New("secure store unavailable")

type Access struct{ Files, Mail, Events bool }

func (a Access) Scopes() []string {
	s := make([]string, 2, 7)
	s[0] = "openid"
	s[1] = "https://www.googleapis.com/auth/userinfo.email"
	if a.Files {
		s = append(s, "https://www.googleapis.com/auth/drive.metadata.readonly", "https://www.googleapis.com/auth/drive.file")
	}
	if a.Mail {
		s = append(s, "https://www.googleapis.com/auth/gmail.metadata", "https://www.googleapis.com/auth/gmail.compose")
	}
	if a.Events {
		s = append(s, "https://www.googleapis.com/auth/calendar.events.owned")
	}
	return s
}

type Client struct{ ID, Secret string }

var importReadBufPool = sync.Pool{
	New: func() any {
		b := make([]byte, 4096)
		return &b
	},
}

func Import(r io.Reader) (Client, error) {
	var doc struct {
		Installed struct {
			ID     string `json:"client_id"`
			Secret string `json:"client_secret"`
		} `json:"installed"`
	}
	bufPtr := importReadBufPool.Get().(*[]byte)
	buf := *bufPtr
	n, err := io.ReadFull(r, buf)
	var data []byte
	if err == io.EOF || err == io.ErrUnexpectedEOF {
		data = buf[:n]
	} else if err != nil {
		importReadBufPool.Put(bufPtr)
		return Client{}, ErrClient
	} else {
		rest, rerr := io.ReadAll(io.LimitReader(r, 65537-int64(n)))
		if rerr != nil || n+len(rest) > 65536 {
			importReadBufPool.Put(bufPtr)
			return Client{}, ErrClient
		}
		data = make([]byte, n+len(rest))
		copy(data, buf[:n])
		copy(data[n:], rest)
	}
	uerr := json.Unmarshal(data, &doc)
	importReadBufPool.Put(bufPtr)
	if uerr != nil {
		return Client{}, ErrClient
	}
	c := Client{doc.Installed.ID, doc.Installed.Secret}
	if !strings.HasSuffix(c.ID, ".apps.googleusercontent.com") || c.Secret == "" || strings.ContainsAny(c.ID, " \n\r\t") || strings.ContainsAny(c.Secret, " \n\r\t") {
		return Client{}, ErrClient
	}
	return c, nil
}

type Account struct {
	Client Client
	Access Access
	Email  string
	Token  oauth2.Token
}

const Key = "kaji.studio.google.workspace.v1"

// PendingClientKey persists an imported desktop OAuth client before consent completes (sealed in daemon's internal secret store).
const PendingClientKey = "kaji.studio.google.workspace.client.v1"

type Store interface {
	Get(string) (string, bool, error)
	Set(string, string) error
	Delete(string) error
}

func Load(s Store) (a Account, err error) {
	raw, ok, err := s.Get(Key)
	if err != nil {
		return Account{}, ErrStorage
	}
	if !ok {
		return Account{}, nil
	}
	if json.Unmarshal([]byte(raw), &a) != nil || a.Client.ID == "" || a.Token.RefreshToken == "" || a.Email == "" {
		return Account{}, ErrStorage
	}
	return a, nil
}

func (a Account) Save(s Store) error {
	raw, err := json.Marshal(a)
	if err != nil || s.Set(Key, string(raw)) != nil {
		return ErrStorage
	}
	return nil
}

func LoadClient(s Store) (c Client, err error) {
	raw, ok, err := s.Get(PendingClientKey)
	if err != nil {
		return Client{}, ErrStorage
	}
	if !ok {
		return Client{}, nil
	}
	if json.Unmarshal([]byte(raw), &c) != nil || c.ID == "" || c.Secret == "" {
		return Client{}, ErrStorage
	}
	return c, nil
}

func (c Client) Save(s Store) error {
	raw, err := json.Marshal(c)
	if err != nil || s.Set(PendingClientKey, string(raw)) != nil {
		return ErrStorage
	}
	return nil
}

func (c Client) config(access Access) oauth2.Config {
	endpoint := endpoints.Google
	endpoint.AuthURL = "https://accounts.google.com/o/oauth2/v2/auth"
	endpoint.AuthStyle = oauth2.AuthStyleInParams
	return oauth2.Config{ClientID: c.ID, ClientSecret: c.Secret, Endpoint: endpoint, Scopes: access.Scopes()}
}

func callback(host, state string, codes chan<- string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Content-Security-Policy", "default-src 'none'")
		w.Header().Set("Referrer-Policy", "no-referrer")
		q := r.URL.Query()
		if r.Method != "GET" || r.Host != host || r.URL.Path != "/callback" || subtle.ConstantTimeCompare([]byte(q.Get("state")), []byte(state)) != 1 {
			http.Error(w, "Invalid callback", 400)
			return
		}
		code := q.Get("code")
		if q.Get("error") != "" {
			code = ""
		}
		select {
		case codes <- code:
		default:
			http.Error(w, "Already handled", 409)
			return
		}
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		io.WriteString(w, "Return to Kaji to check the connection. You may close this tab.")
	}
}

// AuthFlow holds a live loopback OAuth callback listener started by StartConnect.
type AuthFlow struct {
	AuthURL string

	closeOnce sync.Once
	server    *http.Server
	cancel    context.CancelFunc
	wait      func(context.Context) (Account, error)
}

// Wait blocks until the browser completes the loopback callback, exchanges the code, and resolves the user email, or until ctx is canceled.
func (f *AuthFlow) Wait(ctx context.Context) (Account, error) {
	defer f.Close()
	return f.wait(ctx)
}

// Close cancels the flow and shuts down its loopback HTTP listener.
func (f *AuthFlow) Close() {
	f.closeOnce.Do(func() {
		if f.cancel != nil {
			f.cancel()
		}
		if f.server != nil {
			shutdown, cancel := context.WithTimeout(context.Background(), time.Second)
			defer cancel()
			if f.server.Shutdown(shutdown) != nil {
				_ = f.server.Close()
			}
		}
	})
}

// StartConnect binds a loopback OAuth listener and prepares the authorization URL so a remote/separate UI can open it in the user's browser while the daemon awaits the callback.
func (c Client) StartConnect(ctx context.Context, access Access) (*AuthFlow, error) {
	if c.ID == "" || access == (Access{}) {
		return nil, ErrClient
	}
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return nil, ErrConsent
	}
	host := listener.Addr().String()
	cfg := c.config(access)
	cfg.RedirectURL = "http://" + host + "/callback"
	state, verifier := rand.Text(), oauth2.GenerateVerifier()
	codes := make(chan string, 1)
	server := &http.Server{Handler: callback(host, state, codes), ReadHeaderTimeout: 4 * time.Second, WriteTimeout: 4 * time.Second, MaxHeaderBytes: 16384}
	failed := make(chan error, 1)
	go func() { failed <- server.Serve(listener) }()

	flowCtx, cancel := context.WithCancel(ctx)
	authURL := cfg.AuthCodeURL(state, oauth2.S256ChallengeOption(verifier), oauth2.AccessTypeOffline, oauth2.SetAuthURLParam("prompt", "select_account consent"))

	flow := &AuthFlow{
		AuthURL: authURL,
		server:  server,
		cancel:  cancel,
		wait: func(waitCtx context.Context) (Account, error) {
			var code string
			select {
			case <-flowCtx.Done():
				return Account{}, flowCtx.Err()
			case <-waitCtx.Done():
				return Account{}, waitCtx.Err()
			case <-failed:
				// Close stops the listener too, which is a cancel and not a failure.
				if err := flowCtx.Err(); err != nil {
					return Account{}, err
				}
				return Account{}, ErrConsent
			case code = <-codes:
			}
			if code == "" {
				return Account{}, ErrConsent
			}
			token, err := cfg.Exchange(waitCtx, code, oauth2.VerifierOption(verifier))
			if err != nil || token.RefreshToken == "" {
				return Account{}, ErrConsent
			}
			granted, _ := token.Extra("scope").(string)
			for _, scope := range cfg.Scopes[2:] {
				if !hasSpaceToken(granted, scope) {
					return Account{}, ErrConsent
				}
			}
			api, err := identity.NewService(waitCtx, option.WithHTTPClient(cfg.Client(waitCtx, token)))
			if err != nil {
				return Account{}, ErrConsent
			}
			info, err := api.Userinfo.Get().Context(waitCtx).Do()
			if err != nil || info.Email == "" {
				return Account{}, ErrConsent
			}
			return Account{c, access, info.Email, *token}, nil
		},
	}
	return flow, nil
}

func (c Client) Connect(ctx context.Context, access Access, open func(string)) (Account, error) {
	flow, err := c.StartConnect(ctx, access)
	if err != nil {
		return Account{}, err
	}
	defer flow.Close()
	if open != nil {
		open(flow.AuthURL)
	}
	return flow.Wait(ctx)
}

// Refresh only when a user action needs a service. Persist rotations before using a replacement token.
func (a *Account) HTTP(ctx context.Context, store Store) (*http.Client, error) {
	cfg := a.Client.config(a.Access)
	token, err := cfg.TokenSource(ctx, &a.Token).Token()
	if err != nil {
		return nil, ErrConsent
	}
	if token.AccessToken != a.Token.AccessToken || token.RefreshToken != a.Token.RefreshToken {
		a.Token = *token
		if err := a.Save(store); err != nil {
			return nil, err
		}
	}
	return oauth2.NewClient(ctx, oauth2.StaticTokenSource(token)), nil
}

func hasSpaceToken(list, token string) bool {
	for rest := list; rest != ""; {
		var part string
		part, rest, _ = strings.Cut(rest, " ")
		if part == token {
			return true
		}
	}
	return false
}
