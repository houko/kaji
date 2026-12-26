//go:build !js

package cloud

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

// Tokens issues the EveryAPI tokens of nodes. Each node has one of its own, found by its name, which stops working when the node is destroyed. The account that they belong to never leaves this computer.
type Tokens interface {
	// Issue creates a token called name, which works only from address and spends at most quotaUSD.
	Issue(ctx context.Context, name, address string, quotaUSD float64) (Token, error)
	// Revoke deletes the tokens called name; it succeeds when there is none.
	Revoke(ctx context.Context, name string) error
}

// Token is what a node needs to use EveryAPI.
type Token struct {
	Key string
	// Gateway is the address of the account's gateway.
	Gateway string
}

// tokenTTL ends the token of a node that was never destroyed, for example because its daemon is gone.
const tokenTTL = 90 * day

// EveryAPI issues tokens with the everyapi CLI of this computer, under the account that is signed in there.
type EveryAPI struct {
	// Run and HTTP replace the CLI and the network (tests).
	Run  func(ctx context.Context, args ...string) (string, error)
	HTTP *http.Client
}

// NewEveryAPI uses the installed CLI.
func NewEveryAPI() EveryAPI {
	return EveryAPI{Run: runEveryAPI, HTTP: &http.Client{Timeout: callTimeout}}
}

func runEveryAPI(ctx context.Context, args ...string) (string, error) {
	cmd := exec.CommandContext(ctx, "everyapi", args...)
	// The list of tokens is text for people, in the language of the account.
	cmd.Env = append(os.Environ(), "EVERYAPI_LANG=en")
	cmd.WaitDelay = time.Second
	var out, problem bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &problem
	err := cmd.Run()
	switch {
	case errors.Is(err, exec.ErrNotFound):
		return "", errors.New("the everyapi CLI is not installed on the daemon's computer")
	case ctx.Err() != nil:
		return "", ctx.Err()
	case err != nil:
		// Not the standard output, which can hold a key.
		return "", fmt.Errorf("everyapi %s: %w: %s", args[0], err, strings.TrimSpace(problem.String()))
	}
	return out.String(), nil
}

// find returns the IDs of the tokens called name. A line of the list is "  [#42] name — Enabled, group=(auto)".
func (e EveryAPI) find(ctx context.Context, name string) ([]string, error) {
	out, err := e.Run(ctx, "token", "list")
	if err != nil {
		return nil, err
	}
	var ids []string
	for line := range strings.Lines(out) {
		id, rest, ok := strings.Cut(strings.TrimPrefix(strings.TrimSpace(line), "[#"), "] ")
		if !ok || !strings.HasPrefix(rest, name+" — ") {
			continue
		}
		if _, err := strconv.Atoi(id); err == nil {
			ids = append(ids, id)
		}
	}
	return ids, nil
}

// Credential returns the address of the account's API, with its /v1, and the key that the account's requests use.
func (e EveryAPI) Credential(ctx context.Context) (baseURL, key string, err error) {
	out, err := e.Run(ctx, "auth", "credential")
	if err != nil {
		return "", "", err
	}
	var account struct {
		BaseURL string `json:"base_url"`
		APIKey  string `json:"api_key"`
	}
	// The parser's error could quote the account's key.
	if json.Unmarshal([]byte(out), &account) != nil || account.BaseURL == "" {
		return "", "", errors.New("the everyapi CLI does not name its gateway")
	}
	return account.BaseURL, account.APIKey, nil
}

// gateway returns the address of the account's gateway and how many units of quota it counts for one USD.
func (e EveryAPI) gateway(ctx context.Context) (address string, perUSD float64, err error) {
	base, _, err := e.Credential(ctx)
	if err != nil {
		return "", 0, err
	}
	address = strings.TrimSuffix(base, "/v1")
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, address+"/api/status", nil)
	if err != nil {
		return "", 0, err
	}
	resp, err := e.HTTP.Do(req)
	if err != nil {
		return "", 0, err
	}
	defer resp.Body.Close()
	var status struct {
		Data struct {
			QuotaPerUnit float64 `json:"quota_per_unit"`
		} `json:"data"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&status); err != nil || status.Data.QuotaPerUnit <= 0 {
		return "", 0, fmt.Errorf("%s does not say what its quota is worth (%s)", address, resp.Status)
	}
	return address, status.Data.QuotaPerUnit, nil
}

func (e EveryAPI) Issue(ctx context.Context, name, address string, quotaUSD float64) (Token, error) {
	gateway, perUSD, err := e.gateway(ctx)
	if err != nil {
		return Token{}, err
	}
	// Limited in every way there is: agents run whatever a repository tells them on a machine with an open SSH port.
	if _, err := e.Run(ctx, "token", "create", "--name", name, "--quota", strconv.FormatInt(max(int64(quotaUSD*perUSD), 1), 10),
		"--expires", strconv.FormatInt(time.Now().Add(tokenTTL).Unix(), 10), "--ip", address); err != nil {
		return Token{}, err
	}
	// The CLI does not tell the ID of a new token.
	ids, err := e.find(ctx, name)
	if err != nil {
		return Token{}, err
	}
	if len(ids) != 1 {
		return Token{}, fmt.Errorf("everyapi lists %d tokens called %s after creating one", len(ids), name)
	}
	key, err := e.Run(ctx, "token", "key", ids[0])
	if err != nil {
		return Token{}, err
	}
	key = strings.TrimSpace(key)
	if !strings.HasPrefix(key, "sk-") || strings.ContainsAny(key, " \t\r\n") {
		return Token{}, fmt.Errorf("everyapi printed no key for the token %s", name)
	}
	return Token{Key: key, Gateway: gateway}, nil
}

func (e EveryAPI) Revoke(ctx context.Context, name string) error {
	ids, err := e.find(ctx, name)
	for _, id := range ids {
		_, failed := e.Run(ctx, "token", "revoke", id, "-y")
		err = errors.Join(err, failed)
	}
	return err
}

// tokenScript writes the node's token where the everyapi CLI reads it and starts each agent once through the gateway, which refuses a key that does not work. The file has no access to the account, only the key.
func tokenScript(t Token) (string, error) {
	b, err := json.Marshal(map[string]string{"api_base": t.Gateway, "relay_key": t.Key})
	if err != nil {
		return "", err
	}
	return `umask 077
mkdir -p "$HOME/.config/everyapi" || exit 1
base64 -d >"$HOME/.config/everyapi/credentials.json" <<'KAJI_TOKEN' || exit 1
` + wrap(base64.StdEncoding.EncodeToString(b)) + `KAJI_TOKEN
failed=0
for agent in claude codex antigravity; do
  if ! problem=$(timeout 60 everyapi use "$agent" -- --version 2>&1 </dev/null); then
    echo "$agent: $problem"
    failed=1
  fi
done
exit "$failed"
`, nil
}
