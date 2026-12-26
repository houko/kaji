//go:build !js

package cloud

import (
	"context"
	"fmt"
	"math"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/yldm-ai/kaji/packages/protocol"
	"google.golang.org/api/cloudbilling/v1"
	"google.golang.org/api/compute/v1"
)

// gcpPriceTTL is how long the catalog is used again. It has tens of thousands of entries, and list prices rarely change.
const gcpPriceTTL = 24 * time.Hour

// gcpSharedCores is how many cores Google bills for the shared-core types of E2, which report two. Their memory is billed in full.
var gcpSharedCores = map[string]float64{"e2-micro": 0.25, "e2-small": 0.5, "e2-medium": 1}

// gcpFamily is a machine family in one region.
type gcpFamily struct{ family, region string }

// gcpRate is a price per hour; ambiguous when the catalog has several that differ.
type gcpRate struct {
	usd              float64
	known, ambiguous bool
}

func (r *gcpRate) add(usd float64) {
	r.ambiguous = r.ambiguous || (r.known && usd != r.usd)
	r.usd, r.known = usd, true
}

// gcpRates are the prices of one core and of one GiB of memory.
type gcpRates struct{ core, ram gcpRate }

// gcpPrices keeps the catalog, which is the same for every account.
type gcpPrices struct {
	mu    sync.Mutex
	read  time.Time
	rates map[gcpFamily]gcpRates
}

var gcpPriceCache gcpPrices

func (c *gcpPrices) get(ctx context.Context, billing *cloudbilling.APIService) (map[gcpFamily]gcpRates, error) {
	c.mu.Lock()
	rates, read := c.rates, c.read
	c.mu.Unlock()
	if rates != nil && time.Since(read) < gcpPriceTTL {
		return rates, nil
	}
	// Outside the lock, so that a slow answer holds up nobody whose request ends earlier.
	rates = map[gcpFamily]gcpRates{}
	err := billing.Services.Skus.List(gcpComputeService).CurrencyCode("USD").PageSize(5000).Pages(ctx, func(page *cloudbilling.ListSkusResponse) error {
		for _, k := range page.Skus {
			addGCPSKU(rates, k)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	c.mu.Lock()
	c.rates, c.read = rates, time.Now()
	c.mu.Unlock()
	return rates, nil
}

// addGCPSKU takes the on-demand price of a core or of memory out of a catalog entry and ignores every other entry.
func addGCPSKU(rates map[gcpFamily]gcpRates, k *cloudbilling.Sku) {
	family, _, _ := strings.Cut(k.Description, " ")
	isCore, unit, matched := matchGCPSKU(k.Description, family)
	if !matched || k.Category == nil || k.Category.UsageType != "OnDemand" || len(k.PricingInfo) == 0 {
		return
	}
	e := k.PricingInfo[len(k.PricingInfo)-1].PricingExpression
	if e == nil || e.UsageUnit != unit || len(e.TieredRates) == 0 || e.TieredRates[len(e.TieredRates)-1].UnitPrice == nil {
		return
	}
	p := e.TieredRates[len(e.TieredRates)-1].UnitPrice
	usd := float64(p.Units) + float64(p.Nanos)/1e9
	for _, region := range k.ServiceRegions {
		key := gcpFamily{family, region}
		r := rates[key]
		if isCore {
			r.core.add(usd)
		} else {
			r.ram.add(usd)
		}
		rates[key] = r
	}
}

// price adds up the catalog's prices for the cores and the memory of a machine type; the catalog has no price per machine type.
func (g gcpCloud) price(ctx context.Context, s protocol.CloudNodeSpec, t *compute.MachineType) protocol.CloudPrice {
	cores, shared := gcpSharedCores[s.InstanceType]
	family, ok := "E2", shared
	if !shared {
		cores = float64(t.GuestCpus)
		family, ok = parseGCPMachineFamily(s.InstanceType)
	}
	if !ok || (t.IsSharedCpu && !shared) {
		return unknownPrice("Google Cloud publishes no simple hourly price for "+s.InstanceType, nil)
	}
	rates, err := g.prices.get(ctx, g.billing)
	if gcpServiceDisabled(err) {
		return unknownPrice(fmt.Sprintf("the Google Cloud price catalog needs the Cloud Billing API; run `gcloud services enable cloudbilling.googleapis.com --project %s`", g.project), nil)
	}
	if err != nil {
		return unknownPrice("the Google Cloud price catalog could not be read", err)
	}
	r := rates[gcpFamily{family, s.Region}]
	for _, part := range []struct {
		name string
		rate gcpRate
	}{{"core", r.core}, {"memory", r.ram}} {
		if !part.rate.known {
			return unknownPrice(fmt.Sprintf("the Google Cloud price catalog has no on-demand %s price for %s machines in %s", part.name, family, s.Region), nil)
		}
		if part.rate.ambiguous {
			return unknownPrice(fmt.Sprintf("the Google Cloud price catalog has more than one on-demand %s price for %s machines in %s", part.name, family, s.Region), nil)
		}
	}
	// Rounded, because an approval has to repeat the amount.
	hourly := math.Round((r.core.usd*cores+r.ram.usd*float64(t.MemoryMb)/1024)*1e6) / 1e6
	return protocol.CloudPrice{Known: true, Hourly: hourly, Currency: "USD", Note: "on-demand cores and memory; disk, public address and traffic cost extra"}
}

// gcpServiceDisabled reports whether a request failed because the project has not enabled the API.
func gcpServiceDisabled(err error) bool {
	api := gcpError(err)
	return api != nil && api.Code == http.StatusForbidden && (strings.Contains(api.Body, "SERVICE_DISABLED"))
}
