package azurevirtualmachines

import (
	"fmt"
	"math/big"
	"regexp"
	"strconv"
	"strings"
	"time"

	"pricing-catalog/pkg/catalog"
)

const (
	providerName     = "azure"
	sourceType       = "azure_retail_prices_api"
	billingUnitHour  = "hour"
	pricingDimension = "compute"
)

// Purchase models. Spot, Low Priority and Dev/Test are separate models rather
// than dimensions, because catalog queries filter by purchase model only and a
// query for on-demand prices must not return discounted or restricted offers.
const (
	modelOnDemand    = "on_demand"
	modelSpot        = "spot"
	modelLowPriority = "low_priority"
	modelDevTest     = "dev_test"
)

// Values of the "deployment" dimension: Azure lists all three under the
// Virtual Machines service.
const (
	deploymentVM            = "virtual_machine"
	deploymentDedicatedHost = "dedicated_host"
	deploymentCloudServices = "cloud_services"
)

// windowsProduct also matches the abbreviated form Azure uses for some series,
// for example "Virtual Machines NCCadsv5 Srs Win".
var windowsProduct = regexp.MustCompile(`\bWin(dows)?\b`)

// normalize converts API rows into canonical records. One bad row fails the
// whole run: skipping it would silently publish an incomplete catalog.
func normalize(items []priceItem) ([]catalog.PricingRecord, error) {
	records := make([]catalog.PricingRecord, 0, len(items))
	for i, item := range items {
		// Reservation rows need different price handling and are not
		// supported yet.
		if item.Type == "Reservation" {
			continue
		}

		record, err := normalizeConsumption(item)
		if err != nil {
			return nil, fmt.Errorf("item %d (product %q, sku %q, region %q): %w",
				i, item.ProductName, item.SKUID, item.ARMRegionName, err)
		}
		records = append(records, record)
	}
	return records, nil
}

// normalizeConsumption handles pay-as-you-go rows, including Spot, Low
// Priority and Dev/Test variants.
func normalizeConsumption(item priceItem) (catalog.PricingRecord, error) {
	required := []struct{ field, value string }{
		{"productName", item.ProductName},
		{"productId", item.ProductID},
		{"skuId", item.SKUID},
		{"skuName", item.SKUName},
		{"armSkuName", item.ARMSKUName},
		{"armRegionName", item.ARMRegionName},
		{"meterId", item.MeterID},
	}
	for _, r := range required {
		if strings.TrimSpace(r.value) == "" {
			return catalog.PricingRecord{}, fmt.Errorf("%s is required", r.field)
		}
	}

	priority := priorityOf(item.SKUName)
	model, err := purchaseModelOf(item.Type, priority)
	if err != nil {
		return catalog.PricingRecord{}, err
	}

	// Every VM price is hourly. Anything else means the source changed and the
	// mapping has to be reviewed.
	if item.UnitOfMeasure != "1 Hour" {
		return catalog.PricingRecord{}, fmt.Errorf("unsupported unitOfMeasure %q", item.UnitOfMeasure)
	}
	// VM prices are flat. Flattening a quantity tier would misprice it.
	if minimum, ok := new(big.Rat).SetString(item.TierMinimumUnits.String()); !ok || minimum.Sign() != 0 {
		return catalog.PricingRecord{}, fmt.Errorf("unsupported tierMinimumUnits %q", item.TierMinimumUnits)
	}

	effectiveFrom, err := parseTime(item.EffectiveStartDate)
	if err != nil {
		return catalog.PricingRecord{}, fmt.Errorf("effectiveStartDate: %w", err)
	}
	effectiveTo, err := parseTime(item.EffectiveEndDate)
	if err != nil {
		return catalog.PricingRecord{}, fmt.Errorf("effectiveEndDate: %w", err)
	}

	return catalog.PricingRecord{
		Provider:          providerName,
		Product:           strings.TrimSpace(item.ProductName),
		SKU:               item.ARMSKUName,
		ProviderProductID: item.ProductID,
		ProviderSKUID:     item.SKUID,
		Region:            strings.ToLower(item.ARMRegionName),
		PurchaseModel:     model,
		BillingUnit:       billingUnitHour,
		PricingDimension:  pricingDimension,
		Dimensions:        dimensionsOf(item, priority),
		Price:             catalog.Money{Amount: item.RetailPrice.String(), Currency: item.CurrencyCode},
		EffectiveFrom:     effectiveFrom,
		EffectiveTo:       effectiveTo,
		Source:            catalog.Source{Type: sourceType, URL: sourceURL},
		Attributes:        attributesOf(item),
	}, nil
}

// priorityOf reads the capacity priority from the suffix of skuName.
func priorityOf(skuName string) string {
	switch {
	case strings.HasSuffix(skuName, " Spot"):
		return "spot"
	case strings.HasSuffix(skuName, " Low Priority"):
		return "low_priority"
	default:
		return "regular"
	}
}

// purchaseModelOf maps the price type and priority to a purchase model. An
// unknown type is an error: guessing would mislabel a commercial offer.
func purchaseModelOf(priceType, priority string) (string, error) {
	switch priceType {
	case "DevTestConsumption":
		return modelDevTest, nil
	case "Consumption":
		switch priority {
		case "spot":
			return modelSpot, nil
		case "low_priority":
			return modelLowPriority, nil
		}
		return modelOnDemand, nil
	default:
		return "", fmt.Errorf("unsupported price type %q", priceType)
	}
}

func deploymentOf(productName string) string {
	compact := strings.ReplaceAll(productName, " ", "")
	switch {
	case strings.Contains(compact, "DedicatedHost"):
		return deploymentDedicatedHost
	case strings.Contains(compact, "CloudServices"):
		return deploymentCloudServices
	default:
		return deploymentVM
	}
}

func dimensionsOf(item priceItem, priority string) map[string]string {
	deployment := deploymentOf(item.ProductName)
	dims := map[string]string{
		"deployment": deployment,
		"priority":   priority,
	}
	// Azure names the operating system only when it is Windows; other VM
	// prices are the Linux rate. Hosts and Cloud Services rows do not say, so
	// no operating system is claimed for them.
	switch {
	case windowsProduct.MatchString(item.ProductName):
		dims["operating_system"] = "windows"
	case deployment == deploymentVM:
		dims["operating_system"] = "linux"
	}
	return dims
}

func attributesOf(item priceItem) map[string]string {
	attrs := map[string]string{
		"meter_id":                item.MeterID,
		"meter_name":              item.MeterName,
		"sku_name":                item.SKUName,
		"price_type":              item.Type,
		"unit_of_measure":         item.UnitOfMeasure,
		"location":                item.Location,
		"is_primary_meter_region": strconv.FormatBool(item.IsPrimaryMeterRegion),
	}
	for key, value := range attrs {
		if value == "" {
			delete(attrs, key)
		}
	}
	return attrs
}

// parseTime parses an optional RFC 3339 timestamp.
func parseTime(value string) (*time.Time, error) {
	if value == "" {
		return nil, nil
	}
	t, err := time.Parse(time.RFC3339, value)
	if err != nil {
		return nil, err
	}
	t = t.UTC()
	return &t, nil
}
