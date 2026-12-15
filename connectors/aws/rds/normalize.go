package rds

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"time"

	"pricing-catalog/pkg/catalog"
)

var productDimensions = []struct{ source, canonical string }{
	{"databaseEngine", "database_engine"},
	{"engineCode", "engine_code"},
	{"databaseEdition", "database_edition"},
	{"licenseModel", "license_model"},
	{"unbundledLicensing", "unbundled_licensing"},
	{"windowslicensemultiplier", "windows_license_multiplier"},
	{"deploymentOption", "deployment_option"},
	{"deploymentModel", "deployment_model"},
	{"instanceType", "instance_type"},
	{"instanceFamily", "instance_family"},
	{"vcpu", "vcpu"},
	{"memory", "memory"},
	{"normalizationSizeFactor", "normalization_size_factor"},
	{"volumeType", "volume_type"},
	{"volumeName", "volume_name"},
	{"minVolumeSize", "min_volume_size"},
	{"maxVolumeSize", "max_volume_size"},
	{"storage", "storage"},
	{"storageMedia", "storage_media"},
	{"operation", "operation"},
	{"group", "group"},
	{"engineMajorVersion", "engine_major_version"},
	{"extendedSupportPricingYear", "extended_support_pricing_year"},
	{"limitlesspreview", "limitless_preview"},
	{"acu", "acu"},
}

func normalize(ctx context.Context, data offer, expectedRegion string) ([]catalog.PricingRecord, error) {
	var records []catalog.PricingRecord
	for _, category := range slices.Sorted(maps.Keys(data.Terms)) {
		bySKU := data.Terms[category]
		if len(bySKU) == 0 {
			continue
		}
		var purchaseModel string
		switch category {
		case "OnDemand":
			purchaseModel = "on_demand"
		case "Reserved":
			purchaseModel = "reserved"
		default:
			return nil, fmt.Errorf("unsupported RDS term category %q", category)
		}
		for _, sku := range slices.Sorted(maps.Keys(bySKU)) {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			p, ok := data.Products[sku]
			if !ok || sku == "" || p.SKU != sku {
				return nil, fmt.Errorf("%s terms for SKU %q have no matching product", category, sku)
			}
			region := p.Attributes["regionCode"]
			usage := p.Attributes["usagetype"]
			if region == "" && p.Attributes["location"] == "Any" && usage == "Global-Data-API-Usage" {
				// AWS repeats these conditional, cross-region allowances in regional offers.
				continue
			}
			if !validRegion(region) || (expectedRegion != "" && region != expectedRegion) {
				return nil, fmt.Errorf("SKU %s has unexpected region %q (offer region %q)", sku, region, expectedRegion)
			}
			if usage == "" {
				return nil, fmt.Errorf("SKU %s has no usage type", sku)
			}
			terms := bySKU[sku]
			if len(terms) == 0 {
				return nil, fmt.Errorf("%s SKU %s has an empty term group", category, sku)
			}
			for _, key := range slices.Sorted(maps.Keys(terms)) {
				mapped, err := normalizeTerm(data.Version, region, purchaseModel, p, key, terms[key])
				if err != nil {
					return nil, fmt.Errorf("%s SKU %s term %s: %w", category, sku, key, err)
				}
				records = append(records, mapped...)
			}
		}
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if len(records) == 0 {
		return nil, fmt.Errorf("RDS offer has no supported regional rates")
	}
	return records, nil
}

func normalizeTerm(version, region, purchaseModel string, p product, key string, t term) ([]catalog.PricingRecord, error) {
	if t.SKU != p.SKU || t.Code == "" || key != t.SKU+"."+t.Code || len(t.Rates) == 0 {
		return nil, fmt.Errorf("invalid term identity or missing price dimensions")
	}
	effective, err := time.Parse(time.RFC3339, t.EffectiveDate)
	if err != nil {
		return nil, fmt.Errorf("parse effective date: %w", err)
	}
	family := p.Family
	if family == "" {
		family = p.Attributes["group"]
	}
	base := catalog.PricingRecord{
		Provider: "aws", Product: "Amazon RDS", SKU: p.SKU,
		ProviderProductID: "AmazonRDS", ProviderSKUID: p.SKU,
		Region: region, PurchaseModel: purchaseModel,
		Source: catalog.Source{Type: "aws_price_list", URL: pricingOrigin + regionalPath(version, region)},
	}
	usage := p.Attributes["usagetype"]
	dimensions := map[string]string{"usage_type": usage, "offer_term_code": t.Code}
	if family != "" {
		dimensions["product_family"] = family
	}
	for _, field := range productDimensions {
		if value := p.Attributes[field.source]; value != "" {
			dimensions[field.canonical] = value
		}
	}
	for k, value := range t.Attributes {
		dimensions["term."+k] = value
	}

	var records []catalog.PricingRecord
	for _, rateKey := range slices.Sorted(maps.Keys(t.Rates)) {
		rate := t.Rates[rateKey]
		if rateKey == "" || rate.Code != rateKey || len(rate.Amounts) == 0 {
			return nil, fmt.Errorf("rate %q has invalid identity or no currency amounts", rateKey)
		}
		for _, currency := range slices.Sorted(maps.Keys(rate.Amounts)) {
			r := base
			date := effective.UTC()
			r.EffectiveFrom = &date
			r.BillingUnit = rate.Unit
			r.PricingDimension = usage
			if purchaseModel == "reserved" && rate.Unit == "Quantity" {
				r.PricingDimension = "upfront_fee"
			}
			r.Dimensions = maps.Clone(dimensions)
			r.Dimensions["rate_code"] = rate.Code
			r.Dimensions["currency"] = currency
			r.Price = catalog.Money{Amount: rate.Amounts[currency], Currency: currency}
			if rate.Begin != "" || rate.End != "" {
				r.Tier = &catalog.Tier{StartQuantity: rate.Begin}
				if rate.End != "Inf" {
					r.Tier.EndQuantity = rate.End
				}
			}
			r.Attributes = map[string]string{"description": rate.Description}
			if len(rate.AppliesTo) > 0 {
				appliesTo, err := json.Marshal(rate.AppliesTo)
				if err != nil {
					return nil, fmt.Errorf("encode rate %s appliesTo: %w", rate.Code, err)
				}
				r.Attributes["applies_to"] = string(appliesTo)
			}
			if err := catalog.ValidateRecord(r); err != nil {
				return nil, fmt.Errorf("rate %s: %w", rate.Code, err)
			}
			records = append(records, r)
		}
	}
	return records, nil
}
