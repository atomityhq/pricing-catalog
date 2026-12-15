package azuremanagedredis

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"pricing-catalog/pkg/catalog"
)

var tiers = map[string]string{
	"Azure Managed Redis - Balanced":          "balanced",
	"Azure Managed Redis - Compute Optimized": "compute_optimized",
	"Azure Managed Redis - Memory Optimized":  "memory_optimized",
	"Azure Managed Redis - Flash Optimized":   "flash_optimized",
}

var decimal = regexp.MustCompile(`^(0|[1-9][0-9]*)(\.[0-9]+)?$`)
var zero = regexp.MustCompile(`^0(\.0+)?$`)

func normalize(x retailPriceItem, source string) (catalog.PricingRecord, error) {
	var r catalog.PricingRecord
	tier, ok := tiers[x.ProductName]
	if !ok {
		return r, fmt.Errorf("unsupported product %q", x.ProductName)
	}
	for _, field := range []struct{ name, value string }{
		{"productId", x.ProductID},
		{"skuId", x.SKUID},
		{"skuName", x.SKUName},
		{"meterId", x.MeterID},
		{"meterName", x.MeterName},
		{"armRegionName", x.ARMRegionName},
		{"currencyCode", x.CurrencyCode},
	} {
		if field.value == "" || strings.TrimSpace(field.value) != field.value {
			return r, fmt.Errorf("missing or malformed %s", field.name)
		}
	}
	if x.UnitOfMeasure != "1 Hour" || x.MeterName != x.SKUName+" Cache Instance" {
		return r, fmt.Errorf("unsupported meter %q or unit %q", x.MeterName, x.UnitOfMeasure)
	}
	if !zero.MatchString(x.TierMinimumUnits.String()) {
		return r, fmt.Errorf("missing or unsupported tierMinimumUnits %q", x.TierMinimumUnits)
	}
	if !decimal.MatchString(x.RetailPrice.String()) || !decimal.MatchString(x.UnitPrice.String()) {
		return r, fmt.Errorf("invalid retailPrice %q or unitPrice %q", x.RetailPrice, x.UnitPrice)
	}
	start, err := time.Parse(time.RFC3339, x.EffectiveStartDate)
	if err != nil {
		return r, fmt.Errorf("effectiveStartDate: %w", err)
	}
	start = start.UTC()
	r.EffectiveFrom = &start
	if x.EffectiveEndDate != "" {
		end, err := time.Parse(time.RFC3339, x.EffectiveEndDate)
		if err != nil {
			return r, fmt.Errorf("effectiveEndDate: %w", err)
		}
		end = end.UTC()
		if !end.After(start) {
			return r, fmt.Errorf("effectiveEndDate must follow effectiveStartDate")
		}
		r.EffectiveTo = &end
	}
	r.Provider = "azure"
	r.Product = x.ProductName
	r.SKU = x.SKUID
	r.ProviderProductID = x.ProductID
	r.ProviderSKUID = x.SKUID
	r.Region = x.ARMRegionName
	r.PricingDimension = "cache_instance"
	r.Price = catalog.Money{Amount: x.RetailPrice.String(), Currency: x.CurrencyCode}
	r.Source = catalog.Source{Type: "azure_retail_prices_api", URL: source}
	r.Dimensions = map[string]string{
		"performance_tier": tier,
		"instance_size":    x.SKUName,
		"meter_id":         x.MeterID,
		"currency":         x.CurrencyCode,
		"pricing_scope":    "per_node",
	}
	r.Attributes = map[string]string{
		"meter_name": x.MeterName, "sku_name": x.SKUName, "price_type": x.Type,
		"unit_of_measure": x.UnitOfMeasure, "unit_price": x.UnitPrice.String(), "tier_minimum_units": x.TierMinimumUnits.String(),
	}
	for key, value := range map[string]string{
		"arm_sku_name":   x.ARMSKUName,
		"location":       x.Location,
		"service_name":   x.ServiceName,
		"service_id":     x.ServiceID,
		"service_family": x.ServiceFamily,
	} {
		if value != "" {
			r.Attributes[key] = value
		}
	}
	if x.IsPrimaryMeterRegion != nil {
		r.Attributes["is_primary_meter_region"] = strconv.FormatBool(*x.IsPrimaryMeterRegion)
	}
	// Reservation rows also say "1 Hour", but retailPrice covers the entire term.
	switch {
	case x.Type == "Consumption" && x.ReservationTerm == "":
		r.PurchaseModel = "on_demand"
		r.BillingUnit = "hour"
	case x.Type == "Reservation" && (x.ReservationTerm == "1 Year" || x.ReservationTerm == "3 Years"):
		r.PurchaseModel = "reserved"
		years := x.ReservationTerm[:1]
		r.BillingUnit = years + "-year"
		r.Dimensions["commitment_term"] = years + "_year"
		r.Attributes["reservation_term"] = x.ReservationTerm
		r.Attributes["price_basis"] = "total_for_term"
	default:
		return r, fmt.Errorf("unsupported type %q with term %q", x.Type, x.ReservationTerm)
	}
	return r, nil
}
