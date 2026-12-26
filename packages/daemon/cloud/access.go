//go:build !js

package cloud

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/yldm-ai/kaji/packages/daemon/gitremote"
)

// Access gives a node keys of its own and takes them back. The accounts behind them stay on this computer: a node never sees more than its own keys, which end with it.
type Access interface {
	// EveryAPIReady reports why this computer cannot make EveryAPI keys.
	EveryAPIReady(ctx context.Context) error
	// EveryAPIKey makes a key called name and returns the credentials file of the everyapi CLI that holds it alone.
	EveryAPIKey(ctx context.Context, name string, expires time.Time) (credentials string, err error)
	// RevokeEveryAPIKey ends every key called name.
	RevokeEveryAPIKey(ctx context.Context, name string) error
	// AddDeployKey lets a public key read and write one GitHub repository, named owner/repo.
	AddDeployKey(ctx context.Context, repo, title, publicKey string) error
	// RemoveDeployKeys removes the keys called title from a repository.
	RemoveDeployKeys(ctx context.Context, repo, title string) error
}

// cliAccess uses the everyapi and gh CLIs of this computer, with the accounts they are signed in to.
type cliAccess struct {
	// run replaces the commands in tests.
	run func(ctx context.Context, name string, args ...string) (string, error)
	// credentials is the file the everyapi CLI is signed in with.
	credentials string
}

// NewAccess returns the Access of the CLIs on this computer. credentials is the file the everyapi CLI is signed in with.
func NewAccess(credentials string) Access {
	return cliAccess{run: runCLI, credentials: credentials}
}

func runCLI(ctx context.Context, name string, args ...string) (string, error) {
	if name == "everyapi" {
		name = cmp.Or(os.Getenv("EVERYAPI_CLI_PATH"), name)
	}
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	out, err := exec.CommandContext(ctx, name, args...).Output()
	if exit, ok := errors.AsType[*exec.ExitError](err); ok {
		if text := strings.TrimSpace(string(exit.Stderr)); text != "" {
			err = errors.New(text)
		}
	}
	return string(out), err
}

func (a cliAccess) everyapi(ctx context.Context, args ...string) (string, error) {
	out, err := a.run(ctx, "everyapi", args...)
	if err != nil {
		// Not the arguments' output, which can hold a key.
		return "", fmt.Errorf("everyapi %s: %w", strings.Join(args[:min(2, len(args))], " "), err)
	}
	return out, nil
}

func (a cliAccess) EveryAPIReady(ctx context.Context) error {
	if _, err := a.everyapi(ctx, "token", "list"); err != nil {
		return fmt.Errorf("nodes get EveryAPI keys from this computer's account, which cannot be used (%w); sign in with `everyapi auth login`", err)
	}
	return nil
}

// everyAPITokenLine is a line of `everyapi token list`: [#812] NAME — enabled, group=auto.
var everyAPITokenLine = regexp.MustCompile(`^\s*\[#(\d+)\] (.*) — [^—]*$`)

func (a cliAccess) everyAPITokens(ctx context.Context, name string) (ids []int, err error) {
	out, err := a.everyapi(ctx, "token", "list")
	if err != nil {
		return nil, err
	}
	for line := range strings.Lines(out) {
		if m := everyAPITokenLine.FindStringSubmatch(strings.TrimRight(line, "\r\n")); m != nil && m[2] == name {
			id, _ := strconv.Atoi(m[1])
			ids = append(ids, id)
		}
	}
	return ids, nil
}

func (a cliAccess) EveryAPIKey(ctx context.Context, name string, expires time.Time) (string, error) {
	// An earlier try may have made a key that never arrived.
	if err := a.RevokeEveryAPIKey(ctx, name); err != nil {
		return "", err
	}
	if _, err := a.everyapi(ctx, "token", "create", "--name", name, "--unlimited", "--expires", strconv.FormatInt(expires.Unix(), 10)); err != nil {
		return "", err
	}
	ids, err := a.everyAPITokens(ctx, name)
	if err != nil {
		return "", err
	}
	if len(ids) == 0 {
		return "", fmt.Errorf("the new EveryAPI key %s is not in `everyapi token list`; revoke it in the EveryAPI console", name)
	}
	out, err := a.everyapi(ctx, "token", "key", strconv.Itoa(slices.Max(ids)))
	if err != nil {
		return "", err
	}
	key := ""
	for word := range strings.FieldsSeq(out) {
		if strings.HasPrefix(word, "sk-") {
			key = word
		}
	}
	if key == "" {
		return "", errors.New("everyapi token key printed no key")
	}
	var local struct {
		APIBase string `json:"api_base"`
	}
	if b, err := os.ReadFile(a.credentials); err == nil {
		_ = json.Unmarshal(b, &local)
	}
	b, err := json.Marshal(map[string]string{"api_base": cmp.Or(local.APIBase, "https://api.everyapi.ai"), "relay_key": key})
	return string(b), err
}

func (a cliAccess) RevokeEveryAPIKey(ctx context.Context, name string) error {
	ids, err := a.everyAPITokens(ctx, name)
	for _, id := range ids {
		_, revokeErr := a.everyapi(ctx, "token", "revoke", strconv.Itoa(id), "-y")
		err = errors.Join(err, revokeErr)
	}
	return err
}

func (a cliAccess) gh(ctx context.Context, args ...string) (string, error) {
	out, err := a.run(ctx, "gh", append([]string{"api"}, args...)...)
	if errors.Is(err, exec.ErrNotFound) {
		return "", errors.New("the gh CLI is not installed on this computer")
	}
	return out, err
}

func (a cliAccess) AddDeployKey(ctx context.Context, repo, title, publicKey string) error {
	_, err := a.gh(ctx, "repos/"+repo+"/keys", "-f", "title="+title, "-f", "key="+publicKey, "-F", "read_only=false")
	return err
}

func (a cliAccess) RemoveDeployKeys(ctx context.Context, repo, title string) error {
	out, err := a.gh(ctx, "--paginate", "repos/"+repo+"/keys", "--jq", ".[] | [.id, .title] | @tsv")
	if err != nil {
		if strings.Contains(err.Error(), "HTTP 404") {
			return nil // the repository is gone, and its keys with it
		}
		return err
	}
	for line := range strings.Lines(out) {
		if id, name, _ := strings.Cut(strings.TrimRight(line, "\r\n"), "\t"); name == title {
			if _, e := a.gh(ctx, "-X", "DELETE", "repos/"+repo+"/keys/"+id); e != nil && !strings.Contains(e.Error(), "HTTP 404") {
				err = errors.Join(err, e)
			}
		}
	}
	return err
}

var gitHubName = regexp.MustCompile(`^[A-Za-z0-9._-]+$`)

// gitHubRepo returns the owner/repo of a GitHub address, which may also be written that short, or "" for any other.
func gitHubRepo(address string) string {
	owner, repo := "", ""
	if r, ok := gitremote.Parse(address); ok && !r.Local() {
		if !gitremote.Same(address, "https://github.com/"+r.Owner()+"/"+r.Repo()) {
			return ""
		}
		owner, repo = r.Owner(), r.Repo()
	} else {
		owner, repo, _ = strings.Cut(strings.TrimSuffix(strings.Trim(address, "/"), ".git"), "/")
	}
	if !gitHubName.MatchString(owner) || !gitHubName.MatchString(repo) {
		return ""
	}
	return strings.ToLower(owner + "/" + repo)
}
