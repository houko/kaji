//go:build !js

// Package mcpdirectory searches the official registry of MCP servers and turns its entries into servers Kaji can add. Everything the registry says is from strangers: an entry gets a way to add it only when its command or address is complete, pinned to a version, and free of anything that would name a secret of the user.
package mcpdirectory

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// OfficialURL is the registry of the Model Context Protocol project.
const OfficialURL = "https://registry.modelcontextprotocol.io"

const (
	searchTimeout = 15 * time.Second
	pageSize      = 30
	// maxAnswerBytes is far above a page of real entries, which have about 1 KB each.
	maxAnswerBytes = 4 << 20
)

// Client asks one registry. The zero value asks the official one.
type Client struct {
	// URL and Timeout replace OfficialURL and the 15 seconds an answer may take (tests).
	URL     string
	Timeout time.Duration
}

// The part of the registry's API that Kaji reads, version 0.1: https://github.com/modelcontextprotocol/registry/tree/main/docs/reference. Its own Go types are in the module of the whole registry service, whose requirements would raise the versions of modules the daemon shares.
type page struct {
	Servers []struct {
		Server entry `json:"server"`
		Meta   struct {
			Official struct {
				Status string `json:"status"`
			} `json:"io.modelcontextprotocol.registry/official"`
		} `json:"_meta"`
	} `json:"servers"`
	Metadata struct {
		NextCursor string `json:"nextCursor"`
	} `json:"metadata"`
}

type entry struct {
	Name        string `json:"name"`
	Title       string `json:"title"`
	Description string `json:"description"`
	Version     string `json:"version"`
	WebsiteURL  string `json:"websiteUrl"`
	Repository  struct {
		URL string `json:"url"`
	} `json:"repository"`
	Remotes  []remote      `json:"remotes"`
	Packages []packageInfo `json:"packages"`
}

type remote struct {
	Type      string           `json:"type"`
	URL       string           `json:"url"`
	Headers   []namedInput     `json:"headers"`
	Variables map[string]input `json:"variables"`
}

type packageInfo struct {
	RegistryType    string `json:"registryType"`
	RegistryBaseURL string `json:"registryBaseUrl"`
	Identifier      string `json:"identifier"`
	Version         string `json:"version"`
	Transport       struct {
		Type string `json:"type"`
	} `json:"transport"`
	RuntimeArguments     []argument   `json:"runtimeArguments"`
	PackageArguments     []argument   `json:"packageArguments"`
	EnvironmentVariables []namedInput `json:"environmentVariables"`
}

type input struct {
	Description string           `json:"description"`
	Value       string           `json:"value"`
	Default     string           `json:"default"`
	Placeholder string           `json:"placeholder"`
	Format      string           `json:"format"`
	Choices     []string         `json:"choices"`
	IsRequired  bool             `json:"isRequired"`
	IsSecret    bool             `json:"isSecret"`
	Variables   map[string]input `json:"variables"`
}

type namedInput struct {
	Name string `json:"name"`
	input
}

type argument struct {
	Type      string `json:"type"`
	ValueHint string `json:"valueHint"`
	namedInput
}

// Search returns a page of the servers whose name contains query.
func (c *Client) Search(ctx context.Context, query, cursor string) (protocol.McpDirectorySearchResponse, error) {
	out := protocol.McpDirectorySearchResponse{Entries: []protocol.McpDirectoryEntry{}}
	query = strings.TrimSpace(query)
	if n := utf8.RuneCountInString(query); n < protocol.MinMcpDirectoryQuery || n > protocol.MaxMcpDirectoryQuery {
		return out, fmt.Errorf("search the directory with %d to %d characters", protocol.MinMcpDirectoryQuery, protocol.MaxMcpDirectoryQuery)
	}
	base, timeout := c.URL, c.Timeout
	if base == "" {
		base = OfficialURL
	}
	if timeout == 0 {
		timeout = searchTimeout
	}
	q := url.Values{"search": {query}, "limit": {strconv.Itoa(pageSize)}, "version": {"latest"}}
	if cursor != "" {
		q.Set("cursor", cursor)
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/v0.1/servers?"+q.Encode(), nil)
	if err != nil {
		return out, err
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "mcp-client")
	// The search text goes to the registry only, not where it might point to.
	client := http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Do(req)
	if err != nil {
		return out, unreachable(ctx, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return out, fmt.Errorf("the MCP directory answered %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxAnswerBytes+1))
	if err != nil {
		return out, unreachable(ctx, err)
	}
	if len(body) > maxAnswerBytes {
		return out, errors.New("the MCP directory sent more than a page of servers")
	}
	var p page
	if err := json.Unmarshal(body, &p); err != nil {
		return out, errors.New("the MCP directory sent something else than a page of servers")
	}
	for _, s := range p.Servers[:min(len(p.Servers), pageSize)] {
		status := s.Meta.Official.Status
		if status == "deleted" || !entryName.MatchString(s.Server.Name) {
			continue
		}
		e := entryOf(s.Server)
		e.Deprecated = status == "deprecated"
		out.Entries = append(out.Entries, e)
	}
	if next := p.Metadata.NextCursor; next != cursor && len(next) <= 1024 {
		out.NextCursor = next
	}
	return out, nil
}

func unreachable(ctx context.Context, err error) error {
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return errors.New("the MCP directory did not answer in time")
	}
	return fmt.Errorf("reach the MCP directory: %w", err)
}

func entryOf(s entry) protocol.McpDirectoryEntry {
	e := protocol.McpDirectoryEntry{Name: s.Name, Title: clean(s.Title, 100), Description: clean(s.Description, 300), Version: clean(s.Version, 64)}
	if e.Website = webAddress(s.Repository.URL); e.Website == "" {
		e.Website = webAddress(s.WebsiteURL)
	}
	add := func(o protocol.McpDirectoryOption, ok bool) {
		if ok && len(e.Options) < maxOptions {
			e.Options = append(e.Options, o)
		}
	}
	for _, kind := range []string{"streamable-http", "sse"} {
		for _, r := range s.Remotes {
			if r.Type == kind {
				add(remoteOption(r))
			}
		}
	}
	for _, p := range s.Packages {
		add(packageOption(p))
	}
	return e
}

// clean makes text of the registry fit to show: one line of characters that all show, of at most n.
func clean(s string, n int) string {
	s = strings.Map(func(r rune) rune {
		switch {
		case unicode.IsSpace(r):
			return ' '
		case !unicode.IsPrint(r):
			return -1
		}
		return r
	}, s)
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > n {
		return strings.TrimSpace(string(r[:n])) + "…"
	}
	return s
}

// webAddress is s if it is an https address without credentials that a browser can be sent to.
func webAddress(s string) string {
	u, err := url.Parse(s)
	if err != nil || len(s) > 300 || u.Scheme != "https" || u.Host == "" || u.User != nil || !plainASCII(u.Host) {
		return ""
	}
	return u.String()
}

func plainASCII(s string) bool {
	return strings.IndexFunc(s, func(r rune) bool { return r <= ' ' || r > '~' }) < 0
}
