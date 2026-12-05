package azurevirtualmachines

import (
	"context"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"time"

	"pricing-catalog/pkg/catalog"
)

const (
	providerName      = "azure"
	defaultSourceType = "azure_retail_prices"
	vmServiceName     = "Virtual Machines"
	vmFilter          = "serviceName eq 'Virtual Machines'"
)

// normalizeItems converts in-scope provider items into canonical records.
// Nothing is emitted for other Azure services, and no record is emitted from
// an item that cannot satisfy the canonical model.
func normalizeItems(ctx context.Context, items []sourceItem) ([]catalog.PricingRecord, error) {
	records := make([]catalog.PricingRecord, 0, len(items))

	for i, item := range items {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if !inScope(item) {
			continue
		}

		itemRecords, err := normalizeItem(item)
		if err != nil {
			return nil, fmt.Errorf("item %d (meterId %q, skuId %q): %w", i, item.MeterID, item.SKUID, err)
		}
		records = append(records, itemRecords...)
	}

	records, err := deduplicate(records)
	if err != nil {
		return nil, err
	}

	catalog.SortRecords(records)
	return records, nil
}

// inScope selects the Virtual Machines service. The HTTP query already
// restricts the feed; this check also protects reader-backed fixtures from
// unrelated services.
func inScope(item sourceItem) bool {
	return strings.EqualFold(strings.TrimSpace(item.ServiceName), vmServiceName)
}

func normalizeItem(item sourceItem) ([]catalog.PricingRecord, error) {
	product := strings.TrimSpace(item.ProductName)
	if product == "" {
		return nil, fmt.Errorf("missing productName")
	}

	sku, skuSource := canonicalSKU(item)
	if sku == "" {
		return nil, fmt.Errorf("missing armSkuName, skuName and meterName")
	}

	currency := strings.ToUpper(strings.TrimSpace(item.CurrencyCode))
	model, err := classifyPurchaseModel(item)
	if err != nil {
		return nil, err
	}

	effectiveFrom, err := parseEffectiveDate(item.EffectiveStartDate)
	if err != nil {
		return nil, fmt.Errorf("effectiveStartDate: %w", err)
	}
	effectiveTo, err := parseEffectiveDate(item.EffectiveEndDate)
	if err != nil {
		return nil, fmt.Errorf("effectiveEndDate: %w", err)
	}
	if effectiveFrom != nil && effectiveTo != nil && effectiveFrom.After(*effectiveTo) {
		return nil, fmt.Errorf("effectiveStartDate %s is after effectiveEndDate %s", item.EffectiveStartDate, item.EffectiveEndDate)
	}

	baseDimensions := buildDimensions(item)
	baseAttributes := buildAttributes(item)
	if skuSource != "" {
		baseAttributes["sku_source_field"] = skuSource
	}

	// BillingUnit always reflects the provider's unitOfMeasure so no raw unit
	// is lost. Reservations additionally carry an explicit price_semantics
	// attribute because their amount is a prepaid total, not a per-hour rate.
	billingUnit, err := normalizeBillingUnit(item.UnitOfMeasure)
	if err != nil {
		return nil, err
	}
	pricingDimension, priceSemantics := commitmentSemantics(model)

	if item.RetailPrice == "" {
		return nil, fmt.Errorf("missing retailPrice")
	}

	if model == "reserved" && strings.TrimSpace(item.ReservationTerm) == "" {
		return nil, fmt.Errorf("missing reservationTerm for Reservation meter")
	}
	commitment, termAttribute := commitmentForTerm(item, model)
	primary := primaryMeterValue(item.IsPrimaryMeterRegion)
	tier := buildTier(item.TierMinimumUnits)

	base := catalog.PricingRecord{
		Provider:          providerName,
		Product:           product,
		SKU:               sku,
		ProviderProductID: item.ProductID,
		ProviderSKUID:     providerSKU(item, model, currency, commitment, tier, primary),
		Region:            strings.TrimSpace(item.ArmRegionName),
		PurchaseModel:     model,
		BillingUnit:       billingUnit,
		PricingDimension:  pricingDimension,
		Dimensions:        cloneMap(baseDimensions),
		Price: catalog.Money{
			Amount:   string(item.RetailPrice),
			Currency: currency,
		},
		Tier:          tier,
		EffectiveFrom: effectiveFrom,
		EffectiveTo:   effectiveTo,
		Source:        sourceProvenance(),
		Attributes:    cloneMap(baseAttributes),
	}
	if termAttribute != "" {
		base.Dimensions["commitment_term"] = termAttribute
		base.Attributes["commitment_term"] = termAttribute
	}
	base.Attributes["price_semantics"] = priceSemantics
	base.Attributes["price_source_field"] = "retailPrice"
	if item.UnitPrice != "" {
		base.Attributes["unit_price"] = string(item.UnitPrice)
	}

	if err := validate(base); err != nil {
		return nil, err
	}

	records := []catalog.PricingRecord{base}

	// Savings-plan rates are nested in the parent consumption meter. Every
	// term becomes its own record while retaining the parent's product, SKU,
	// region and identifiers.
	for i, plan := range item.SavingsPlan {
		term := strings.TrimSpace(plan.Term)
		if term == "" {
			return nil, fmt.Errorf("savingsPlan[%d]: missing term", i)
		}
		if plan.RetailPrice == "" {
			return nil, fmt.Errorf("savingsPlan[%d] (%s): missing retailPrice", i, term)
		}

		planBillingUnit, err := normalizeBillingUnit(item.UnitOfMeasure)
		if err != nil {
			return nil, fmt.Errorf("savingsPlan[%d] (%s): %w", i, term, err)
		}

		planRecord := base
		planRecord.PurchaseModel = "savings_plan"
		planRecord.BillingUnit = planBillingUnit
		planRecord.PricingDimension = "usage"
		// The parent record's identity must not be reused for a different
		// price. The term and the savings-plan marker make the key distinct.
		planRecord.ProviderSKUID = providerSKU(item, "savings_plan", currency, term, tier, primary)
		planRecord.Price.Amount = string(plan.RetailPrice)
		planRecord.Dimensions = cloneMap(baseDimensions)
		planRecord.Attributes = cloneMap(baseAttributes)
		planRecord.Dimensions["commitment_term"] = term
		planRecord.Attributes["commitment_term"] = term
		planRecord.Attributes["price_semantics"] = "retail_price_per_hour_under_commitment"
		planRecord.Attributes["price_source_field"] = "savingsPlan.retailPrice"
		planRecord.Attributes["savings_plan_parent_sku_id"] = item.SKUID
		planRecord.Attributes["savings_plan_parent_meter_id"] = item.MeterID
		if plan.UnitPrice != "" {
			planRecord.Attributes["unit_price"] = string(plan.UnitPrice)
		}

		if err := validate(planRecord); err != nil {
			return nil, fmt.Errorf("savingsPlan[%d] (%s): %w", i, term, err)
		}
		records = append(records, planRecord)
	}

	return records, nil
}

func validate(record catalog.PricingRecord) error {
	if err := catalog.ValidateRecord(record); err != nil {
		return fmt.Errorf("invalid canonical record: %w", err)
	}
	// Currency is part of ProviderSKUID but not of RecordKey, so assert that
	// two currencies for the same meter cannot collapse into one key.
	if !strings.Contains(record.ProviderSKUID, record.Price.Currency) {
		return fmt.Errorf(
			"provider SKU identifier %q does not include currency %q",
			record.ProviderSKUID, record.Price.Currency,
		)
	}
	return nil
}

func canonicalSKU(item sourceItem) (string, string) {
	if value := strings.TrimSpace(item.ArmSkuName); value != "" {
		return value, "armSkuName"
	}
	if value := strings.TrimSpace(item.SKUName); value != "" {
		return value, "skuName"
	}
	return strings.TrimSpace(item.MeterName), "meterName"
}

// classifyPurchaseModel derives the commercial model from the verified
// provider `type` field and from meter metadata. Azure does not expose Spot as
// a distinct `type` value: Spot meters are Consumption meters whose meterName
// and skuName identify the Spot variant. Spot and Low Priority are therefore
// emitted as their own purchase models instead of being flattened into
// on-demand pricing.
func classifyPurchaseModel(item sourceItem) (string, error) {
	itemType := strings.ToLower(strings.TrimSpace(item.Type))
	variant := meterVariant(item)

	switch itemType {
	case "consumption":
		if variant != "" {
			return variant, nil
		}
		return "on_demand", nil
	case "devtestconsumption":
		if variant != "" {
			return "dev_test_" + variant, nil
		}
		return "dev_test", nil
	case "reservation":
		return "reserved", nil
	case "":
		return "", fmt.Errorf("missing type")
	default:
		// Unknown future meter types are represented instead of being
		// discarded or silently treated as pay-as-you-go.
		return "other", nil
	}
}

// meterVariant recognizes the provider's own meter labels. "Low Priority" is
// the legacy interruptible VM offering and is kept distinct from Spot.
func meterVariant(item sourceItem) string {
	labels := strings.ToLower(strings.TrimSpace(item.MeterName) + " " + strings.TrimSpace(item.SKUName))
	switch {
	case strings.Contains(labels, "spot"):
		return "spot"
	case strings.Contains(labels, "low priority"):
		return "low_priority"
	default:
		return ""
	}
}

func commitmentForTerm(item sourceItem, model string) (commitment, termAttribute string) {
	term := strings.TrimSpace(item.ReservationTerm)
	switch model {
	case "reserved":
		normalized := normalizeTerm(term)
		return "reservation:" + normalized, term
	case "savings_plan":
		return "savings_plan:" + normalizeTerm(term), term
	default:
		return "", ""
	}
}

func commitmentSemantics(model string) (pricingDimension, priceSemantics string) {
	if model == "reserved" {
		// Azure reports reservation prices as the total prepaid price for the
		// commitment term while still reporting unitOfMeasure "1 Hour". The
		// unit is preserved verbatim; the dimension and the explicit semantics
		// prevent consumers from reading the amount as an hourly rate.
		return "commitment", "upfront_total_for_commitment_term"
	}
	return "usage", "retail_price_per_billing_unit"
}

func normalizeTerm(term string) string {
	return strings.Join(strings.Fields(strings.ToLower(strings.TrimSpace(term))), "_")
}

func normalizeBillingUnit(unit string) (string, error) {
	trimmed := strings.TrimSpace(unit)
	if trimmed == "" {
		return "", fmt.Errorf("missing unitOfMeasure")
	}

	switch strings.ToLower(trimmed) {
	case "1 hour", "hour", "hours", "h":
		return "hour", nil
	case "1 minute", "minute", "minutes", "m":
		return "minute", nil
	case "1 day", "day", "days", "d":
		return "day", nil
	case "1 month", "month", "months", "mo":
		return "month", nil
	default:
		return strings.ToLower(trimmed), nil
	}
}

func buildTier(minimum decimal) *catalog.Tier {
	if minimum == "" || isZeroDecimal(string(minimum)) {
		return nil
	}
	// The API provides a minimum but no explicit exclusive upper bound for a
	// tier. Each tier record carries its own start; EndQuantity stays empty.
	return &catalog.Tier{StartQuantity: string(minimum)}
}

func parseEffectiveDate(raw string) (*time.Time, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, nil
	}
	parsed, err := time.Parse(time.RFC3339, raw)
	if err != nil {
		return nil, fmt.Errorf("invalid RFC3339 date %q: %w", raw, err)
	}
	utc := parsed.UTC()
	return &utc, nil
}

func detectOperatingSystem(item sourceItem) string {
	labels := strings.ToLower(item.ProductName + " " + item.SKUName + " " + item.MeterName)
	switch {
	case strings.Contains(labels, "windows"):
		return "windows"
	case strings.Contains(labels, "linux"):
		return "linux"
	default:
		// Absence of "Windows" is not evidence of Linux. Azure's VM product
		// names frequently omit the guest OS entirely.
		return ""
	}
}

func buildDimensions(item sourceItem) map[string]string {
	dims := make(map[string]string)
	set := func(key, value string) {
		if value = strings.TrimSpace(value); value != "" {
			dims[key] = value
		}
	}

	set("arm_sku_name", item.ArmSkuName)
	set("sku_name", item.SKUName)
	set("meter_name", item.MeterName)
	set("product_name", item.ProductName)
	set("location", item.Location)
	set("service_name", item.ServiceName)
	set("service_family", item.ServiceFamily)
	set("unit_of_measure", item.UnitOfMeasure)
	set("source_type", item.Type)
	set("tier_minimum_units", string(item.TierMinimumUnits))
	set("operating_system", detectOperatingSystem(item))
	set("meter_variant", meterVariant(item))
	if value, ok := boolValue(item.IsPrimaryMeterRegion); ok {
		dims["primary_meter_region"] = value
	}
	return dims
}

func buildAttributes(item sourceItem) map[string]string {
	attrs := make(map[string]string)
	set := func(key, value string) {
		if value = strings.TrimSpace(value); value != "" {
			attrs[key] = value
		}
	}

	set("product_id", item.ProductID)
	set("sku_id", item.SKUID)
	set("meter_id", item.MeterID)
	set("service_id", item.ServiceID)
	set("availability_id", dereference(item.AvailabilityID))
	set("arm_sku_name", item.ArmSkuName)
	set("sku_name", item.SKUName)
	set("meter_name", item.MeterName)
	set("product_name", item.ProductName)
	set("location", item.Location)
	set("service_family", item.ServiceFamily)
	set("unit_of_measure", item.UnitOfMeasure)
	set("source_type_field", item.Type)
	if value, ok := boolValue(item.IsPrimaryMeterRegion); ok {
		attrs["is_primary_meter_region"] = value
	}
	attrs["api_version"] = defaultAPIVersion
	return attrs
}

func sourceProvenance() catalog.Source {
	return catalog.Source{Type: defaultSourceType, URL: sourceURL}
}

func providerSKU(item sourceItem, model, currency, commitment string, tier *catalog.Tier, primary string) string {
	components := []string{
		item.ProductID,
		item.SKUID,
		item.MeterID,
		model,
		currency,
		commitment,
		primary,
		tierStart(tier),
	}
	for i, component := range components {
		components[i] = strings.ReplaceAll(component, "|", "%7C")
	}
	return strings.Join(components, "|")
}

func tierStart(tier *catalog.Tier) string {
	if tier == nil {
		return ""
	}
	return tier.StartQuantity
}

func primaryMeterValue(value *bool) string {
	if value == nil {
		return "unspecified"
	}
	return boolValueString(*value)
}

func boolValue(value *bool) (string, bool) {
	if value == nil {
		return "", false
	}
	return boolValueString(*value), true
}

func boolValueString(value bool) string {
	if value {
		return "true"
	}
	return "false"
}

func dereference(value *string) string {
	if value == nil {
		return ""
	}
	return *value
}

func cloneMap(src map[string]string) map[string]string {
	if len(src) == 0 {
		return nil
	}
	dst := make(map[string]string, len(src))
	for key, value := range src {
		dst[key] = value
	}
	return dst
}

// deduplicate removes byte-identical records produced by overlapping pages.
// Two records with the same canonical identity but different content are an
// error: silently keeping one would discard a price or a metadata change.
func deduplicate(records []catalog.PricingRecord) ([]catalog.PricingRecord, error) {
	if len(records) < 2 {
		return records, nil
	}

	ordered := slices.Clone(records)
	catalog.SortRecords(ordered)

	result := make([]catalog.PricingRecord, 0, len(ordered))
	for i, record := range ordered {
		if i > 0 && catalog.RecordKey(record) == catalog.RecordKey(ordered[i-1]) {
			if !reflect.DeepEqual(record, ordered[i-1]) {
				return nil, fmt.Errorf(
					"conflicting duplicate for canonical key %s",
					catalog.RecordKey(record),
				)
			}
			continue
		}
		result = append(result, record)
	}
	return result, nil
}
