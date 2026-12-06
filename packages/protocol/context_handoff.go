package protocol

const (
	// DefaultHandoffTokenBudget is the chat-history handoff budget when config.yaml sets none, as T3 Code's default context handoff cap.
	DefaultHandoffTokenBudget = 16_000
	MinHandoffTokenBudget     = 1_000
	MaxHandoffTokenBudget     = 64_000
)

// EffectiveHandoffTokenBudget returns HandoffTokenBudget clamped to [MinHandoffTokenBudget, MaxHandoffTokenBudget], or DefaultHandoffTokenBudget when unset.
func (c DaemonConfig) EffectiveHandoffTokenBudget() int {
	switch {
	case c.HandoffTokenBudget <= 0:
		return DefaultHandoffTokenBudget
	case c.HandoffTokenBudget < MinHandoffTokenBudget:
		return MinHandoffTokenBudget
	case c.HandoffTokenBudget > MaxHandoffTokenBudget:
		return MaxHandoffTokenBudget
	}
	return c.HandoffTokenBudget
}
