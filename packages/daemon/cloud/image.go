//go:build !js

package cloud

import (
	"cmp"
	"context"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/yldm-ai/kaji/packages/protocol"
)

// imageResolver is a provider that can start nodes from images of the user.
type imageResolver interface {
	// ResolveImage turns a configured image into the exact one that exists now, and checks that it fits the machine.
	ResolveImage(ctx context.Context, spec protocol.CloudNodeSpec, arch, image string) (string, error)
}

// image chooses the image layer of an offer. A layer that is configured but missing is an error: a node without its tools would only fail later.
func (e catalogEntry) image(ctx context.Context, p Provider, c protocol.CloudProviderConfig, o Offer) (Offer, error) {
	o.Spec.Image = cmp.Or(o.Spec.Image, c.Image, protocol.CloudStockImage)
	if o.Spec.Image == protocol.CloudStockImage {
		return o, nil
	}
	ref := c.Images[o.Spec.Image]
	if ref == "" {
		names := append(slices.Sorted(maps.Keys(c.Images)), protocol.CloudStockImage)
		return o, fmt.Errorf("there is no image %q for %s; choose one of %s, or add it to cloud.%s.images in config.yaml", o.Spec.Image, e.Name, strings.Join(names, ", "), e.ID)
	}
	r, ok := p.(imageResolver)
	if !ok {
		return o, fmt.Errorf("kaji cannot use images of your own at %s yet", e.Name)
	}
	var err error
	if o.Image, err = r.ResolveImage(ctx, o.Spec, o.Arch, strings.ReplaceAll(ref, "{arch}", o.Arch)); err != nil {
		return o, fmt.Errorf("image %q: %w", o.Spec.Image, err)
	}
	return o, nil
}
