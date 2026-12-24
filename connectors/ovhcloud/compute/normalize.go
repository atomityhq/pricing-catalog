package ovhcloudcompute

import (
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"

	"pricing-catalog/pkg/catalog"
)

const (
	providerName          = "ovhcloud"
	productName           = "OVHcloud Public Cloud Instances"
	regionGlobal          = "global"
	purchaseModelOnDemand = "on_demand"

	marketSubsidiary = "FR"
	marketCurrency   = "EUR"

	// priceScale is the fixed divisor for every price in the OVHcloud public
	// catalog. It is not derived from the per-addon precision field, which
	// varies and does not describe the scale.
	priceScale = 100_000_000

	productInstances          = "publiccloud-instance"
	productWindowsLicense     = "publiccloud-windows-vcore-license"
	productLocalStoragePrefix = "publiccloud-local-storage-"

	dimensionInstance     = "instance"
	dimensionLicense      = "license"
	dimensionLocalStorage = "local_storage"

	unitHour       = "hour"
	unitMonth      = "month"
	unitVCoreHour  = "vCore-hour"
	unitVCoreMonth = "vCore-month"
	unitGiBHour    = "GiB-hour"
	unitGiBMonth   = "GiB-month"

	billingModeHourly  = "hourly"
	billingModeMonthly = "monthly"

	deployment1AZ       = "1az"
	deployment3AZ       = "3az"
	deploymentLocalZone = "local_zone"

	kindInstance     = "instance"
	kindLicense      = "license"
	kindLocalStorage = "local_storage"
)

var (
	errUnexpectedMarket = errors.New("catalog is not the pinned FR/EUR market")
	errUnknownUnit      = errors.New("unknown billing unit")
	errNoScopeAddons    = errors.New("catalog contains no in-scope addons")
	errTimePhases       = errors.New("pricing rows span multiple phases")
	errInvalidTier      = errors.New("invalid pricing tier")
	errNoPricing        = errors.New("addon has no pricing rows")
	errNegativePrice    = errors.New("negative price")
	errInvalidPlanCode  = errors.New("unsupported plan code")
	errMissingField     = errors.New("missing required field")
	errBillingMismatch  = errors.New("plan code billing mode does not match price interval")
	errCommittedPrice   = errors.New("committed pricing is outside the on-demand connector scope")
	errPromotion        = errors.New("promotional pricing is not supported")
)

// suffixInfo describes the billing and deployment mode encoded in an OVHcloud
// instance plan code, e.g. "b3-16.consumption.LZ.EU" or
// "win-c2-7.monthly.postpaid".
type suffixInfo struct {
	flavor         string
	billingMode    string
	deploymentMode string
	localZoneScope string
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
	inScope := 0
	referenced := referencedAddons(payload.Addons)

	for _, item := range payload.Addons {
		kind, ok := classifyAddon(item)
		if !ok {
			continue
		}

		positive, err := inspectPrices(item.PlanCode, item.Pricings)
		if err != nil {
			return nil, err
		}
		inScope++
		_, referencedLocalStorage := referenced[item.PlanCode]
		if !positive && !(kind == kindLocalStorage && referencedLocalStorage) {
			// OVHcloud includes zero-priced placeholder SKUs (for example
			// not-yet-priced B4/C4/R4 flavors and unreferenced local-storage
			// generations). They are not published billable rates, so they
			// are not emitted. A zero-priced local-storage addon referenced by
			// a positive instance is an explicit free tier and is retained.
			continue
		}

		addonRecords, err := recordsForAddon(item, kind, sourceURL)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", item.PlanCode, err)
		}
		records = append(records, addonRecords...)
	}

	if inScope == 0 {
		return nil, errNoScopeAddons
	}
	if len(records) == 0 {
		return nil, errors.New("catalog contains no positive-priced in-scope addons")
	}

	catalog.SortRecords(records)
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

// classifyAddon maps an addon to the supported compute scope. Products are
// matched explicitly so unrelated Public Cloud services in the shared catalog
// (storage, bandwidth, snapshots, databases, ...) are never emitted.
func classifyAddon(item addon) (string, bool) {
	switch {
	case item.Product == productInstances:
		return kindInstance, true
	case item.Product == productWindowsLicense:
		return kindLicense, true
	case strings.HasPrefix(item.Product, productLocalStoragePrefix):
		return kindLocalStorage, true
	default:
		return "", false
	}
}

func inspectPrices(planCode string, rows []pricing) (bool, error) {
	if len(rows) == 0 {
		return false, fmt.Errorf("%s: %w", planCode, errNoPricing)
	}
	positive := false
	for _, row := range rows {
		if row.Price < 0 {
			return false, fmt.Errorf("%s: %w: %d", planCode, errNegativePrice, row.Price)
		}
		if row.Commitment != 0 {
			return false, fmt.Errorf("%s: %w: commitment=%d", planCode, errCommittedPrice, row.Commitment)
		}
		if len(row.Promotions) > 0 {
			return false, fmt.Errorf("%s: %w", planCode, errPromotion)
		}
		if row.Price > 0 {
			positive = true
		}
	}
	return positive, nil
}

func recordsForAddon(item addon, kind, sourceURL string) ([]catalog.PricingRecord, error) {
	if strings.TrimSpace(item.PlanCode) == "" {
		return nil, fmt.Errorf("%w: planCode", errMissingField)
	}
	if strings.TrimSpace(item.Product) == "" {
		return nil, fmt.Errorf("%w: product", errMissingField)
	}

	tiered := len(item.Pricings) > 1
	if tiered {
		if err := validateTiers(item.Pricings); err != nil {
			return nil, err
		}
	}

	info, err := resolveAddon(item, kind)
	if err != nil {
		return nil, err
	}

	records := make([]catalog.PricingRecord, 0, len(item.Pricings))
	regions := regionsFor(item)
	recordRegions := regions
	if len(recordRegions) == 0 {
		recordRegions = []string{regionGlobal}
	}
	for _, row := range item.Pricings {
		unit, err := billingUnit(info, row.IntervalUnit)
		if err != nil {
			return nil, err
		}

		billingMode, err := billingModeForInterval(row.IntervalUnit)
		if err != nil {
			return nil, err
		}
		if info.dimension == dimensionInstance && billingMode != info.billingMode {
			return nil, fmt.Errorf(
				"%w: plan code implies %s but intervalUnit is %q",
				errBillingMismatch, info.billingMode, row.IntervalUnit,
			)
		}

		amount, err := priceAmount(row.Price)
		if err != nil {
			return nil, err
		}

		tier, err := tierFor(row, tiered)
		if err != nil {
			return nil, err
		}

		for _, region := range recordRegions {
			records = append(records, catalog.PricingRecord{
				Provider:          providerName,
				Product:           productName,
				SKU:               item.PlanCode,
				ProviderProductID: item.Product,
				ProviderSKUID:     item.PlanCode,
				Region:            region,
				PurchaseModel:     purchaseModelOnDemand,
				BillingUnit:       unit,
				PricingDimension:  info.dimension,
				Dimensions:        dimensionsFor(item, info, billingMode),
				Price: catalog.Money{
					Amount:   amount,
					Currency: marketCurrency,
				},
				Tier:       tier,
				Source:     catalog.Source{Type: sourceType, URL: sourceURL},
				Attributes: attributesFor(item, info, row),
			})
		}
	}
	return records, nil
}

type addonInfo struct {
	kind            string
	dimension       string
	billingMode     string
	deploymentMode  string
	localZoneScope  string
	flavor          string
	series          string
	family          string
	operatingSystem string
	tags            []string
}

// referencedAddons collects the addon SKUs declared by positive-priced
// in-scope addons' addonFamilies. It lets the normalizer distinguish an
// explicit zero-priced tier (the free local-storage addon attached to many
// billable flavors) from unreferenced placeholder rows.
func referencedAddons(items []addon) map[string]struct{} {
	referenced := make(map[string]struct{})
	for _, item := range items {
		if _, ok := classifyAddon(item); !ok {
			continue
		}
		positive := false
		for _, row := range item.Pricings {
			if row.Price > 0 {
				positive = true
				break
			}
		}
		if !positive {
			continue
		}
		for _, sku := range optionalAddonSKUs(item) {
			referenced[sku] = struct{}{}
		}
	}
	return referenced
}

func resolveAddon(item addon, kind string) (addonInfo, error) {
	info := addonInfo{kind: kind, billingMode: billingModeHourly}
	if item.Blobs != nil {
		info.tags = append([]string(nil), item.Blobs.Tags...)
	}

	switch kind {
	case kindInstance:
		parsed, err := parseInstanceSuffix(item.PlanCode)
		if err != nil {
			return addonInfo{}, err
		}
		info.dimension = dimensionInstance
		info.billingMode = parsed.billingMode
		info.deploymentMode = parsed.deploymentMode
		info.localZoneScope = parsed.localZoneScope
		info.flavor = parsed.flavor
		info.series = seriesForFlavor(parsed.flavor)
		info.family = instanceFamily(item, info.series)
		info.operatingSystem = operatingSystemFor(item, parsed.flavor)

	case kindLicense:
		info.dimension = dimensionLicense
		info.operatingSystem = "windows"

	case kindLocalStorage:
		info.dimension = dimensionLocalStorage
		info.flavor = localStorageGeneration(item)

	default:
		return addonInfo{}, fmt.Errorf("unsupported addon kind %q", kind)
	}
	return info, nil
}

// parseInstanceSuffix extracts the flavor and trailing billing/deployment
// markers from a planCode. Plan codes always encode these modes in the suffix:
//
//	<flavor>.consumption
//	<flavor>.monthly.postpaid
//	<flavor>.consumption.3AZ
//	<flavor>.consumption.LZ.EU | .LZ.EUROZONE | .LZ.AF
func parseInstanceSuffix(planCode string) (suffixInfo, error) {
	remainder := planCode
	info := suffixInfo{deploymentMode: deployment1AZ}

	for _, localZone := range []string{"LZ.EUROZONE", "LZ.EU", "LZ.AF"} {
		suffix := "." + localZone
		if strings.HasSuffix(remainder, suffix) {
			info.deploymentMode = deploymentLocalZone
			info.localZoneScope = localZone
			remainder = strings.TrimSuffix(remainder, suffix)
			break
		}
	}

	if strings.HasSuffix(remainder, ".3AZ") {
		info.deploymentMode = deployment3AZ
		remainder = strings.TrimSuffix(remainder, ".3AZ")
	}

	switch {
	case strings.HasSuffix(remainder, ".consumption"):
		info.billingMode = billingModeHourly
		remainder = strings.TrimSuffix(remainder, ".consumption")
	case strings.HasSuffix(remainder, ".monthly.postpaid"):
		info.billingMode = billingModeMonthly
		remainder = strings.TrimSuffix(remainder, ".monthly.postpaid")
	default:
		return suffixInfo{}, fmt.Errorf("%w: %q does not end in a supported billing suffix", errInvalidPlanCode, planCode)
	}

	remainder = strings.TrimSpace(remainder)
	if remainder == "" || strings.Contains(remainder, ".") && !strings.HasPrefix(remainder, "metal.") {
		return suffixInfo{}, fmt.Errorf("%w: %q has no flavor", errInvalidPlanCode, planCode)
	}
	info.flavor = remainder
	return info, nil
}

// instanceFamily maps OVHcloud's commercial brick subtype onto the documented
// instance family names. Legacy addons that carry no subtype are classified
// only when their flavor-series prefix is unambiguous; otherwise the family is
// omitted rather than guessed.
func instanceFamily(item addon, series string) string {
	if item.Blobs != nil && item.Blobs.Commercial != nil {
		subtype := strings.ToLower(strings.TrimSpace(item.Blobs.Commercial.BrickSubtype))
		switch subtype {
		case "general-purpose":
			return "general_purpose"
		case "cpu":
			return "compute"
		case "ram":
			return "memory"
		case "iops":
			return "storage_optimized"
		case "discovery":
			return "discovery"
		case "metal":
			return "metal"
		}
		if strings.EqualFold(strings.TrimSpace(item.Blobs.Commercial.Brick), "gpu") {
			return "gpu"
		}
	}
	if item.Blobs != nil && item.Blobs.Technical != nil && item.Blobs.Technical.GPU != nil {
		return "gpu"
	}

	switch strings.ToLower(series) {
	case "b2", "b3", "b4":
		return "general_purpose"
	case "c2", "c3", "c4":
		return "compute"
	case "r2", "r3", "r4":
		return "memory"
	case "i1":
		return "storage_optimized"
	case "d2":
		return "discovery"
	case "bm", "metal":
		return "metal"
	default:
		return ""
	}
}

// seriesForFlavor derives the flavor-series prefix from a flavor name such as
// "win-c2-7", "b3-16" or "h100-380".
func seriesForFlavor(flavor string) string {
	name := flavor
	name = strings.TrimPrefix(name, "win-")
	if idx := strings.IndexAny(name, "-_"); idx > 0 {
		name = name[:idx]
	}
	name = strings.TrimPrefix(name, ".")
	return strings.ToLower(name)
}

// operatingSystemFor reads the OS family from the technical blob, falling back
// to the explicit win- prefix used by Windows flavor plan codes. If neither
// is present the OS is left unknown rather than guessed.
func operatingSystemFor(item addon, flavor string) string {
	if item.Blobs != nil && item.Blobs.Technical != nil && item.Blobs.Technical.OS != nil {
		if os := strings.ToLower(strings.TrimSpace(item.Blobs.Technical.OS.Family)); os != "" {
			return os
		}
	}
	if strings.HasPrefix(strings.ToLower(flavor), "win-") {
		return "windows"
	}
	return ""
}

func localStorageGeneration(item addon) string {
	plan := strings.ToLower(item.PlanCode)
	switch {
	case strings.Contains(plan, "gen3"):
		return "gen3"
	case strings.Contains(plan, "gen4"):
		return "gen4"
	case strings.Contains(plan, "free"):
		return "free"
	default:
		return ""
	}
}

// billingUnit maps the catalog row interval onto the canonical unit. Every
// supported addon is metered per hour or per month; the raw unit is retained
// in Attributes.
func billingUnit(info addonInfo, intervalUnit string) (string, error) {
	raw := strings.ToLower(strings.TrimSpace(intervalUnit))
	switch info.kind {
	case kindLicense:
		switch raw {
		case "hour":
			return unitVCoreHour, nil
		case "month":
			return unitVCoreMonth, nil
		default:
			return "", fmt.Errorf("%w: intervalUnit %q", errUnknownUnit, intervalUnit)
		}
	case kindLocalStorage:
		switch raw {
		case "hour":
			return unitGiBHour, nil
		case "month":
			return unitGiBMonth, nil
		default:
			return "", fmt.Errorf("%w: intervalUnit %q", errUnknownUnit, intervalUnit)
		}
	default:
		switch raw {
		case "hour":
			return unitHour, nil
		case "month":
			return unitMonth, nil
		default:
			return "", fmt.Errorf("%w: intervalUnit %q", errUnknownUnit, intervalUnit)
		}
	}
}

func billingModeForInterval(intervalUnit string) (string, error) {
	switch strings.ToLower(strings.TrimSpace(intervalUnit)) {
	case "hour":
		return billingModeHourly, nil
	case "month":
		return billingModeMonthly, nil
	default:
		return "", fmt.Errorf("%w: intervalUnit %q", errUnknownUnit, intervalUnit)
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
		if *row.Quantity.Min < 0 {
			return fmt.Errorf("%w: row %d has negative minimum quantity", errInvalidTier, i)
		}
		if row.Quantity.Max != nil && *row.Quantity.Max < *row.Quantity.Min {
			return fmt.Errorf("%w: row %d maximum quantity is below minimum", errInvalidTier, i)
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

func dimensionsFor(item addon, info addonInfo, billingMode string) map[string]string {
	dims := map[string]string{"billing_mode": billingMode}

	switch info.kind {
	case kindInstance:
		dims["flavor"] = info.flavor
		dims["flavor_series"] = info.series
		if info.family != "" {
			dims["instance_family"] = info.family
		}
		dims["deployment_mode"] = info.deploymentMode
		if info.localZoneScope != "" {
			dims["local_zone_scope"] = info.localZoneScope
		}
		if info.operatingSystem != "" {
			dims["operating_system"] = info.operatingSystem
		}
	case kindLicense:
		dims["operating_system"] = info.operatingSystem
		dims["license_model"] = "vcore"
	case kindLocalStorage:
		dims["storage_type"] = "local_storage"
		if info.flavor != "" {
			dims["storage_generation"] = info.flavor
		}
	}
	return dims
}

func attributesFor(item addon, info addonInfo, row pricing) map[string]string {
	attrs := map[string]string{
		"market":              marketSubsidiary,
		"price_is_net_of_vat": "true",
	}

	setIfNotEmpty(attrs, "invoice_name", item.InvoiceName)
	setIfNotEmpty(attrs, "pricing_type", item.PricingType)
	setIfNotEmpty(attrs, "pricing_strategy", row.Strategy)
	setIfNotEmpty(attrs, "pricing_mode", row.Mode)
	setIfNotEmpty(attrs, "interval_unit_raw", row.IntervalUnit)
	setIfNotEmpty(attrs, "addon_tags", strings.Join(sortedCopy(info.tags), ","))
	if addons := optionalAddonSKUs(item); len(addons) > 0 {
		attrs["optional_addon_skus"] = strings.Join(addons, ",")
	}

	if item.ConsumptionConfiguration != nil {
		setIfNotEmpty(attrs, "billing_strategy", item.ConsumptionConfiguration.BillingStrategy)
		setIfNotEmpty(attrs, "prorata_unit", item.ConsumptionConfiguration.ProrataUnit)
		setIfNotEmpty(attrs, "ping_end_policy", item.ConsumptionConfiguration.PingEndPolicy)
	}

	availableRegions := regionsFor(item)
	setIfNotEmpty(attrs, "available_regions", strings.Join(availableRegions, ","))

	if item.Blobs != nil && item.Blobs.Commercial != nil {
		commercial := item.Blobs.Commercial
		setIfNotEmpty(attrs, "commercial_name", commercial.Name)
		setIfNotEmpty(attrs, "commercial_brick", commercial.Brick)
		setIfNotEmpty(attrs, "commercial_brick_subtype", commercial.BrickSubtype)
		setIfNotEmpty(attrs, "price_unit_raw", commercial.Price.Unit)
		setIfNotEmpty(attrs, "price_interval_raw", commercial.Price.Interval)
	}

	if item.Blobs != nil && item.Blobs.Technical != nil {
		addTechnicalAttributes(attrs, item.Blobs.Technical)
	}

	return attrs
}

func optionalAddonSKUs(item addon) []string {
	seen := map[string]struct{}{}
	var codes []string
	for _, family := range item.AddonFamilies {
		for _, code := range family.Addons {
			code = strings.TrimSpace(code)
			if code == "" {
				continue
			}
			if _, ok := seen[code]; ok {
				continue
			}
			seen[code] = struct{}{}
			codes = append(codes, code)
		}
	}
	sort.Strings(codes)
	return codes
}

// regionsFor returns the catalog's unique applicable region codes, sorted for
// deterministic record ordering. Rows without a region configuration return
// nil and are emitted with the fallback canonical Region "global".
func regionsFor(item addon) []string {
	seen := make(map[string]struct{})
	var regions []string
	for _, config := range item.Configurations {
		if config.Name != "region" {
			continue
		}
		for _, region := range config.Values {
			trimmed := strings.TrimSpace(region)
			if trimmed == "" {
				continue
			}
			if _, ok := seen[trimmed]; ok {
				continue
			}
			seen[trimmed] = struct{}{}
			regions = append(regions, trimmed)
		}
	}
	sort.Strings(regions)
	return regions
}

func addTechnicalAttributes(attrs map[string]string, tech *technical) {
	setIfNotEmpty(attrs, "technical_name", tech.Name)
	if tech.OS != nil {
		setIfNotEmpty(attrs, "technical_os_family", tech.OS.Family)
	}
	if tech.CPU != nil {
		if tech.CPU.Cores > 0 {
			attrs["technical_cpu_cores"] = strconv.Itoa(tech.CPU.Cores)
		}
		if tech.CPU.Threads > 0 {
			attrs["technical_cpu_threads"] = strconv.Itoa(tech.CPU.Threads)
		}
		setIfNotEmpty(attrs, "technical_cpu_model", tech.CPU.Model)
		setIfNotEmpty(attrs, "technical_cpu_type", tech.CPU.Type)
		setIfNotEmpty(attrs, "technical_cpu_brand", tech.CPU.Brand)
		setIfNotEmpty(attrs, "technical_cpu_frequency_ghz", strings.TrimSpace(tech.CPU.Frequency.String()))
		setIfNotEmpty(attrs, "technical_cpu_max_frequency_ghz", strings.TrimSpace(tech.CPU.MaxFrequency.String()))
	}
	if tech.Memory != nil {
		setIfNotEmpty(attrs, "technical_memory_size", strings.TrimSpace(tech.Memory.Size.String()))
		setIfNotEmpty(attrs, "technical_memory_unit", tech.Memory.SizeUnit)
	}
	if tech.GPU != nil {
		setIfNotEmpty(attrs, "technical_gpu_model", tech.GPU.Model)
		if tech.GPU.Number > 0 {
			attrs["technical_gpu_count"] = strconv.Itoa(tech.GPU.Number)
		}
		if tech.GPU.Memory != nil {
			setIfNotEmpty(attrs, "technical_gpu_memory_size", strings.TrimSpace(tech.GPU.Memory.Size.String()))
			setIfNotEmpty(attrs, "technical_gpu_memory_interface", tech.GPU.Memory.Interface)
		}
	}
	if tech.Bandwidth != nil {
		setIfNotEmpty(attrs, "technical_bandwidth_level_mbps", tech.Bandwidth.Level.String())
		attrs["technical_bandwidth_unlimited"] = strconv.FormatBool(tech.Bandwidth.Unlimited)
		attrs["technical_bandwidth_guaranteed"] = strconv.FormatBool(tech.Bandwidth.Guaranteed)
	}
	if tech.VRack != nil {
		setIfNotEmpty(attrs, "technical_vrack_level_mbps", tech.VRack.Level.String())
		attrs["technical_vrack_unlimited"] = strconv.FormatBool(tech.VRack.Unlimited)
		attrs["technical_vrack_guaranteed"] = strconv.FormatBool(tech.VRack.Guaranteed)
	}
	if tech.Storage != nil {
		setIfNotEmpty(attrs, "technical_storage_raid", tech.Storage.Raid)
		if summary := disksSummary(tech.Storage.Disks); summary != "" {
			attrs["technical_storage_disks"] = summary
		}
	}
	if tech.NVMe != nil {
		if summary := disksSummary(tech.NVMe.Disks); summary != "" {
			attrs["technical_nvme_disks"] = summary
		}
	}
}

func disksSummary(disks []technicalDisk) string {
	if len(disks) == 0 {
		return ""
	}
	parts := make([]string, 0, len(disks))
	for _, disk := range disks {
		count := 1
		if disk.Number != nil && *disk.Number > 0 {
			count = *disk.Number
		}
		var bits []string
		bits = append(bits, fmt.Sprintf("%dx%sGB", count, strings.TrimSpace(disk.Capacity.String())))
		if technology := strings.TrimSpace(disk.Technology); technology != "" {
			bits = append(bits, technology)
		}
		if iface := strings.TrimSpace(disk.Interface); iface != "" {
			bits = append(bits, iface)
		}
		if iops := strings.TrimSpace(disk.IOPS.String()); iops != "" && iops != "0" {
			bits = append(bits, iops+"iops")
		}
		parts = append(parts, strings.Join(bits, " "))
	}
	return strings.Join(parts, ", ")
}

func sortedCopy(values []string) []string {
	out := append([]string(nil), values...)
	sort.Strings(out)
	return out
}

func setIfNotEmpty(target map[string]string, key, value string) {
	value = strings.TrimSpace(value)
	if value != "" {
		target[key] = value
	}
}
