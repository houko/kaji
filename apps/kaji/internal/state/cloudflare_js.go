//go:build js

package state

import "github.com/nsgo-dev/nsgo/core"

// CloudflareState has nothing in a browser, which Cloudflare's API does not answer: AppState.Cloudflare stays nil and nothing offers the page.
type CloudflareState struct{}

// CloudflareLogin is nil as well.
type CloudflareLogin struct{}

func (s *AppState) initCloudflare(*core.Scope)      {}
func (c *CloudflareState) Show()                    {}
func (c *CloudflareState) Close()                   {}
func (c *CloudflareState) Showing() bool            { return false }
func (c *CloudflareState) Shared() *CloudflareLogin { return nil }
