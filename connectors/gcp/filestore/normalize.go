package gcpfilestore

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"

	"pricing-catalog/pkg/catalog"
)

// normalize filters raw GCP SKUs to the supported Filestore scope and
// transforms each SKU into one or more canonical PricingRecord values.
func (c *Connector) normalize(skus []gcpSKU) ([]catalog.PricingRecord, error) {
	var records []catalog.PricingRecord

	for _, sku := range skus {
		if !isSupportedScope(sku) {
			continue
		}

		skuRecords, err := c.normalizeSKU(sku)
		if err != nil {
			return nil, fmt.Errorf("sku %q: %w", sku.SKUID, err)
		}
		records = append(records, skuRecords...)
	}

	if len(records) == 0 {
		return nil, fmt.Errorf("no canonical pricing records produced")
	}

	return records, nil
}

// isSupportedScope keeps Filestore instance capacity, custom-performance
// charges, and backup storage SKUs. Agent-volume and early-deletion SKUs are
// excluded: agent volumes are a separate product line on the pricing page, and
// early deletion is a penalty fee rather than a unit price consumers look up.
func isSupportedScope(sku gcpSKU) bool {
	desc := strings.ToLower(sku.Description)
	if !strings.Contains(desc, "filestore") {
		return false
	}
	if strings.Contains(desc, "agent volume") || strings.Contains(desc, "agent volumes") {
		return false
	}
	if strings.Contains(desc, "early deletion") {
		return false
	}
	return strings.Contains(desc, "capacity") ||
		strings.Contains(desc, "instance count") ||
		strings.Contains(desc, "instance iops") ||
		strings.Contains(desc, "backup")
}

func (c *Connector) normalizeSKU(sku gcpSKU) ([]catalog.PricingRecord, error) {
	if strings.TrimSpace(sku.SKUID) == "" {
		return nil, fmt.Errorf("missing skuId")
	}
	if len(sku.PricingInfo) == 0 {
		return nil, fmt.Errorf("missing pricingInfo")
	}

	regions := extractUniqueRegions(sku)
	product := resolveProduct(sku)
	purchaseModel := resolvePurchaseModel(sku)
	pricingDimension := resolvePricingDimension(sku)
	baseDimensions := extractDimensions(sku)

	var out []catalog.PricingRecord

	for _, pInfo := range sku.PricingInfo {
		var effectiveFrom *time.Time
		if ts := strings.TrimSpace(pInfo.EffectiveTime); ts != "" {
			parsed, err := time.Parse(time.RFC3339, ts)
			if err != nil {
				return nil, fmt.Errorf("parse effectiveTime %q: %w", ts, err)
			}
			utc := parsed.UTC()
			effectiveFrom = &utc
		}

		expr := pInfo.PricingExpression
		billingUnit := normalizeBillingUnit(expr.UsageUnit)

		if len(expr.TieredRates) == 0 {
			return nil, fmt.Errorf("pricingExpression has no tieredRates")
		}

		for i, rate := range expr.TieredRates {
			amount, err := formatGCPMoney(rate.UnitPrice)
			if err != nil {
				return nil, fmt.Errorf("format unitPrice: %w", err)
			}

			currency := strings.ToUpper(strings.TrimSpace(rate.UnitPrice.CurrencyCode))
			if currency == "" {
				currency = "USD"
			}

			tier, err := buildTier(expr.TieredRates, i)
			if err != nil {
				return nil, fmt.Errorf("build tier %d: %w", i, err)
			}

			for _, region := range regions {
				out = append(out, catalog.PricingRecord{
					Provider:          providerName,
					Product:           product,
					SKU:               sku.SKUID,
					ProviderProductID: c.serviceID,
					ProviderSKUID:     sku.SKUID,
					Region:            region,
					PurchaseModel:     purchaseModel,
					BillingUnit:       billingUnit,
					PricingDimension:  pricingDimension,
					Dimensions:        cloneMap(baseDimensions),
					Price: catalog.Money{
						Amount:   amount,
						Currency: currency,
					},
					Tier:          tier,
					EffectiveFrom: effectiveFrom,
					Source: catalog.Source{
						Type: defaultSourceType,
						URL:  defaultCatalogURL,
					},
					Attributes: buildAttributes(sku, pInfo),
				})
			}
		}
	}

	return out, nil
}

func extractUniqueRegions(sku gcpSKU) []string {
	rawRegions := sku.ServiceRegions
	if len(rawRegions) == 0 && len(sku.GeoTaxonomy.Regions) > 0 {
		rawRegions = sku.GeoTaxonomy.Regions
	}
	if len(rawRegions) == 0 {
		return []string{"global"}
	}

	seen := make(map[string]struct{}, len(rawRegions))
	result := make([]string, 0, len(rawRegions))
	for _, r := range rawRegions {
		norm := strings.ToLower(strings.TrimSpace(r))
		if norm == "" {
			continue
		}
		if _, exists := seen[norm]; !exists {
			seen[norm] = struct{}{}
			result = append(result, norm)
		}
	}

	if len(result) == 0 {
		return []string{"global"}
	}
	return result
}

func isBackupSKU(sku gcpSKU) bool {
	return strings.Contains(strings.ToLower(sku.Description), "backup")
}

func resolveProduct(sku gcpSKU) string {
	if isBackupSKU(sku) {
		return "Filestore Backup"
	}
	return "Filestore"
}

func resolvePurchaseModel(sku gcpSKU) string {
	usage := strings.ToLower(sku.Category.UsageType)
	switch {
	case strings.HasPrefix(usage, "commit"):
		return "committed"
	default:
		return "on_demand"
	}
}

// resolvePricingDimension identifies the primary charge being priced.
func resolvePricingDimension(sku gcpSKU) string {
	desc := strings.ToLower(sku.Description)
	switch {
	case strings.Contains(desc, "backup"):
		return "backup_storage"
	case strings.Contains(desc, "instance iops"):
		return "provisioned_iops"
	case strings.Contains(desc, "instance count"):
		return "instance"
	case strings.Contains(desc, "instance capacity"):
		return "capacity"
	default:
		return "capacity"
	}
}

func extractDimensions(sku gcpSKU) map[string]string {
	dims := make(map[string]string)
	desc := strings.ToLower(sku.Description)

	tier := resolveServiceTier(desc)
	if tier != "" {
		dims["service_tier"] = tier
	}

	switch {
	case strings.Contains(desc, "instance capacity"),
		strings.Contains(desc, "instance count"),
		strings.Contains(desc, "instance iops"):
		dims["custom_performance"] = "on"
	case strings.Contains(desc, "capacity") && !isBackupSKU(sku):
		dims["custom_performance"] = "off"
	}

	switch resolvePricingDimension(sku) {
	case "backup_storage":
		dims["charge"] = "backup_storage"
	case "provisioned_iops":
		dims["charge"] = "iops"
	case "instance":
		dims["charge"] = "instance"
	default:
		dims["charge"] = "capacity"
	}

	return dims
}

// resolveServiceTier maps Filestore description wording onto a stable tier key.
// The Cloud Billing catalog publishes shared SKUs for "Regional and Enterprise"
// and for "Zonal and High Scale"; those shared groups are preserved rather than
// inventing separate records the provider does not publish.
func resolveServiceTier(desc string) string {
	switch {
	case strings.Contains(desc, "basic hdd"):
		return "basic_hdd"
	case strings.Contains(desc, "basic ssd"):
		return "basic_ssd"
	case strings.Contains(desc, "regional and enterprise"):
		return "regional_enterprise"
	case strings.Contains(desc, "zonal and high scale"):
		return "zonal_high_scale"
	case strings.Contains(desc, "instance") && strings.Contains(desc, "regional"):
		return "regional"
	case strings.Contains(desc, "instance") && strings.Contains(desc, "zonal"):
		return "zonal"
	case strings.Contains(desc, "enterprise"):
		return "enterprise"
	case strings.Contains(desc, "high scale"):
		return "high_scale"
	case strings.Contains(desc, "regional"):
		return "regional"
	case strings.Contains(desc, "zonal"):
		return "zonal"
	default:
		return ""
	}
}

func buildAttributes(sku gcpSKU, pInfo gcpPricingInfo) map[string]string {
	attrs := map[string]string{
		"description":     sku.Description,
		"resource_family": sku.Category.ResourceFamily,
		"resource_group":  sku.Category.ResourceGroup,
		"usage_type":      sku.Category.UsageType,
	}
	if sku.Category.ServiceDisplayName != "" {
		attrs["service_display_name"] = sku.Category.ServiceDisplayName
	}
	if sku.ServiceProviderName != "" {
		attrs["service_provider_name"] = sku.ServiceProviderName
	}
	if sku.GeoTaxonomy.Type != "" {
		attrs["geo_taxonomy_type"] = sku.GeoTaxonomy.Type
	}
	if pInfo.PricingExpression.BaseUnit != "" {
		attrs["base_unit"] = pInfo.PricingExpression.BaseUnit
	}
	if pInfo.AggregationInfo.AggregationInterval != "" {
		attrs["aggregation_interval"] = pInfo.AggregationInfo.AggregationInterval
	}
	if pInfo.AggregationInfo.AggregationLevel != "" {
		attrs["aggregation_level"] = pInfo.AggregationInfo.AggregationLevel
	}
	return attrs
}

func normalizeBillingUnit(unit string) string {
	switch strings.TrimSpace(unit) {
	case "h":
		return "hour"
	case "GiBy.h":
		return "GiB-hour"
	case "GiBy.mo":
		return "GiB-month"
	case "mo":
		return "month"
	default:
		u := strings.TrimSpace(unit)
		if u == "" {
			return "unit"
		}
		return u
	}
}

func formatGCPMoney(m gcpMoney) (string, error) {
	unitsStr := strings.TrimSpace(m.Units)
	if unitsStr == "" {
		unitsStr = "0"
	}

	units, err := strconv.ParseInt(unitsStr, 10, 64)
	if err != nil {
		return "", fmt.Errorf("invalid units %q: %w", m.Units, err)
	}
	if units < 0 || m.Nanos < 0 || m.Nanos >= 1_000_000_000 {
		return "", fmt.Errorf("negative or out-of-bounds price: units=%d nanos=%d", units, m.Nanos)
	}

	if m.Nanos == 0 {
		return fmt.Sprintf("%d.0000", units), nil
	}

	frac := fmt.Sprintf("%09d", m.Nanos)
	frac = strings.TrimRight(frac, "0")
	if len(frac) < 4 {
		frac += strings.Repeat("0", 4-len(frac))
	}

	return fmt.Sprintf("%d.%s", units, frac), nil
}

func buildTier(rates []gcpTierRate, idx int) (*catalog.Tier, error) {
	startStr, err := normalizeQuantity(rates[idx].StartUsageAmount)
	if err != nil {
		return nil, fmt.Errorf("invalid startUsageAmount: %w", err)
	}

	var endStr string
	if idx+1 < len(rates) {
		endStr, err = normalizeQuantity(rates[idx+1].StartUsageAmount)
		if err != nil {
			return nil, fmt.Errorf("invalid next startUsageAmount: %w", err)
		}
	}

	return &catalog.Tier{
		StartQuantity: startStr,
		EndQuantity:   endStr,
	}, nil
}

func normalizeQuantity(num json.Number) (string, error) {
	raw := strings.TrimSpace(num.String())
	if raw == "" {
		return "0", nil
	}
	val, err := strconv.ParseFloat(raw, 64)
	if err != nil || val < 0 {
		return "", fmt.Errorf("invalid non-negative quantity %q", raw)
	}
	return raw, nil
}

func cloneMap(src map[string]string) map[string]string {
	if len(src) == 0 {
		return nil
	}
	dst := make(map[string]string, len(src))
	for k, v := range src {
		dst[k] = v
	}
	return dst
}
