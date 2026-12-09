package screens

import "testing"

func TestStripBotInternalContext(t *testing.T) {
	cases := []struct{ name, in, want string }{
		{"plain", "hi", "hi"},
		{"legacy system prompt in the first turn", "[Kaji Bot Context: PR (@pr-review) | id=bot-1 | permission=ask]\n\n## Bot Soul (SOUL.md)\n# PR\n\n## Enforced Bot Guardrails\n- Use bot_ask_owner.\n\n## Request\nhi\n", "hi"},
		{"primary bot roster", "[Primary Bot Live Directory]\nBots:\n- A\n[/Primary Bot Live Directory]\n\nform a group", "form a group"},
		{"request heading typed by the owner", "## Request\nkeep this", "## Request\nkeep this"},
	}
	for _, c := range cases {
		if got := stripBotInternalContext(c.in); got != c.want {
			t.Errorf("%s: got %q, want %q", c.name, got, c.want)
		}
	}
}
