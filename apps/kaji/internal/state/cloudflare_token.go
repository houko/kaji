//go:build !js

package state

import (
	"context"
	"encoding/json"
	"errors"
	"net/url"

	"github.com/nsgo-dev/nsgo-cloudflare/session"
)

// What is in this file is the console's rather than Kaji's. The library's console.SignIn replaces it once that is merged: https://github.com/nsgo-dev/nsgo-cloudflare/pull/28

type cloudflarePermission struct {
	Key  string `json:"key"`
	Type string `json:"type"`
}

// cloudflarePermissions are what the console's services use, as Flaredeck asks for them. Cloudflare's form leaves out a key it does not know: https://developers.cloudflare.com/fundamentals/api/how-to/account-owned-token-template/
var cloudflarePermissions = []cloudflarePermission{
	{"account_settings", "read"}, {"account_analytics", "read"}, {"workers_scripts", "edit"}, {"workers_routes", "edit"}, {"workers_kv_storage", "edit"}, {"workers_r2", "edit"}, {"d1", "edit"}, {"queues", "edit"}, {"page", "edit"},
	{"zone", "edit"}, {"zone_settings", "edit"}, {"analytics", "read"}, {"dns", "edit"}, {"cache", "purge"}, {"ssl_and_certificates", "read"}, {"firewall_services", "edit"}, {"page_rules", "edit"},
	{"access", "edit"}, {"access_acct", "edit"}, {"access_audit_log", "read"}, {"account_api_tokens", "read"},
	{"ai", "edit"}, {"aig", "edit"}, {"argotunnel", "edit"}, {"challenge_widgets", "edit"}, {"vectorize", "edit"}, {"query_cache", "edit"}, {"access_service_token", "edit"}, {"email_routing_address", "edit"},
	{"zone_waf", "edit"}, {"dynamic_redirect", "edit"}, {"zone_transform_rules", "edit"}, {"managed_headers", "edit"}, {"cache_settings", "edit"}, {"config_settings", "edit"}, {"origin", "edit"}, {"response_compression", "edit"}, {"email_routing_rule", "edit"},
}

// CloudflareTokenURL opens Cloudflare's token form with the name and the permissions filled in.
func CloudflareTokenURL() string {
	keys, err := json.Marshal(cloudflarePermissions)
	if err != nil {
		panic(err)
	}
	q := url.Values{"permissionGroupKeys": {string(keys)}, "accountId": {"*"}, "zoneId": {"all"}, "name": {"Kaji"}}
	return "https://dash.cloudflare.com/profile/api-tokens?" + q.Encode()
}

// ErrCloudflareNoAccount is a token that Cloudflare takes and that leads nowhere.
var ErrCloudflareNoAccount = errors.New("the token reaches no account")

// Try asks Cloudflare what token reaches, before SignedIn keeps it. It waits for the answer, so it does not run on the engine's goroutine.
func (l *CloudflareLogin) Try(ctx context.Context, token string) (*session.Session, session.Credentials, error) {
	c := session.Credentials{Token: token}.Trimmed()
	ses := session.New(c, l.config)
	accounts, err := ses.Accounts(ctx)
	if err == nil && len(accounts) == 0 {
		err = ErrCloudflareNoAccount
	}
	return ses, c, err
}
