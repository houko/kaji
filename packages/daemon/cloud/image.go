//go:build !js

package cloud

import (
	"cmp"
	"context"
	_ "embed"
	"fmt"
	"slices"
	"strings"

	"github.com/yldm-ai/kaji/packages/daemon/worktree"
	"github.com/yldm-ai/kaji/packages/protocol"
)

// provisionScript installs the tools of an image layer. The image build in images/ runs the same file.
//
//go:embed images/provision.sh
var provisionScript string

// autoImage stands for the default image in the list of providers: the daemon chooses it by the project.
const autoImage = "auto"

// imageResolver is a provider that can start nodes from images of the user.
type imageResolver interface {
	// ResolveImage turns the name or ID of an image into the exact one that exists now, and checks that it fits the machine.
	ResolveImage(ctx context.Context, spec protocol.CloudNodeSpec, arch, image string) (string, error)
}

// builtImage is what the image build calls a layer: an image family at Google Cloud, the tag kaji-image at AWS.
func builtImage(layer string) string { return "kaji-" + layer + "-{arch}" }

// layers lists what a node can start from.
func (e catalogEntry) layers(c protocol.CloudProviderConfig) []string {
	out := slices.Clone(protocol.CloudImageLayers)
	for _, name := range c.Layers() {
		if !slices.Contains(out, name) {
			out = append(out, name)
		}
	}
	return append(out, protocol.CloudStockImage)
}

// layer chooses the image layer of a node: the user's choice, then the project's kaji.yaml, then the provider's configuration. Without any of them it goes by the language of the project where Kaji has images, and is plain Ubuntu elsewhere. why explains a choice that the user did not make.
func (e catalogEntry) layer(s protocol.CloudNodeSpec, c protocol.CloudProviderConfig, dir string) (layer, why string, err error) {
	if s.Image != "" {
		return s.Image, "", nil
	}
	asked, err := projectImage(dir)
	if err != nil {
		return "", "", err
	}
	if asked != "" {
		return asked, "chosen by the project's kaji.yaml", nil
	}
	if c.Image != "" {
		return c.Image, "", nil
	}
	if !e.images {
		return protocol.CloudStockImage, "", nil
	}
	if layer, file := detectLayer(dir); layer != "" {
		return layer, "chosen because the project has " + file, nil
	}
	return "base", "", nil
}

// projectImage is the layer that the kaji.yaml of a project names. A repository without a project here has no folder.
func projectImage(dir string) (string, error) {
	if dir == "" {
		return "", nil
	}
	project, err := worktree.LoadCloud(dir)
	return project.Image, err
}

// languageLayer is the layer that work for a project needs on a node that was made for another one, or "" when that is only the base or an image of the user's own.
func languageLayer(dir string) (string, error) {
	layer, err := projectImage(dir)
	if err != nil {
		return "", err
	}
	if layer == "" {
		layer, _ = detectLayer(dir)
	}
	if layer == "base" || !slices.Contains(protocol.CloudImageLayers, layer) {
		return "", nil
	}
	return layer, nil
}

// choice is the image of a node.
type choice struct {
	offer Offer
	// provision is the layer whose tools have to be installed on plain Ubuntu, "" when the image has them.
	provision string
	note      string
}

// image finds the image of a node's layer. One that the configuration names has to exist, since only the user knows what is in it. One of Kaji's own layers does not: the node then starts from plain Ubuntu and installs the same tools.
func (e catalogEntry) image(ctx context.Context, p Provider, c protocol.CloudProviderConfig, o Offer, dir string) (choice, error) {
	layer, why, err := e.layer(o.Spec, c, dir)
	if err != nil {
		return choice{}, err
	}
	o.Spec.Image = layer
	if layer == protocol.CloudStockImage {
		return choice{offer: o, note: why}, nil
	}
	ref := c.ImageFor(layer, o.Spec.Region)
	configured, known := ref != "", slices.Contains(protocol.CloudImageLayers, layer)
	if !configured && !known {
		return choice{}, fmt.Errorf("there is no image %q for %s in %s; choose one of %s, or add it to cloud.%s.images in config.yaml", layer, e.Name, o.Spec.Region, strings.Join(e.layers(c), ", "), e.ID)
	}
	r, ok := p.(imageResolver)
	if configured && !ok {
		return choice{}, fmt.Errorf("kaji cannot use images of your own at %s yet", e.Name)
	}
	missing := "Kaji has no images at " + e.Name
	if ok {
		image, err := r.ResolveImage(ctx, o.Spec, o.Arch, strings.ReplaceAll(cmp.Or(ref, builtImage(layer)), "{arch}", o.Arch))
		if err == nil {
			o.Image = image
			return choice{offer: o, note: why}, nil
		}
		if configured {
			return choice{}, fmt.Errorf("image %q: %w", layer, err)
		}
		missing = err.Error()
	}
	note := "starts from plain Ubuntu and installs the tools, which takes some minutes longer (" + missing + ")"
	if why != "" {
		note = why + "; " + note
	}
	return choice{offer: o, provision: layer, note: note}, nil
}

// provisionLayers are the layers that make up one image layer, in the order of their installation.
func provisionLayers(layer string) []string {
	if layer == "base" {
		return []string{"base"}
	}
	return []string{"base", layer}
}
