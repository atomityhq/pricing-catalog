package cloudrun

import (
	"fmt"
	"maps"
	"pricing-catalog/pkg/catalog"
)

const (
	providerName = "gcp"
	productName  = "Cloud Run"
	serviceID    = "152E-C115-5142"
)

func normalize(skus []sku) ([]catalog.PricingRecord, error) {
	records := make([]catalog.PricingRecord, 0, len(skus))
	for _, item := range skus {
		skuRecords, err := normalizeSKU(item)
		if err != nil {
			return nil, fmt.Errorf("error normalizing SKU %s: %w", item.SKUID, err)
		}
		records = append(records, skuRecords...)
	}
	return records, nil
}

func normalizeSKU(item sku) ([]catalog.PricingRecord, error) {
	if item.SKUID == "" {
		return nil, fmt.Errorf("missing SKU ID")
	}
	if len(item.ServiceRegions) == 0 {
		return nil, fmt.Errorf("SKU %s has no regions", item.SKUID)
	}
	if len(item.PricingInfo) != 1 {
		return nil, fmt.Errorf("SKU %s: expected one pricing info, got %d", item.SKUID, len(item.PricingInfo))
	}

	c, err := classifySKU(item)
	if err != nil {
		return nil, err
	}
	purchaseModel, err := resolvePurchaseModel(item, c)
	if err != nil {
		return nil, err
	}
	dimensions := buildDimensions(c)

	info := item.PricingInfo[0]
	attributes := buildAttributes(item, info)
	expr := info.PricingExpression
	rates := expr.TieredRates
	if len(rates) == 0 {
		return nil, fmt.Errorf("SKU %s has no tiered rates", item.SKUID)
	}
	records := make([]catalog.PricingRecord, 0, len(item.ServiceRegions)*len(rates))
	for i, rate := range rates {
		price, err := formatPrice(rate.UnitPrice)
		if err != nil {
			return nil, err
		}
		tier, err := buildTier(rates, i)
		if err != nil {
			return nil, err
		}
		for _, region := range item.ServiceRegions {
			records = append(records, catalog.PricingRecord{
				Provider:          providerName,
				Product:           productName,
				SKU:               item.SKUID,
				ProviderProductID: serviceID,
				ProviderSKUID:     item.SKUID,
				Region:            region,
				PurchaseModel:     purchaseModel,
				BillingUnit:       expr.UsageUnit,
				PricingDimension:  c.Resource,
				Dimensions:        maps.Clone(dimensions),
				Price: catalog.Money{
					Amount:   price,
					Currency: rate.UnitPrice.CurrencyCode,
				},
				Tier:          tier,
				EffectiveFrom: &info.EffectiveTime,
				Source: catalog.Source{
					Type: "gcp_cloud_billing_catalog",
					URL:  "https://cloudbilling.googleapis.com/v1/services/" + serviceID + "/skus",
				},
				Attributes: maps.Clone(attributes),
			})
		}
	}
	return records, nil
}

func buildDimensions(c classification) map[string]string {
	dimensions := make(map[string]string)

	add := func(key, value string) {
		if value != "" {
			dimensions[key] = value
		}
	}
	add("workload", c.Workload)
	add("billing_model", c.BillingModel)
	add("state", c.State)
	add("gpu_model", c.GPUModel)
	add("region_tier", c.RegionTier)
	add("redundancy", c.Redundancy)
	add("commitment_type", c.CommitmentType)
	add("commitment_term", c.CommitmentTerm)
	add("storage_type", c.StorageType)
	add("network_type", c.NetworkType)
	add("network_route", c.NetworkRoute)

	return dimensions

}

func resolvePurchaseModel(item sku, c classification) (string, error) {
	switch {
	case c.Resource == resourceCommitment:
		return "committed", nil
	case item.Category.UsageType == "OnDemand":
		return "on_demand", nil
	default:
		return "", fmt.Errorf("unknown usage type for %s: %s", item.SKUID, item.Category.UsageType)
	}
}

func buildTier(rates []tieredRate, index int) (*catalog.Tier, error) {
	if index < 0 || index >= len(rates) {
		return nil, fmt.Errorf("index out of range: %d", index)
	}
	start := rates[index].StartUsageAmount.String()
	var end string
	if index+1 < len(rates) {
		end = rates[index+1].StartUsageAmount.String()
	}
	return &catalog.Tier{
		StartQuantity: start,
		EndQuantity:   end,
	}, nil
}

func buildAttributes(item sku, info pricingInfo) map[string]string {
	attributes := map[string]string{
		"description":      item.Description,
		"resource_family":  item.Category.ResourceFamily,
		"resource_group":   item.Category.ResourceGroup,
		"usage_type":       item.Category.UsageType,
		"display_quantity": info.PricingExpression.DisplayQuantity.String(),
	}
	if info.AggregationInfo != nil {
		agg := info.AggregationInfo

		attributes["aggregation_level"] = agg.AggregationLevel
		attributes["aggregation_interval"] = agg.AggregationInterval
		attributes["aggregation_count"] = fmt.Sprint(agg.AggregationCount)
	}
	return attributes
}
