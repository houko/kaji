//go:build !js

package chat

import (
	"testing"
	"time"

	"github.com/yldm-ai/kaji/apps/kaji/internal/uitest/fixture"
)

// FavoriteModels covers the models a user marks: the star in the model browser puts one above all others there, in the composer's model menu and on Home, and choosing it takes the provider along.
func FavoriteModels(t *testing.T) {
	// Keep the host's own provider settings out of the test, and give it a provider with two models.
	t.Setenv("HOME", t.TempDir())
	t.Setenv("KAJI_PROVIDER_CATALOG_REFRESH", "manual")
	fixture.InstallFakeCodex(t)
	app, _, _ := fixture.StartApprovalsTestApp(t, fixture.FocusingViews())
	fixture.NewSessionDraft(app)
	app.WaitFor("text:Start a conversation", 5*time.Second)

	app.Key("mod+shift+m")
	app.WaitFor("id:composer-model", 3*time.Second)
	app.Press("id:composer-model")
	app.WaitFor("id:composer-model-browser", 3*time.Second)
	app.Press("id:composer-model-browser")
	app.WaitFor("id:model-browser-search", 3*time.Second)
	if app.Exists("text:/^Favorites$/") {
		t.Fatal("there are favorites before any model is marked")
	}
	// The list is long, so the models are looked for.
	for _, m := range []string{"gpt-6-luna", "kaji-fast"} {
		app.Clear("id:model-browser-search")
		app.Type("id:model-browser-search", m)
		// A profile of the same agent offers the model too, after the agent itself.
		app.WaitFor("id:model-opt-star-"+m+" >> nth=0", 3*time.Second)
		app.Press("id:model-opt-star-" + m + " >> nth=0")
		app.WaitFor("id:model-favorite-"+m, 3*time.Second)
	}
	app.Clear("id:model-browser-search")
	app.WaitFor("id:model-favorite-gpt-6-luna", 3*time.Second)
	app.Settle()
	app.Screenshot("favorite-models/after-browser")
	// The star of the favorite takes the mark away again.
	app.Press("id:model-favorite-star-kaji-fast")
	app.WaitForGone("id:model-favorite-kaji-fast", 3*time.Second)
	app.Press("id:model-browser-close")
	app.WaitForGone("id:model-browser-search", 3*time.Second)

	app.Key("mod+shift+m")
	app.WaitFor("id:composer-model", 3*time.Second)
	app.Press("id:composer-model")
	app.WaitFor("id:composer-favorite-gpt-6-luna", 3*time.Second)
	app.Settle()
	app.Screenshot("favorite-models/after-menu")
	app.Press("id:composer-favorite-gpt-6-luna")
	app.WaitFor("id:composer-config-face >> text:/^Codex · GPT-6-Luna/", 3*time.Second)

	app.Press("id:nav-home")
	app.WaitFor("id:home-config", 5*time.Second)
	app.Press("id:home-config")
	app.Press("id:home-provider-demo")
	app.WaitFor("id:home-config-face >> text:/Kaji Demo Agent/", 3*time.Second)
	app.Press("id:home-config")
	app.WaitFor("id:home-model", 3*time.Second)
	app.Press("id:home-model")
	app.WaitFor("id:home-favorite-gpt-6-luna", 3*time.Second)
	app.Press("id:home-favorite-gpt-6-luna")
	app.WaitFor("id:home-config-face >> text:/GPT-6-Luna/", 3*time.Second)
}
