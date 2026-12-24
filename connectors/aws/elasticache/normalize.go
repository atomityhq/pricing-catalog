package elasticache

import (
	"encoding/json"
	"fmt"
	"maps"
	"math/big"
	"strings"

	"pricing-catalog/pkg/catalog"
)

func normalize(p product, t term, d rate, model, currency, version string) (catalog.PricingRecord, error) {
	a := p.Attributes
	dimension, err := meter(p, d.Unit, model)
	if err != nil {
		return catalog.PricingRecord{}, err
	}
	// RecordKey excludes Price and Attributes. Currency and rate identity must
	// therefore be dimensions even when the numeric amounts happen to match.
	dims := map[string]string{
		"cache_engine": a["cacheEngine"], "usage_type": a["usagetype"],
		"offer_term_code": t.OfferTermCode, "rate_code": d.RateCode, "currency": currency,
	}
	for _, k := range []string{"instanceType", "operation", "ssd", "year_number", "transferType", "locationType"} {
		if a[k] != "" {
			dims[k] = a[k]
		}
	}
	maps.Copy(dims, t.TermAttributes)
	attrs := maps.Clone(a)
	attrs["productFamily"] = p.ProductFamily
	attrs["description"] = d.Description
	attrs["version"] = version
	if len(d.AppliesTo) > 0 {
		codes, _ := json.Marshal(d.AppliesTo)
		attrs["appliesTo"] = string(codes)
	}
	r := catalog.PricingRecord{
		Provider: "aws", Product: "Amazon ElastiCache", ProviderProductID: service,
		SKU: p.SKU, ProviderSKUID: p.SKU, Region: a["regionCode"],
		PurchaseModel: model, BillingUnit: d.Unit, PricingDimension: dimension,
		Dimensions: dims, Attributes: attrs, EffectiveFrom: &t.EffectiveDate,
		Price:  catalog.Money{Amount: d.PricePerUnit[currency], Currency: currency},
		Source: catalog.Source{Type: "api", URL: sourceURL},
	}
	if d.BeginRange != "" || d.EndRange != "" {
		if d.EndRange == "" {
			return r, fmt.Errorf("missing endRange")
		}
		r.Tier = &catalog.Tier{StartQuantity: d.BeginRange, EndQuantity: d.EndRange}
		if d.EndRange == "Inf" {
			r.Tier.EndQuantity = ""
		}
	} else if d.Unit != "Quantity" {
		return r, fmt.Errorf("missing usage range")
	}
	if err := catalog.ValidateRecord(r); err != nil {
		return r, err
	}
	if r.Tier != nil && r.Tier.EndQuantity != "" {
		start, _ := new(big.Rat).SetString(r.Tier.StartQuantity)
		end, _ := new(big.Rat).SetString(r.Tier.EndQuantity)
		if start.Cmp(end) >= 0 {
			return r, fmt.Errorf("non-increasing usage range")
		}
	}
	return r, nil
}

func meter(p product, unit, model string) (string, error) {
	usage := p.Attributes["usagetype"]
	switch p.ProductFamily {
	case "Cache Instance":
		if p.Attributes["instanceType"] == "" {
			return "", fmt.Errorf("missing instanceType")
		}
		if unit == "Quantity" && model == "reserved" {
			return "upfront_fee", nil
		}
		if unit == "Hrs" {
			switch {
			case strings.Contains(usage, "ExtendedSupport"):
				return "extended_support", nil
			case strings.Contains(usage, "SyncDurability"):
				return "sync_durability", nil
			default:
				return "node_hours", nil
			}
		}
	case "ElastiCache Serverless":
		switch unit {
		case "GB-Hours":
			return "serverless_storage", nil
		case "ElastiCacheProcessingUnit":
			return "serverless_ecpu", nil
		case "GB-months":
			return "serverless_backup", nil
		}
	case "Storage Snapshot":
		if unit == "GB-Mo" {
			return "backup_storage", nil
		}
	case "Amazon ElastiCache Global Datastore":
		if unit == "GigaBytes" {
			return "global_datastore_transfer", nil
		}
	}
	return "", fmt.Errorf("unsupported product family %q and unit %q", p.ProductFamily, unit)
}
