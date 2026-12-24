package azurevirtualmachines

import (
	"fmt"
	"maps"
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
	modelReserved    = "reserved"
	// modelCommitted is a savings plan: a commitment to hourly spend.
	modelCommitted = "committed"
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

// termPattern matches reservation and savings plan terms such as "3 Years".
var termPattern = regexp.MustCompile(`^([1-9][0-9]*) Years?$`)

// normalize converts API rows into canonical records. One row can produce
// several records, because savings plan rates are nested inside pay-as-you-go
// rows. One bad row fails the whole run: skipping it would silently publish an
// incomplete catalog.
func normalize(items []priceItem) ([]catalog.PricingRecord, error) {
	records := make([]catalog.PricingRecord, 0, len(items))
	for i, item := range items {
		if isNotAPrice(item) {
			continue
		}
		itemRecords, err := normalizeItem(item)
		if err != nil {
			return nil, fmt.Errorf("item %d (product %q, sku %q, region %q): %w",
				i, item.ProductName, item.SKUID, item.ARMRegionName, err)
		}
		records = append(records, itemRecords...)
	}
	return records, nil
}

// isNotAPrice reports rows that Azure publishes under Virtual Machines but
// that are not purchasable prices. The rule is deliberately narrow, so that any
// other unexpected row still fails the run.
func isNotAPrice(item priceItem) bool {
	// Azure's internal test meters, for example "Test-DCadsv5-series Linux".
	if strings.HasPrefix(item.ProductName, "Test-") {
		return true
	}
	// Zero-priced placeholders such as "SPOT Plus" or "Virtual Machines RI",
	// which name no real region or no VM size. A zero price for a real size in
	// a real region is kept.
	price, ok := new(big.Rat).SetString(item.RetailPrice.String())
	if !ok || price.Sign() != 0 {
		return false
	}
	return item.ARMRegionName == "" || strings.EqualFold(item.ARMRegionName, "Global") || item.ARMSKUName == ""
}

func normalizeItem(item priceItem) ([]catalog.PricingRecord, error) {
	record, err := baseRecord(item)
	if err != nil {
		return nil, err
	}
	if item.Type == "Reservation" {
		return reservationRecord(item, record)
	}
	return consumptionRecords(item, record)
}

// baseRecord fills in everything that does not depend on the purchase model.
func baseRecord(item priceItem) (catalog.PricingRecord, error) {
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

	// Every VM row says "1 Hour". Anything else means the source changed and
	// the mapping has to be reviewed.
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
		BillingUnit:       billingUnitHour,
		PricingDimension:  pricingDimension,
		Price:             catalog.Money{Amount: item.RetailPrice.String(), Currency: item.CurrencyCode},
		EffectiveFrom:     effectiveFrom,
		EffectiveTo:       effectiveTo,
		Source:            catalog.Source{Type: sourceType, URL: sourceURL},
		Attributes:        attributesOf(item),
	}, nil
}

// consumptionRecords returns the pay-as-you-go record (on-demand, Spot, Low
// Priority or Dev/Test) followed by one record per savings plan rate.
func consumptionRecords(item priceItem, record catalog.PricingRecord) ([]catalog.PricingRecord, error) {
	priority := priorityOf(item.SKUName)
	model, err := purchaseModelOf(item.Type, priority)
	if err != nil {
		return nil, err
	}
	record.PurchaseModel = model
	record.Dimensions = dimensionsOf(item, priority)

	// A Dev/Test savings plan would be indistinguishable from a regular one.
	if model == modelDevTest && len(item.SavingsPlan) > 0 {
		return nil, fmt.Errorf("unexpected savings plan on a Dev/Test price")
	}

	records := []catalog.PricingRecord{record}
	for _, plan := range item.SavingsPlan {
		term, err := termOf(plan.Term)
		if err != nil {
			return nil, fmt.Errorf("savings plan: %w", err)
		}
		committed := record
		committed.PurchaseModel = modelCommitted
		committed.Price.Amount = plan.RetailPrice.String()
		committed.Dimensions = maps.Clone(record.Dimensions)
		committed.Dimensions["commitment_type"] = "savings_plan"
		committed.Dimensions["commitment_term"] = term
		records = append(records, committed)
	}
	return records, nil
}

// reservationRecord handles reserved instance rows.
//
// Azure reports unitOfMeasure "1 Hour" for them, but retailPrice is the total
// for one instance over the whole term. The amount is kept exactly as published
// and the billing unit states what it really covers.
//
// A reservation covers compute only, so no operating system is claimed: Windows
// licences are billed separately.
func reservationRecord(item priceItem, record catalog.PricingRecord) ([]catalog.PricingRecord, error) {
	term, err := termOf(item.ReservationTerm)
	if err != nil {
		return nil, fmt.Errorf("reservationTerm: %w", err)
	}
	if priority := priorityOf(item.SKUName); priority != "regular" {
		return nil, fmt.Errorf("unexpected %s reservation", priority)
	}

	record.PurchaseModel = modelReserved
	record.BillingUnit = strings.Replace(term, "_", "-", 1)
	record.Dimensions = map[string]string{
		"deployment":       deploymentOf(item.ProductName),
		"priority":         "regular",
		"commitment_type":  "reservation",
		"commitment_term":  term,
		"software_license": "not_included",
	}
	record.Attributes["price_basis"] = "total_for_term"
	return []catalog.PricingRecord{record}, nil
}

// termOf turns "1 Year" or "3 Years" into "1_year" or "3_year".
func termOf(raw string) (string, error) {
	m := termPattern.FindStringSubmatch(raw)
	if m == nil {
		return "", fmt.Errorf("unsupported term %q", raw)
	}
	return m[1] + "_year", nil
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
