package fargate

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"pricing-catalog/pkg/catalog"
)

func parseOffer(data []byte) ([]catalog.PricingRecord, error) {

	// Remove UTF-8 BOM if present.
	data = bytes.TrimPrefix(data, []byte{0xEF, 0xBB, 0xBF})

	var offer awsOffer

	if err := json.Unmarshal(data, &offer); err != nil {
		return nil, fmt.Errorf("decode Fargate offer: %w", err)
	}

	if offer.OfferCode != "AmazonECS" {
		return nil, fmt.Errorf("unexpected offer: %s", offer.OfferCode)
	}

	var records []catalog.PricingRecord

	for sku, product := range offer.Products {

		attrs := product.Attributes
		usage := attrs["usagetype"]

		if !strings.Contains(strings.ToLower(usage), "fargate-") {
			continue
		}

		dimension, unit, err := classifyUsage(usage)

		if err != nil {
			return nil, fmt.Errorf("SKU %s: %w", sku, err)
		}

		os, architecture := classifyPlatform(attrs, dimension)

		terms := offer.Terms.OnDemand[sku]

		if len(terms) == 0 {
			return nil, fmt.Errorf("SKU %s: missing pricing terms", sku)
		}

		for _, term := range terms {

			var effectiveFrom *time.Time

			if term.EffectiveDate != "" {
				date, err := time.Parse(
					time.RFC3339,
					term.EffectiveDate,
				)

				if err != nil {
					return nil, fmt.Errorf("SKU %s: invalid effective date: %w", sku, err)
				}

				effectiveFrom = &date
			}

			if len(term.PriceDimensions) == 0 {
				return nil, fmt.Errorf("SKU %s: missing price dimensions", sku)
			}

			for rateCode, price := range term.PriceDimensions {

				var tier *catalog.Tier

				if price.BeginRange != "" {
					tier = &catalog.Tier{
						StartQuantity: price.BeginRange,
					}

					if price.EndRange != "Inf" {
						tier.EndQuantity = price.EndRange
					}
				}

				if len(price.PricePerUnit) == 0 {
					return nil, fmt.Errorf("SKU %s: missing price", sku)
				}

				for currency, amount := range price.PricePerUnit {

					dimensions := map[string]string{
						"rate_code": rateCode,
						"currency":  currency,
					}

					if os != "" {
						dimensions["operating_system"] = os
					}

					if architecture != "" {
						dimensions["architecture"] = architecture
					}

					record := catalog.PricingRecord{
						Provider:         "aws",
						Product:          "Fargate",
						SKU:              sku,
						ProviderSKUID:    sku,
						Region:           attrs["regionCode"],
						PurchaseModel:    "on_demand",
						BillingUnit:      unit,
						PricingDimension: dimension,
						Dimensions:       dimensions,

						Price: catalog.Money{
							Amount:   amount,
							Currency: currency,
						},

						Tier:          tier,
						EffectiveFrom: effectiveFrom,

						Source: catalog.Source{
							Type: "aws_price_list",
							URL:  sourceURL,
						},

						Attributes: map[string]string{
							"usage_type":      usage,
							"source_unit":     price.Unit,
							"description":     price.Description,
							"offer_term_code": term.OfferTermCode,
							"product_family":  product.ProductFamily,
							"location":        attrs["location"],
						},
					}

					records = append(records, record)
				}
			}
		}
	}

	if len(records) == 0 {
		return nil, fmt.Errorf("no Fargate pricing records found")
	}

	catalog.SortRecords(records)

	if err := catalog.ValidateRecords(records); err != nil {
		return nil, fmt.Errorf("validate Fargate records: %w", err)
	}

	return records, nil
}

func classifyUsage(usage string) (string, string, error) {

	value := strings.ToLower(usage)

	switch {
	case strings.Contains(value, "ephemeralstorage"):
		return "ephemeral_storage", "GB-hour", nil

	case strings.Contains(value, "windows-os-hours"):
		return "windows_license", "vCPU-hour", nil

	case strings.Contains(value, "vcpu-hours"):
		return "vcpu", "vCPU-hour", nil

	case strings.Contains(value, "gb-hours"):
		return "memory", "GB-hour", nil

	default:
		return "", "", fmt.Errorf(
			"unsupported Fargate usage type: %s", usage,
		)
	}
}

func classifyPlatform(
	attrs map[string]string,
	dimension string,
) (string, string) {

	os := strings.ToLower(attrs["operatingSystem"])
	architecture := strings.ToLower(attrs["cpuArchitecture"])
	usage := strings.ToLower(attrs["usagetype"])

	if dimension == "ephemeral_storage" {
		return os, architecture
	}

	if os == "" {
		if strings.Contains(usage, "windows") {
			os = "windows"
		} else {
			os = "linux"
		}
	}

	if architecture == "" {
		if strings.Contains(usage, "-arm-") {
			architecture = "arm"
		} else {
			architecture = "x86"
		}
	}

	return os, architecture
}
