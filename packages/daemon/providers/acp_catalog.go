//go:build !js

package providers

import "github.com/yldm-ai/kaji/packages/protocol"

// acpCatalog mirrors Paseo's in-app ACP provider catalog (packages/app/src/data/acp-provider-catalog.ts) with pinned launch commands. Entries with Plugin enable Kaji's bundled provider plugin instead of adding an `extends: acp` profile.
var acpCatalog = []protocol.ACPCatalogEntry{
	{ID: "agoragentic-acp", Title: "Agoragentic", Description: "Agent marketplace with 174+ AI capabilities. Browse, invoke, and pay for agent services settled in USDC on Base L2.", Version: "1.3.6", InstallLink: "https://agoragentic.com", Command: []string{"npx", "-y", "agoragentic-mcp@1.3.6", "--acp"}},
	{ID: "amp-acp", Title: "Amp", Description: "ACP wrapper for Amp - the frontier coding agent", Version: "0.7.0", InstallLink: "https://github.com/tao12345666333/amp-acp", Command: []string{"amp-acp"}},
	{ID: "auggie", Title: "Auggie CLI", Description: "Augment Code's powerful software agent, backed by industry-leading context engine", Version: "0.36.0", InstallLink: "https://www.augmentcode.com/", Command: []string{"npx", "-y", "@augmentcode/auggie@0.36.0", "--acp"}, Env: map[string]string{"AUGMENT_DISABLE_AUTO_UPDATE": "1"}},
	{ID: "autohand", Title: "Autohand Code", Description: "Autohand Code - AI coding agent powered by Autohand AI", Version: "0.2.1", InstallLink: "https://www.autohand.ai/cli/", Command: []string{"npx", "-y", "@autohandai/autohand-acp@0.2.1"}},
	{ID: "cline", Title: "Cline", Description: "Autonomous coding agent CLI - capable of creating/editing files, running commands, using the browser, and more", Version: "3.0.73", InstallLink: "https://cline.bot/cli", Command: []string{"npx", "-y", "cline@3.0.73", "--acp"}},
	{ID: "codebuddy-code", Title: "Codebuddy Code", Description: "Tencent Cloud's official intelligent coding tool", Version: "manual", InstallLink: "https://www.codebuddy.cn/cli/", Command: []string{"codebuddy", "--acp"}},
	{ID: "codewhale", Title: "CodeWhale", Description: "Terminal coding agent for DeepSeek V4 and open models", Version: "0.8.55", InstallLink: "https://codewhale.net/", Command: []string{"codewhale", "serve", "--acp"}},
	{ID: "cortex-code", Title: "Cortex Code", Description: "Snowflake's Cortex Code coding agent", Version: "1.0.73", InstallLink: "https://docs.snowflake.com/en/user-guide/cortex-code/cortex-code-cli", Command: []string{"cortex", "acp", "serve"}},
	{ID: "corust-agent", Title: "Corust Agent", Description: "Co-building with a seasoned Rust partner.", Version: "0.5.1", InstallLink: "https://github.com/Corust-ai/corust-agent-release/releases", Command: []string{"corust-agent-acp"}},
	{ID: "crow-cli", Title: "crow-cli", Description: "Minimal ACP Native Coding Agent", Version: "0.1.23", InstallLink: "https://crow-ai.dev/", Command: []string{"crow-cli", "acp"}},
	{ID: "cursor", Title: "Cursor", Description: "Cursor's coding agent", Version: "2026.03.30", InstallLink: "https://docs.cursor.com/en/cli/overview", Command: []string{"cursor-agent", "acp"}},
	{ID: "deepagents", Title: "DeepAgents", Description: "Batteries-included AI coding and general purpose agent powered by LangChain.", Version: "0.1.36", InstallLink: "https://docs.langchain.com/oss/javascript/deepagents/overview", Command: []string{"npx", "-y", "deepagents-acp@0.1.36"}},
	{ID: "devin", Title: "Devin CLI", Description: "Cognition's Devin for Terminal via Agent Client Protocol", Version: "manual", InstallLink: "https://cli.devin.ai/docs", Command: []string{"devin", "acp"}},
	{ID: "dimcode", Title: "DimCode", Description: "A coding agent that puts leading models at your command.", Version: "0.5.21", InstallLink: "https://dimcode.dev/docs/acp.html", Command: []string{"npx", "-y", "dimcode@0.5.21", "acp"}},
	{ID: "dirac", Title: "Dirac", Description: "Reduces API costs by more than 50%, produces better and faster work. Uses Hash anchored parallel edits, AST manipulation and a whole lot of neat optimizations. Fully Open Source.", Version: "0.5.23", InstallLink: "https://dirac.run", Command: []string{"npx", "-y", "dirac-cli@0.5.23", "--acp"}},
	{ID: "factory-droid", Title: "Factory Droid", Description: "Factory Droid - AI coding agent powered by Factory AI", Version: "1.20.0", InstallLink: "https://factory.ai/product/cli", Command: []string{"npx", "-y", "droid@1.20.0", "exec", "--output-format", "acp-daemon"}, Env: map[string]string{"DROID_DISABLE_AUTO_UPDATE": "true", "FACTORY_DROID_AUTO_UPDATE_ENABLED": "false"}, Options: map[string]any{"supportsMcpServers": false}},
	{ID: "fast-agent", Title: "fast-agent", Description: "Code and build agents with comprehensive multi-provider support", Version: "0.10.47", InstallLink: "https://fast-agent.ai/acp/", Command: []string{"uvx", "--from", "fast-agent-acp==0.10.47", "fast-agent-acp", "-x"}},
	{ID: "fx", Title: "fx", Description: "Vercel Labs' tiny, open, native coding agent", Version: "manual", InstallLink: "https://fx.sh/docs/getting-started/installation", Command: []string{"fx", "acp"}, Plugin: "fx-provider"},
	{ID: "gemini", Title: "Gemini CLI", Description: "Google's official CLI for Gemini", Version: "0.65.0", InstallLink: "https://geminicli.com", Command: []string{"npx", "-y", "@google/gemini-cli@0.65.0", "--acp"}},
	{ID: "gjc", Title: "Gajae Code", Description: "Runs on the Claude/Codex/Gemini subscription you already pay for. Plan-before-mutation workflows, evidence-gated execution, and approval prompts for shell and destructive edits.", Version: "manual", InstallLink: "https://gajae-code.com", Command: []string{"gjc", "acp"}, Env: map[string]string{"GJC_ACP_PERMISSION_MODE": "prompt"}},
	{ID: "glm-acp-agent", Title: "GLM Agent", Description: "ACP agent powered by Zhipu AI's GLM Coding Plan models (glm-5.3, glm-5.3-flash, glm-5-turbo, glm-4.7). Supports streaming, tool calls, mid-session model switching, image input via Z.AI Coding Plan Vision MCP, and session load/fork/resume with on-disk persistence.", Version: "1.15.0", InstallLink: "https://github.com/stefandevo/glm-acp-agent", Command: []string{"npx", "-y", "glm-acp-agent@1.15.0"}},
	{ID: "goose", Title: "goose", Description: "A local, extensible, open source AI agent that automates engineering tasks", Version: "1.33.1", InstallLink: "https://block.github.io/goose/", Command: []string{"goose", "acp"}, Plugin: "goose-provider"},
	{ID: "grok", Title: "Grok", Description: "xAI's Grok Build agentic coding CLI with plan mode and parallel subagents. Requires a SuperGrok or X Premium+ subscription.", Version: "0.2.11", InstallLink: "https://docs.x.ai/build/overview", Command: []string{"grok", "agent", "stdio"}},
	{ID: "hermes", Title: "Hermes", Description: "Nous Research self-improving AI agent", Version: "manual", InstallLink: "https://hermes-agent.nousresearch.com/docs/user-guide/features/acp", Command: []string{"hermes", "acp"}, Plugin: "hermes-provider"},
	{ID: "hoplite", Title: "Hoplite", Description: "Cloud coding agent through the local hoplite acp bridge", Version: "manual", InstallLink: "https://hoplite.sh/docs/cli#install", Command: []string{"hoplite", "acp"}, Plugin: "hoplite-provider"},
	{ID: "junie", Title: "Junie", Description: "AI Coding Agent by JetBrains", Version: "1468.30.0", InstallLink: "https://junie.jetbrains.com/docs/junie-cli-acp.html", Command: []string{"junie", "--acp", "true"}},
	{ID: "kilo", Title: "Kilo", Description: "The open source coding agent", Version: "7.2.40", InstallLink: "https://kilo.ai/docs/code-with-ai/platforms/cli", Command: []string{"kilo", "acp"}},
	{ID: "kiro", Title: "Kiro CLI", Description: "Amazon's AI coding agent with native ACP support", Version: "manual", InstallLink: "https://kiro.dev/docs/cli/acp/", Command: []string{"kiro-cli", "acp"}},
	{ID: "kimi", Title: "Kimi Code CLI", Description: "Moonshot AI's open-source terminal coding agent", Version: "0.11.0", InstallLink: "https://github.com/MoonshotAI/kimi-code", Command: []string{"kimi", "acp"}},
	{ID: "minimax-code", Title: "MiniMax Code", Description: "MiniMax's coding agent for the terminal", Version: "0.6.13", InstallLink: "https://agent.minimax.io", Command: []string{"npx", "-y", "-p", "@minimax-ai/code@0.6.13", "mcode", "acp"}},
	{ID: "minion-code", Title: "Minion Code", Description: "An enhanced AI code assistant built on the Minion framework with rich development tools", Version: "0.1.45", InstallLink: "https://github.com/femto/minion-code", Command: []string{"uvx", "--from", "minion-code==0.1.45", "minion-code", "acp"}},
	{ID: "mistral-vibe", Title: "Mistral Vibe", Description: "Mistral's open-source coding assistant", Version: "2.9.3", InstallLink: "https://github.com/mistralai/mistral-vibe", Command: []string{"vibe-acp"}},
	{ID: "nova", Title: "Nova", Description: "Nova by Compass AI - a fully-fledged software engineer at your command", Version: "1.1.59", InstallLink: "https://www.compassap.ai/portfolio/nova.html", Command: []string{"npx", "-y", "@compass-ai/nova@1.1.59", "acp"}},
	{ID: protocol.NSGoBotProviderID, Title: "NSGo Bot", Description: "Chat with your own NSGo Bot, which works on a computer of its own", Extends: protocol.NSGoBotProviderID},
	{ID: "poolside", Title: "Poolside", Description: "Poolside's coding agent", Version: "1.0.0", InstallLink: "https://docs.poolside.ai/cli/pool", Command: []string{"pool", "acp"}},
	{ID: "qoder", Title: "Qoder CLI", Description: "AI coding assistant with agentic capabilities", Version: "1.1.78", InstallLink: "https://qoder.com", Command: []string{"npx", "-y", "@qoder-ai/qodercli@1.1.78", "--acp"}},
	{ID: "qwen-code", Title: "Qwen Code", Description: "Alibaba's Qwen coding assistant", Version: "0.26.0", InstallLink: "https://qwenlm.github.io/qwen-code-docs/en/users/overview", Command: []string{"npx", "-y", "@qwen-code/qwen-code@0.26.0", "--acp", "--experimental-skills"}},
	{ID: "sigit", Title: "siGit Code", Description: "Local-first coding agent. Runs entirely on your machine with optional on-device LLM inference via Onde.", Version: "1.0.3", InstallLink: "https://github.com/getsigit/sigit", Command: []string{"sigit"}},
	{ID: "stakpak", Title: "Stakpak", Description: "Open-source DevOps agent in Rust with enterprise-grade security", Version: "0.3.80", InstallLink: "https://stakpak.dev/", Command: []string{"stakpak", "acp"}},
	{ID: "traecli", Title: "TRAE CLI", Description: "ByteDance's official TRAE coding agent with native ACP support", Version: "manual", InstallLink: "https://docs.trae.cn/cli_get-started-with-trae-cli", Command: []string{"traecli", "acp", "serve"}},
	{ID: "vtcode", Title: "VT Code", Description: "An open-source coding agent with LLM-native code understanding and robust shell safety. Supports multiple LLM providers with automatic failover and efficient context management.", Version: "0.96.14", InstallLink: "https://github.com/vinhnx/VTCode/blob/main/docs/guides/zed-acp.md", Command: []string{"vtcode", "acp"}, Env: map[string]string{"VT_ACP_ENABLED": "1", "VT_ACP_ZED_ENABLED": "1"}},
}

var acpCatalogByID = func() map[string]int {
	m := make(map[string]int, len(acpCatalog))
	for i, e := range acpCatalog {
		m[e.ID] = i
	}
	return m
}()

// ACPCatalog returns the ACP provider presets.
func ACPCatalog() []protocol.ACPCatalogEntry {
	out := make([]protocol.ACPCatalogEntry, len(acpCatalog))
	for i, e := range acpCatalog {
		if len(e.Command) > 0 {
			e.Command = e.Command[:len(e.Command):len(e.Command)]
		}
		out[i] = e
	}
	return out
}

// FindACPCatalogEntry returns the preset with the given id.
func FindACPCatalogEntry(id string) (protocol.ACPCatalogEntry, bool) {
	idx, ok := acpCatalogByID[id]
	if !ok {
		return protocol.ACPCatalogEntry{}, false
	}
	e := acpCatalog[idx]
	if len(e.Command) > 0 {
		e.Command = e.Command[:len(e.Command):len(e.Command)]
	}
	return e, true
}
