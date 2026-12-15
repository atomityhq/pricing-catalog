package ovhcloudobjectstorage

import (
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"pricing-catalog/pkg/catalog"
)

const (
	providerName          = "ovhcloud"
	productName           = "OVHcloud Object Storage"
	regionGlobal          = "global"
	purchaseModelOnDemand = "on_demand"

	marketSubsidiary = "FR"
	marketCurrency   = "EUR"

	// priceScale is the fixed divisor for every price in the catalog. It is
	// not derived from the per-addon precision field, which varies and does
	// not describe the scale.
	priceScale = 100_000_000

	hoursPerMonth = 730
	daysPerMonth  = 30

	earlyDeletionFormula = "(minimum_hours - stored_hours) * storage_hourly_rate"

	dimensionStorage       = "storage"
	dimensionRetrieval     = "retrieval"
	dimensionEarlyDeletion = "early_deletion"
	dimensionDataTransfer  = "data_transfer"

	unitGiBHour = "GiB-hour"
	unitGiB     = "GiB"

	deployment1AZ       = "1az"
	deployment3AZ       = "3az"
	deploymentLocalZone = "local_zone"

	classStandard      = "standard"
	classHighPerf      = "high_performance"
	classInfrequent    = "infrequent_access"
	classActiveArchive = "active_archive"
	classColdArchive   = "cold_archive"

	retrievalGetObject = "get_object"
	retrievalRestore   = "restore"

	directionOut = "out"

	regionsOneAZ   = "gra,rbx,sbg,de,uk,waw,bhs,ca-east-tor,sgp,ap-southeast-syd,ap-south-mum"
	regionsThreeAZ = "eu-west-par,eu-south-mil"
	regionParis    = "eu-west-par"

	// Local Zones publish no S3 region codes, so their records omit the
	// available_regions attribute.
	localZoneLZ   = "LZ"
	localZoneLZEU = "LZ.EU"
	localZoneLZAF = "LZ.AF"
)

var (
	errUnexpectedMarket = errors.New("catalog is not the pinned FR/EUR market")
	errUnknownUnit      = errors.New("unknown billing unit")
	errNoScopeAddons    = errors.New("catalog contains no in-scope addons")
	errTimePhases       = errors.New("pricing rows span multiple phases")
	errInvalidTier      = errors.New("invalid pricing tier")
	errNoPricing        = errors.New("addon has no pricing rows")
	errNegativePrice    = errors.New("negative price")
)

// scopeEntry is the explicit allow list entry for one plan code. The class,
// deployment mode, minimum duration and region availability are not derivable
// from the payload, so they are stated once here and reviewed as data.
type scopeEntry struct {
	class         string
	deployment    string
	localZone     string
	minHours      int
	regions       string
	dimension     string
	derivedUnit   string
	retrievalType string
	direction     string
	sourceSKU     string
}

var scope = map[string]scopeEntry{
	// Storage.
	"storage-standard.consumption":         {class: classStandard, deployment: deployment1AZ, regions: regionsOneAZ, dimension: dimensionStorage},
	"storage-standard.consumption.LZ":      {class: classStandard, deployment: deploymentLocalZone, localZone: localZoneLZ, dimension: dimensionStorage},
	"storage-standard.consumption.LZ.EU":   {class: classStandard, deployment: deploymentLocalZone, localZone: localZoneLZEU, dimension: dimensionStorage},
	"storage-standard.consumption.LZ.AF":   {class: classStandard, deployment: deploymentLocalZone, localZone: localZoneLZAF, dimension: dimensionStorage},
	"storage-standard-3AZ.consumption":     {class: classStandard, deployment: deployment3AZ, regions: regionsThreeAZ, dimension: dimensionStorage},
	"storage-high-perf.consumption":        {class: classHighPerf, deployment: deployment1AZ, regions: regionsOneAZ, dimension: dimensionStorage},
	"storage-standard-ia.consumption":      {class: classInfrequent, deployment: deployment1AZ, minHours: 730, regions: regionsOneAZ, dimension: dimensionStorage},
	"storage-standard-ia-3AZ.consumption":  {class: classInfrequent, deployment: deployment3AZ, minHours: 730, regions: regionsThreeAZ, dimension: dimensionStorage},
	"storage-glacier-ir-3AZ.consumption":   {class: classActiveArchive, deployment: deployment3AZ, minHours: 2190, regions: regionsThreeAZ, dimension: dimensionStorage},
	"storage-deep-archive-3AZ.consumption": {class: classColdArchive, deployment: deployment3AZ, minHours: 4380, regions: regionParis, dimension: dimensionStorage},

	// Retrieval and restore.
	"retrieval_storage-standard-ia.consumption":     {class: classInfrequent, deployment: deployment1AZ, minHours: 730, regions: regionsOneAZ, dimension: dimensionRetrieval, retrievalType: retrievalGetObject},
	"retrieval_storage-standard-ia-3AZ.consumption": {class: classInfrequent, deployment: deployment3AZ, minHours: 730, regions: regionsThreeAZ, dimension: dimensionRetrieval, retrievalType: retrievalGetObject},
	"retrieval_storage-glacier-ir-3AZ.consumption":  {class: classActiveArchive, deployment: deployment3AZ, minHours: 2190, regions: regionsThreeAZ, dimension: dimensionRetrieval, retrievalType: retrievalGetObject},
	"deep-archive-restore-3AZ.consumption":          {class: classColdArchive, deployment: deployment3AZ, minHours: 4380, regions: regionParis, dimension: dimensionRetrieval, retrievalType: retrievalRestore},

	// Minimum-duration charges. The catalog publishes these without a unit;
	// the unit is derived from the documented charge formula.
	"earlydelete_storage-standard-ia.consumption":      {class: classInfrequent, deployment: deployment1AZ, minHours: 730, regions: regionsOneAZ, dimension: dimensionEarlyDeletion, derivedUnit: unitGiBHour, sourceSKU: "storage-standard-ia.consumption"},
	"earlydelete_storage-standard-ia-3AZ.consumption":  {class: classInfrequent, deployment: deployment3AZ, minHours: 730, regions: regionsThreeAZ, dimension: dimensionEarlyDeletion, derivedUnit: unitGiBHour, sourceSKU: "storage-standard-ia-3AZ.consumption"},
	"earlydelete_storage-glacier-ir-3AZ.consumption":   {class: classActiveArchive, deployment: deployment3AZ, minHours: 2190, regions: regionsThreeAZ, dimension: dimensionEarlyDeletion, derivedUnit: unitGiBHour, sourceSKU: "storage-glacier-ir-3AZ.consumption"},
	"earlydelete_storage-deep-archive-3AZ.consumption": {class: classColdArchive, deployment: deployment3AZ, minHours: 4380, regions: regionParis, dimension: dimensionEarlyDeletion, derivedUnit: unitGiBHour, sourceSKU: "storage-deep-archive-3AZ.consumption"},

	// Outgoing traffic. Ingress, internal traffic and unitless archive
	// aliases are intentionally absent.
	"bandwidth_storage-standard_out.consumption":        {class: classStandard, deployment: deployment1AZ, regions: regionsOneAZ, dimension: dimensionDataTransfer, direction: directionOut},
	"bandwidth_storage-standard-3AZ_out.consumption":    {class: classStandard, deployment: deployment3AZ, regions: regionsThreeAZ, dimension: dimensionDataTransfer, direction: directionOut},
	"bandwidth_storage-standard-ia_out.consumption":     {class: classInfrequent, deployment: deployment1AZ, regions: regionsOneAZ, dimension: dimensionDataTransfer, direction: directionOut},
	"bandwidth_storage-standard-ia-3AZ_out.consumption": {class: classInfrequent, deployment: deployment3AZ, regions: regionsThreeAZ, dimension: dimensionDataTransfer, direction: directionOut},
	"bandwidth_storage-high-perf_out.consumption":       {class: classHighPerf, deployment: deployment1AZ, regions: regionsOneAZ, dimension: dimensionDataTransfer, direction: directionOut},
	"bandwidth_storage-glacier-ir-3AZ_out.consumption":  {class: classActiveArchive, deployment: deployment3AZ, regions: regionsThreeAZ, dimension: dimensionDataTransfer, direction: directionOut},
	"bandwidth_storage-standard_out.consumption.LZ":     {class: classStandard, deployment: deploymentLocalZone, localZone: localZoneLZ, dimension: dimensionDataTransfer, direction: directionOut},
	"bandwidth_storage-standard_out.consumption.LZ.EU":  {class: classStandard, deployment: deploymentLocalZone, localZone: localZoneLZEU, dimension: dimensionDataTransfer, direction: directionOut},
	"bandwidth_storage-standard_out.consumption.LZ.AF":  {class: classStandard, deployment: deploymentLocalZone, localZone: localZoneLZAF, dimension: dimensionDataTransfer, direction: directionOut},
}

// normalize turns a captured catalog payload into canonical pricing records.
func normalize(data []byte, sourceURL string) ([]catalog.PricingRecord, error) {
	var payload catalogFile
	if err := json.Unmarshal(data, &payload); err != nil {
		return nil, fmt.Errorf("decode catalog payload: %w", err)
	}
	if err := validateMarket(payload.Locale); err != nil {
		return nil, err
	}
	if len(payload.Addons) == 0 {
		return nil, errors.New("catalog contains no addons")
	}

	records := make([]catalog.PricingRecord, 0, 32)
	found := make(map[string]struct{}, len(scope))

	for _, item := range payload.Addons {
		entry, ok := scope[item.PlanCode]
		if !ok {
			continue
		}
		found[item.PlanCode] = struct{}{}

		addonRecords, err := recordsForAddon(item, entry, sourceURL)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", item.PlanCode, err)
		}
		records = append(records, addonRecords...)
	}

	// A payload that contains none of the allow-listed addons is a misread
	// payload, not a catalog with missing SKUs. Individual absent SKUs are
	// tolerated so a provider deprecation degrades one price rather than the
	// whole refresh; completeness is enforced by the tests instead.
	if len(found) == 0 {
		return nil, errNoScopeAddons
	}
	return records, nil
}

func validateMarket(locale catalogLocale) error {
	if locale.Subsidiary != marketSubsidiary || locale.CurrencyCode != marketCurrency {
		return fmt.Errorf(
			"%w: subsidiary=%q currency=%q, want %q/%q",
			errUnexpectedMarket,
			locale.Subsidiary,
			locale.CurrencyCode,
			marketSubsidiary,
			marketCurrency,
		)
	}
	return nil
}

func recordsForAddon(item addon, entry scopeEntry, sourceURL string) ([]catalog.PricingRecord, error) {
	if len(item.Pricings) == 0 {
		return nil, errNoPricing
	}

	tiered := len(item.Pricings) > 1
	if tiered {
		if err := validateTiers(item.Pricings); err != nil {
			return nil, err
		}
	}

	unit, err := billingUnit(entry, item.Blobs.Commercial.Price.Unit)
	if err != nil {
		return nil, err
	}

	records := make([]catalog.PricingRecord, 0, len(item.Pricings))
	for _, row := range item.Pricings {
		amount, err := priceAmount(row.Price)
		if err != nil {
			return nil, err
		}

		tier, err := tierFor(row, tiered)
		if err != nil {
			return nil, err
		}

		records = append(records, catalog.PricingRecord{
			Provider:          providerName,
			Product:           productName,
			SKU:               item.PlanCode,
			ProviderProductID: item.Product,
			ProviderSKUID:     item.PlanCode,
			Region:            regionGlobal,
			PurchaseModel:     purchaseModelOnDemand,
			BillingUnit:       unit,
			PricingDimension:  entry.dimension,
			Dimensions:        dimensionsFor(entry),
			Price: catalog.Money{
				Amount:   amount,
				Currency: marketCurrency,
			},
			Tier:       tier,
			Source:     catalog.Source{Type: sourceType, URL: sourceURL},
			Attributes: attributesFor(item, entry, row),
		})
	}
	return records, nil
}

// billingUnit maps the raw provider unit onto the canonical unit. Early
// deletion is the one exception: the catalog omits the unit, so the derived
// unit from the allow list is used.
func billingUnit(entry scopeEntry, raw string) (string, error) {
	if entry.derivedUnit != "" {
		return entry.derivedUnit, nil
	}

	switch raw {
	case "GiB*h":
		return unitGiBHour, nil
	case "GiB":
		return unitGiB, nil
	default:
		return "", fmt.Errorf("%w: %q", errUnknownUnit, raw)
	}
}

// priceAmount renders price/1e8 as an exact decimal string.
func priceAmount(raw int64) (string, error) {
	if raw < 0 {
		return "", fmt.Errorf("%w: %d", errNegativePrice, raw)
	}
	if raw == 0 {
		return "0", nil
	}

	whole := raw / priceScale
	fraction := raw % priceScale
	if fraction == 0 {
		return strconv.FormatInt(whole, 10), nil
	}

	digits := strings.TrimRight(fmt.Sprintf("%08d", fraction), "0")
	if whole == 0 {
		return "0." + digits, nil
	}
	return strconv.FormatInt(whole, 10) + "." + digits, nil
}

func validateTiers(rows []pricing) error {
	phase := rows[0].Phase
	for i, row := range rows {
		if row.Phase != phase {
			return fmt.Errorf("%w: row %d has phase %d, want %d", errTimePhases, i, row.Phase, phase)
		}
		if row.Quantity.Min == nil {
			return fmt.Errorf("%w: row %d has no minimum quantity", errInvalidTier, i)
		}
	}

	for i := 1; i < len(rows); i++ {
		previous := rows[i-1]
		if previous.Quantity.Max == nil {
			return fmt.Errorf("%w: row %d is open-ended but not last", errInvalidTier, i-1)
		}
		if *rows[i].Quantity.Min != *previous.Quantity.Max+1 {
			return fmt.Errorf("%w: gap between rows %d and %d", errInvalidTier, i-1, i)
		}
	}
	return nil
}

func tierFor(row pricing, tiered bool) (*catalog.Tier, error) {
	if !tiered {
		return nil, nil
	}
	if row.Quantity.Min == nil {
		return nil, fmt.Errorf("%w: missing minimum quantity", errInvalidTier)
	}

	tier := &catalog.Tier{StartQuantity: strconv.FormatInt(*row.Quantity.Min, 10)}
	if row.Quantity.Max != nil {
		tier.EndQuantity = strconv.FormatInt(*row.Quantity.Max, 10)
	}
	return tier, nil
}

func dimensionsFor(entry scopeEntry) map[string]string {
	dimensions := map[string]string{
		"storage_class":   entry.class,
		"deployment_mode": entry.deployment,
	}
	if entry.localZone != "" {
		dimensions["local_zone_scope"] = entry.localZone
	}
	if entry.retrievalType != "" {
		dimensions["retrieval_type"] = entry.retrievalType
	}
	if entry.direction != "" {
		dimensions["direction"] = entry.direction
	}
	return dimensions
}

func attributesFor(item addon, entry scopeEntry, row pricing) map[string]string {
	attributes := map[string]string{
		"market":              marketSubsidiary,
		"price_is_net_of_vat": "true",
	}

	setIfNotEmpty(attributes, "invoice_name", item.InvoiceName)
	setIfNotEmpty(attributes, "commercial_name", item.Blobs.Commercial.Name)
	setIfNotEmpty(attributes, "brick_subtype", item.Blobs.Commercial.BrickSubtype)
	setIfNotEmpty(attributes, "price_unit_raw", item.Blobs.Commercial.Price.Unit)
	setIfNotEmpty(attributes, "price_interval_raw", item.Blobs.Commercial.Price.Interval)
	setIfNotEmpty(attributes, "billing_strategy", item.ConsumptionConfiguration.BillingStrategy)
	setIfNotEmpty(attributes, "prorata_unit", item.ConsumptionConfiguration.ProrataUnit)
	setIfNotEmpty(attributes, "pricing_strategy", row.Strategy)
	setIfNotEmpty(attributes, "pricing_mode", row.Mode)
	setIfNotEmpty(attributes, "available_regions", entry.regions)

	if entry.minHours > 0 && entry.dimension != dimensionDataTransfer {
		attributes["minimum_storage_duration_hours"] = strconv.Itoa(entry.minHours)
		attributes["minimum_storage_duration_days"] = strconv.Itoa(daysForHours(entry.minHours))
	}
	if entry.dimension == dimensionEarlyDeletion {
		attributes["source_storage_sku"] = entry.sourceSKU
		attributes["early_deletion_formula"] = earlyDeletionFormula
	}
	return attributes
}

func daysForHours(hours int) int {
	return hours / hoursPerMonth * daysPerMonth
}

func setIfNotEmpty(target map[string]string, key, value string) {
	if value != "" {
		target[key] = value
	}
}
