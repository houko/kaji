//go:build !js

package server

import (
	"context"

	"github.com/yldm-ai/kaji/packages/daemon/metadata"
	"github.com/yldm-ai/kaji/packages/daemon/session/autoreview"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// wireAutoReview gives the auto permission mode its model reviewer: one-shot structured generations through the metadata generation path, on the models config auto_review selects (falling back to metadata_generation's selection, then the small-model defaults and the session's own model). Config and provider reloads apply to the next review.
func (d *Daemon) wireAutoReview() {
	d.sessions.SetAutoReviewer(func(ctx context.Context, req autoreview.ModelRequest) (autoreview.ModelVerdict, error) {
		cfg := d.cfgMgr.Config()
		selection := cfg.MetadataGeneration
		if len(cfg.AutoReview.Providers) > 0 {
			selection = protocol.MetadataGenerationConfig{Providers: cfg.AutoReview.Providers}
		}
		var current *metadata.Candidate
		if req.Provider != "" {
			current = &metadata.Candidate{Provider: req.Provider, Model: req.Model}
		}
		src := d.providers
		candidates := metadata.ResolveCandidates(src.Snapshots(ctx), selection, current)
		return metadata.GenerateWithFallback(ctx, src, req.Cwd, req.Prompt, autoreview.Schema, autoreview.ValidateVerdict, candidates, autoreview.ReviewTimeout)
	})
}
