package gcpmemorystore

import (
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"pricing-catalog/pkg/catalog"
)

// ErrNotImplemented marks conversion logic that still has to be written.
//
// Every stub in this file returns it, so a half-finished connector fails
// loudly instead of emitting plausible-looking records with the wrong price or
// the wrong dimension. The TestCandidate_* tests skip while it is returned and
// run for real once the logic is in place.
var ErrNotImplemented = errors.New("not implemented")

func notImplemented(fn string) error {
	return fmt.Errorf("%s: %w", fn, ErrNotImplemented)
}

// normalize filters the raw SKU stream down to this connector's scope and
// turns every in-scope SKU into canonical PricingRecord values.
func normalize(skus []gcpSKU) ([]catalog.PricingRecord, error) {
	var records []catalog.PricingRecord

	for _, sku := range skus {
		inScope, err := isSupportedScope(sku)
		if err != nil {
			return nil, fmt.Errorf("sku %q: scope filter: %w", sku.SKUID, err)
		}
		if !inScope {
			continue
		}

		skuRecords, err := normalizeSKU(sku)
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

// normalizeSKU unrolls one SKU across its pricing expressions, quantity tiers
// and regions into canonical PricingRecord values.
//
// The unrolling itself is generic and complete; everything provider-specific
// is delegated to the conversion functions below.
func normalizeSKU(sku gcpSKU) ([]catalog.PricingRecord, error) {
	if strings.TrimSpace(sku.SKUID) == "" {
		return nil, fmt.Errorf("missing skuId")
	}
	if len(sku.PricingInfo) == 0 {
		return nil, fmt.Errorf("missing pricingInfo")
	}

	product, err := resolveProduct(sku)
	if err != nil {
		return nil, fmt.Errorf("resolve product: %w", err)
	}

	purchaseModel, err := resolvePurchaseModel(sku)
	if err != nil {
		return nil, fmt.Errorf("resolve purchase model: %w", err)
	}

	pricingDimension, err := resolvePricingDimension(sku)
	if err != nil {
		return nil, fmt.Errorf("resolve pricing dimension: %w", err)
	}

	baseDimensions, err := extractDimensions(sku)
	if err != nil {
		return nil, fmt.Errorf("extract dimensions: %w", err)
	}

	regions := extractRegions(sku)
	productID := providerProductID(sku)
	source := catalog.Source{Type: defaultSourceType, URL: sourceURL(sku)}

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

		billingUnit, err := normalizeBillingUnit(expr.UsageUnit)
		if err != nil {
			return nil, fmt.Errorf("normalize billing unit: %w", err)
		}

		if len(expr.TieredRates) == 0 {
			return nil, fmt.Errorf("pricingExpression has no tieredRates")
		}

		for i, rate := range expr.TieredRates {
			amount, err := formatPrice(rate.UnitPrice)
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
					ProviderProductID: productID,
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
					Source:        source,
					Attributes:    buildAttributes(sku, pInfo),
				})
			}
		}
	}

	return out, nil
}

// ---------------------------------------------------------------------------
// Conversion stubs.
//
// These seven functions are the whole provider-specific mapping. They are
// deliberately left unwritten: every one of them returns ErrNotImplemented.
// Read TASK.md, the Memorystore pricing pages and DESIGN.md, then replace the
// bodies. Keep the signatures or adjust the call sites in normalizeSKU as you
// go; the TestCandidate_* tests in normalize_test.go define what each function
// has to return.
// ---------------------------------------------------------------------------

// isSupportedScope reports whether a SKU belongs to this connector's scope.
//
// The fixture in testdata/source.json deliberately mixes the kinds of SKU the
// three Memorystore services publish, so the rule gets exercised against all
// of them: instance capacity ("Redis Capacity Basic M1 ..."), read-replica
// nodes, Valkey node types, Memcached vCPU and RAM charges, Redis Cluster AOF
// storage and network data transfer, plus one SKU from an unrelated service.
//
// Decide from TASK.md and the pricing pages which of those are in scope, keep
// the rule narrow, and explain the boundary in DESIGN.md. normalize already
// fails loudly when a filter leaves nothing behind.
func isSupportedScope(sku gcpSKU) (bool, error) {
	serviceID := providerProductID(sku)
	if serviceID != "" {
		switch serviceID {
		case redisServiceID, valkeyServiceID, memcachedServiceID:
		default:
			return false, nil
		}
	} else if !strings.Contains(strings.ToLower(sku.Category.ServiceDisplayName), "memorystore") {
		return false, nil
	}

	desc := strings.ToLower(sku.Description)
	if strings.Contains(desc, "network data transfer") || strings.Contains(desc, "network transfer") {
		return false, nil
	}

	dim, err := resolvePricingDimension(sku)
	if err != nil {
		return false, nil
	}

	switch dim {
	case "capacity", "node", "vcpu", "memory", "aof_storage", "backup_storage":
		return true, nil
	default:
		return false, nil
	}
}

// resolveProduct returns the canonical product name for a SKU.
//
// One product per engine (Memorystore for Redis / Valkey / Memcached) keeps
// consumers able to query by engine; a SKU whose engine cannot be identified
// should be an error rather than a guess.
func resolveProduct(sku gcpSKU) (string, error) {
	engine, err := resolveEngine(sku)
	if err != nil {
		return "", err
	}

	switch engine {
	case "redis":
		return "Memorystore for Redis", nil
	case "valkey":
		return "Memorystore for Valkey", nil
	case "memcached":
		return "Memorystore for Memcached", nil
	default:
		return "", fmt.Errorf("unsupported Memorystore engine %q", engine)
	}
}

// resolvePurchaseModel returns the canonical purchase model for a SKU:
// "on_demand" for pay-as-you-go usage, "committed" for committed use.
//
// GCP publishes committed use discounts as separate SKUs whose
// category.usageType is Commit1Yr / Commit3Yr (the description also carries a
// "Commitment v1:" / "Commitment v3:" prefix). The term itself belongs in the
// dimensions returned by extractDimensions, not in this field.
func resolvePurchaseModel(sku gcpSKU) (string, error) {
	usage := strings.ToLower(strings.TrimSpace(sku.Category.UsageType))
	desc := strings.ToLower(strings.TrimSpace(sku.Description))

	if strings.HasPrefix(usage, "commit") || strings.HasPrefix(desc, "commitment ") {
		return "committed", nil
	}
	return "on_demand", nil
}

// resolvePricingDimension returns the primary thing being priced by a SKU,
// for example the provisioned capacity of a Redis instance, a Valkey node, or
// a Memcached vCPU or memory charge.
func resolvePricingDimension(sku gcpSKU) (string, error) {
	engine, err := resolveEngine(sku)
	if err != nil {
		return "", err
	}

	desc := strings.ToLower(sku.Description)
	if charge := extractCharge(desc); charge != "" {
		return charge, nil
	}

	switch engine {
	case "redis":
		if strings.Contains(desc, "read replica") || hasWordToken(desc, "node") {
			return "node", nil
		}
		if strings.Contains(desc, "capacity") {
			return "capacity", nil
		}
	case "valkey":
		if extractValkeyNodeType(desc) != "" || strings.TrimSpace(firstPricingUnit(sku)) == "h" {
			return "node", nil
		}
	case "memcached":
		if hasWordToken(desc, "core") || hasWordToken(desc, "vcpu") {
			return "vcpu", nil
		}
		if hasWordToken(desc, "ram") || hasWordToken(desc, "memory") {
			return "memory", nil
		}
	}

	return "", fmt.Errorf("cannot resolve pricing dimension for SKU %q (%q)", sku.SKUID, sku.Description)
}

// extractDimensions returns the additional commercially meaningful dimensions
// of a SKU. These are the distinctions the canonical schema has no first-class
// field for, and they are what keeps Basic M2, Standard M2 and a 3-year
// committed Standard M2 from collapsing into one record.
//
// Proposed vocabulary (pinned by the tests; if you choose different keys,
// change the tests and DESIGN.md together):
//
//	engine              redis | valkey | memcached
//	service_tier        basic | standard            (Redis instances)
//	capacity_tier       M1 ... M5                   (Redis instances)
//	node_type           e.g. highmem-medium         (Valkey)
//	billing_basis       capacity | node | vcpu | memory
//	replicas            enabled                     (only when read replicas are billed per node)
//	commitment_term     1_year | 3_year             (only for committed SKUs)
//	charge              e.g. aof_storage, backup_storage, network_transfer
//
// Return an empty map rather than nil when a SKU carries no extra dimension.
func extractDimensions(sku gcpSKU) (map[string]string, error) {
	engine, err := resolveEngine(sku)
	if err != nil {
		return nil, err
	}

	dims := map[string]string{
		"engine": engine,
	}
	desc := strings.ToLower(sku.Description)

	if charge := extractCharge(desc); charge != "" {
		dims["charge"] = charge
	} else {
		switch engine {
		case "redis":
			switch {
			case hasWordToken(desc, "basic"):
				dims["service_tier"] = "basic"
			case hasWordToken(desc, "standard"):
				dims["service_tier"] = "standard"
			}

			if tier := extractCapacityTier(desc); tier != "" {
				dims["capacity_tier"] = tier
			}

			switch {
			case strings.Contains(desc, "read replica") || hasWordToken(desc, "node"):
				dims["billing_basis"] = "node"
				if strings.Contains(desc, "read replica") {
					dims["replicas"] = "enabled"
				}
			case strings.Contains(desc, "capacity"):
				dims["billing_basis"] = "capacity"
			}
		case "valkey":
			if nodeType := extractValkeyNodeType(desc); nodeType != "" {
				dims["node_type"] = nodeType
			}
			dims["billing_basis"] = "node"
		case "memcached":
			switch {
			case hasWordToken(desc, "core") || hasWordToken(desc, "vcpu"):
				dims["billing_basis"] = "vcpu"
			case hasWordToken(desc, "ram") || hasWordToken(desc, "memory"):
				dims["billing_basis"] = "memory"
			}
		}
	}

	switch strings.ToLower(strings.TrimSpace(sku.Category.UsageType)) {
	case "commit1yr":
		dims["commitment_term"] = "1_year"
	case "commit3yr":
		dims["commitment_term"] = "3_year"
	case "commit1mo":
		dims["commitment_term"] = "1_month"
	default:
		switch {
		case strings.HasPrefix(desc, "commitment v1:"):
			dims["commitment_term"] = "1_year"
		case strings.HasPrefix(desc, "commitment v3:"):
			dims["commitment_term"] = "3_year"
		}
	}

	return dims, nil
}

// resolveEngine determines the Memorystore engine ("redis", "valkey", or
// "memcached") from the SKU's Cloud Billing service ID, display name, or description.
func resolveEngine(sku gcpSKU) (string, error) {
	switch providerProductID(sku) {
	case redisServiceID:
		return "redis", nil
	case valkeyServiceID:
		return "valkey", nil
	case memcachedServiceID:
		return "memcached", nil
	}

	display := strings.ToLower(sku.Category.ServiceDisplayName)
	desc := strings.ToLower(sku.Description)
	for _, candidate := range []string{display, desc} {
		switch {
		case strings.Contains(candidate, "redis"):
			return "redis", nil
		case strings.Contains(candidate, "valkey"):
			return "valkey", nil
		case strings.Contains(candidate, "memcached"):
			return "memcached", nil
		}
	}

	return "", fmt.Errorf("cannot identify Memorystore engine for SKU %q (%q)", sku.SKUID, sku.Description)
}

func extractCharge(desc string) string {
	switch {
	case strings.Contains(desc, "aof storage"):
		return "aof_storage"
	case strings.Contains(desc, "backup"):
		return "backup_storage"
	case strings.Contains(desc, "network data transfer"):
		return "network_transfer"
	default:
		return ""
	}
}

func extractCapacityTier(desc string) string {
	for _, tier := range []string{"m1", "m2", "m3", "m4", "m5"} {
		if hasWordToken(desc, tier) {
			return strings.ToUpper(tier)
		}
	}
	return ""
}

func extractValkeyNodeType(desc string) string {
	const prefix = "memorystore for valkey:"
	idx := strings.Index(desc, prefix)
	if idx < 0 {
		return ""
	}
	rest := strings.Fields(desc[idx+len(prefix):])
	if len(rest) == 0 {
		return ""
	}
	candidate := strings.Trim(rest[0], ":,.")
	if strings.Contains(candidate, "-") {
		return candidate
	}
	return ""
}

func firstPricingUnit(sku gcpSKU) string {
	if len(sku.PricingInfo) == 0 {
		return ""
	}
	return sku.PricingInfo[0].PricingExpression.UsageUnit
}

func hasWordToken(s, token string) bool {
	for _, word := range strings.FieldsFunc(s, func(r rune) bool {
		return !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9')
	}) {
		if word == token {
			return true
		}
	}
	return false
}

// normalizeBillingUnit converts a GCP usageUnit code into a canonical billing
// unit name, for example "GiBy.h" to "GiB-hour" and "h" to "hour".
//
// Units this connector does not recognize must be preserved verbatim rather
// than dropped, and an empty unit maps to "unit".
func normalizeBillingUnit(unit string) (string, error) {
	trimmed := strings.TrimSpace(unit)
	switch trimmed {
	case "":
		return "unit", nil
	case "GiBy.h":
		return "GiB-hour", nil
	case "h":
		return "hour", nil
	case "GBy.h":
		return "GB-hour", nil
	case "GiBy":
		return "GiB", nil
	case "GiBy.mo":
		return "GiB-month", nil
	default:
		return trimmed, nil
	}
}

// formatPrice converts a GCP Money value (integer units plus nanos, 10^-9) into
// an exact decimal string. No float64 anywhere: catalog prices must not pick up
// binary rounding.
//
// Proposed rule (pinned by the tests): expand nanos to exactly nine decimal
// places, trim trailing zeros, then pad to a minimum of four decimal places.
// For example 0 units + 49000000 nanos is "0.0490", 0 + 547950 is
// "0.00054795", and 1 + 627400000 is "1.6274". Negative units or nanos outside
// 0..999999999 are errors.
func formatPrice(m gcpMoney) (string, error) {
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

	frac := strings.TrimRight(fmt.Sprintf("%09d", m.Nanos), "0")
	if len(frac) < 4 {
		frac += strings.Repeat("0", 4-len(frac))
	}

	return fmt.Sprintf("%d.%s", units, frac), nil
}

// ---------------------------------------------------------------------------
// Generic helpers. These are complete and do not need to change.
// ---------------------------------------------------------------------------

// extractRegions returns the deduplicated, lowercased regions a SKU is
// available in, falling back to geoTaxonomy.regions and then to "global".
func extractRegions(sku gcpSKU) []string {
	rawRegions := sku.ServiceRegions
	if len(rawRegions) == 0 && len(sku.GeoTaxonomy.Regions) > 0 {
		rawRegions = sku.GeoTaxonomy.Regions
	}
	if len(rawRegions) == 0 {
		return []string{"global"}
	}

	seen := make(map[string]struct{}, len(rawRegions))
	result := make([]string, 0, len(rawRegions))
	for _, region := range rawRegions {
		normalized := strings.ToLower(strings.TrimSpace(region))
		if normalized == "" {
			continue
		}
		if _, exists := seen[normalized]; exists {
			continue
		}
		seen[normalized] = struct{}{}
		result = append(result, normalized)
	}

	if len(result) == 0 {
		return []string{"global"}
	}
	return result
}

// providerProductID recovers the Cloud Billing service identifier
// ("services/...") a SKU belongs to from its resource name.
func providerProductID(sku gcpSKU) string {
	name := strings.TrimSpace(sku.Name)
	if idx := strings.Index(name, "/skus/"); idx > 0 {
		return name[:idx]
	}
	return ""
}

// sourceURL returns the endpoint the SKU was published under.
func sourceURL(sku gcpSKU) string {
	if id := providerProductID(sku); id != "" {
		return serviceURL(id)
	}
	return pricingDocsURL
}

// buildTier builds the canonical Tier interval [StartQuantity, EndQuantity)
// for rates[idx]. GCP only publishes the lower bound of each bracket, so the
// upper bound is the next bracket's lower bound; the final bracket is
// open-ended.
func buildTier(rates []gcpTierRate, idx int) (*catalog.Tier, error) {
	if idx < 0 || idx >= len(rates) {
		return nil, fmt.Errorf("tier index %d out of range", idx)
	}

	start, err := normalizeQuantity(rates[idx].StartUsageAmount)
	if err != nil {
		return nil, fmt.Errorf("invalid startUsageAmount: %w", err)
	}

	var end string
	if idx+1 < len(rates) {
		end, err = normalizeQuantity(rates[idx+1].StartUsageAmount)
		if err != nil {
			return nil, fmt.Errorf("invalid next startUsageAmount: %w", err)
		}
	}

	return &catalog.Tier{StartQuantity: start, EndQuantity: end}, nil
}

// normalizeQuantity validates a json.Number quantity threshold. Quantities are
// not money, so they are kept as the provider wrote them.
func normalizeQuantity(num json.Number) (string, error) {
	raw := strings.TrimSpace(num.String())
	if raw == "" {
		return "0", nil
	}
	if _, err := strconv.ParseFloat(raw, 64); err != nil {
		return "", fmt.Errorf("invalid quantity %q: %w", raw, err)
	}
	return raw, nil
}

// buildAttributes retains provider metadata that has no canonical field but
// that a maintainer needs when reviewing a price change.
func buildAttributes(sku gcpSKU, pInfo gcpPricingInfo) map[string]string {
	attrs := map[string]string{
		"description":     sku.Description,
		"service":         sku.Category.ServiceDisplayName,
		"resource_family": sku.Category.ResourceFamily,
		"resource_group":  sku.Category.ResourceGroup,
		"usage_type":      sku.Category.UsageType,
	}
	if sku.ServiceProviderName != "" {
		attrs["service_provider_name"] = sku.ServiceProviderName
	}
	if sku.GeoTaxonomy.Type != "" {
		attrs["geo_taxonomy_type"] = sku.GeoTaxonomy.Type
	}
	if pInfo.PricingExpression.UsageUnitDescription != "" {
		attrs["usage_unit_description"] = pInfo.PricingExpression.UsageUnitDescription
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

// cloneMap copies a dimension map so records do not share mutable maps.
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
