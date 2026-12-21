//go:build !kajistudiofixture

package screens

import "github.com/yldm-ai/kaji/packages/protocol"

// StudioFixture reports whether this build fills the office with the screenshot fixture; release builds never do.
func StudioFixture() bool { return false }

// withStudioFixture returns the real assignments unchanged; the kajistudiofixture build adds fake ones (studio_fixture.go).
func withStudioFixture(items []protocol.BotItem) []protocol.BotItem { return items }

// withStudioFixtureBots returns the real staff unchanged; the kajistudiofixture build adds fake ones (studio_fixture.go).
func withStudioFixtureBots(bots []protocol.Bot) []protocol.Bot { return bots }
