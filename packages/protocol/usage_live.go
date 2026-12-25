package protocol

// MsgUsageUpdateEvent pushes one provider's UsageSnapshot after a running session observed newer account usage (Claude rate_limit_event, Codex account/rateLimits/updated), so clients refresh without polling.
const MsgUsageUpdateEvent = "usage.update.event"
