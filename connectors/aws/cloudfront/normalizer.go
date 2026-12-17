package cloudfront

import (
	"fmt"
	"regexp"
	"sort"
	"strings"
	"time"

	"pricing-catalog/pkg/catalog"
)

// Values follow docs/schema.md and the DynamoDB connector.
const (
	providerName = "aws"
	productName  = "CloudFront"
	sourceType   = "aws_price_list"
)

// AWS term type -> canonical purchase model. Only OnDemand exists in the
// CloudFront file; any other term type is rejected so it is never mislabeled.
var purchaseModels = map[string]string{
	"OnDemand": "on_demand",
}

// pricing_dimension labels for the "Data Transfer" product family, keyed by
// AWS's transferType attribute.
var transferLabels = map[string]string{
	"CloudFront Outbound":     "data_transfer_out",
	"CloudFront to Origin":    "data_transfer_to_origin",
	"Origin Shield to origin": "origin_shield_to_origin_transfer",
	"Origin to Origin Shield": "origin_to_origin_shield_transfer",
}

// Labels for the "Request" product family, keyed by AWS's requestType.
// Note: "Tier1"/"Tier2" are request categories (HTTP vs HTTPS GET/HEAD), not
// volume tiers.
var requestLabels = map[string]string{
	"CloudFront-Request-Tier1":                              "http_get_head_requests",
	"CloudFront-Request-Tier2":                              "https_get_head_requests",
	"CloudFront-Request-HTTP-Proxy":                         "http_proxy_requests",
	"CloudFront-Request-HTTPS-Proxy":                        "https_proxy_requests",
	"CloudFront-Request-HTTPS-Proxy-Field-Level-Encryption": "https_proxy_requests_field_level_encryption",
	"CloudFront-Request-Origin-Shield":                      "origin_shield_requests",
}

// "Request" products with no requestType are identified by their group.
var requestGroupLabels = map[string]string{
	"CloudFront-Functions": "function_executions",
	"KVS-Reads":            "key_value_store_reads",
	"KVS-API-Requests":     "key_value_store_api_operations",
}

// Invalidations live in the "Fee" family next to unrelated fees (custom SSL,
// static IPs), so they are picked out by group.
const invalidationGroup = "CF-Invalidations"

var (
	// Plain non-negative decimals only: no signs, no exponents, no fractions.
	decimalRE  = regexp.MustCompile(`^[0-9]+(\.[0-9]+)?$`)
	currencyRE = regexp.MustCompile(`^[A-Z]{3}$`)
	nonAlnumRE = regexp.MustCompile(`[^a-z0-9]+`)
)

// classify decides whether a product is in scope and gives it a pricing_dimension
// label. Scope follows AWS's own productFamily: Data Transfer and Request, plus
// invalidations. Lambda@Edge ("Serverless"), real-time logs, static IPs, custom
// SSL and products with no family are out of scope. A product that IS in scope
// but has an unrecognised type is an error, so new AWS SKUs are never silently
// dropped or mislabeled.
func classify(p product) (label string, inScope bool, err error) {
	a := p.Attributes
	switch p.ProductFamily {
	case "Data Transfer":
		l, ok := transferLabels[a["transferType"]]
		if !ok {
			return "", false, fmt.Errorf("unknown transferType %q", a["transferType"])
		}
		return l, true, nil
	case "Request":
		if rt := a["requestType"]; rt != "" {
			l, ok := requestLabels[rt]
			if !ok {
				return "", false, fmt.Errorf("unknown requestType %q", rt)
			}
			return l, true, nil
		}
		l, ok := requestGroupLabels[a["group"]]
		if !ok {
			return "", false, fmt.Errorf("request product with no requestType and unknown group %q", a["group"])
		}
		return l, true, nil
	case "Fee":
		if a["group"] == invalidationGroup {
			return "invalidations", true, nil
		}
	}
	return "", false, nil
}

// place is where a charge is billed. For edge-location prices there is no AWS
// region code, only a geographic group such as "United States" or "Europe".
type place struct {
	name string // e.g. "EU (Frankfurt)" or "United States"
	code string // AWS region code, empty for edge-location groups
	kind string // "AWS Region", "AWS Edge Location" or "Other"
}

// region returns the canonical region: the AWS region code when there is one,
// otherwise a lowercase slug of the edge-location group ("United States" ->
// "united-states"). AWS's "Any" means not location-specific; AWS itself calls
// these prices "Global" in their usage types, so it becomes "global".
func (pl place) region() string {
	if pl.code != "" {
		return pl.code
	}
	if pl.name == "Any" {
		return "global"
	}
	return strings.Trim(nonAlnumRE.ReplaceAllString(strings.ToLower(pl.name), "-"), "-")
}

// billingPlace picks the CloudFront-side location. Data Transfer products
// describe a from -> to pair; the billed side is "from", except for
// "Origin to Origin Shield" where the Origin Shield region is the "to" side.
func billingPlace(p product) (place, error) {
	a := p.Attributes
	var pl place
	switch {
	case p.ProductFamily == "Data Transfer" && a["transferType"] == "Origin to Origin Shield":
		pl = place{a["toLocation"], a["toRegionCode"], a["toLocationType"]}
	case p.ProductFamily == "Data Transfer":
		pl = place{a["fromLocation"], a["fromRegionCode"], a["fromLocationType"]}
	default:
		pl = place{a["location"], a["regionCode"], a["locationType"]}
	}
	if pl.name == "" {
		return place{}, fmt.Errorf("no location found")
	}
	return pl, nil
}

func normalize(o offer) ([]catalog.PricingRecord, error) {
	var records []catalog.PricingRecord
	priced := make(map[string]bool)

	// Go randomises map order, so every map is walked in sorted key order.
	// SortRecords then puts the final list in the repo's canonical order.
	for _, termType := range sortedKeys(o.Terms) {
		purchase, ok := purchaseModels[termType]
		if !ok {
			return nil, fmt.Errorf("unsupported term type %q", termType)
		}
		bySKU := o.Terms[termType]

		for _, sku := range sortedKeys(bySKU) {
			prod, ok := o.Products[sku]
			if !ok {
				return nil, fmt.Errorf("term references unknown SKU %q", sku)
			}
			label, inScope, err := classify(prod)
			if err != nil {
				return nil, fmt.Errorf("SKU %s: %w", sku, err)
			}
			if !inScope {
				continue
			}
			pl, err := billingPlace(prod)
			if err != nil {
				return nil, fmt.Errorf("SKU %s: %w", sku, err)
			}

			for _, termCode := range sortedKeys(bySKU[sku]) {
				t := bySKU[sku][termCode]
				from, err := parseEffectiveDate(t.EffectiveDate)
				if err != nil {
					return nil, fmt.Errorf("SKU %s: %w", sku, err)
				}
				single := len(t.PriceDimensions) == 1
				for _, key := range sortedKeys(t.PriceDimensions) {
					d := t.PriceDimensions[key]
					if err := validateRange(key, d); err != nil {
						return nil, fmt.Errorf("SKU %s: %w", sku, err)
					}
					recs, err := buildRecords(sku, prod, label, pl, purchase, t, from, single, d)
					if err != nil {
						return nil, fmt.Errorf("SKU %s: %w", sku, err)
					}
					records = append(records, recs...)
					priced[sku] = true
				}
			}
		}
	}

	// Every in-scope product must have produced at least one price.
	var missing []string
	for _, sku := range sortedKeys(o.Products) {
		_, inScope, err := classify(o.Products[sku])
		if err != nil {
			return nil, fmt.Errorf("SKU %s: %w", sku, err)
		}
		if inScope && !priced[sku] {
			missing = append(missing, sku)
		}
	}
	if len(missing) > 0 {
		return nil, fmt.Errorf("in-scope products without prices: %s", strings.Join(missing, ", "))
	}

	catalog.SortRecords(records)
	return records, nil
}

// buildRecords turns one AWS price dimension into canonical records, one per
// currency (AWS's USD-only here, but the shape allows more, like DynamoDB's).
func buildRecords(sku string, prod product, label string, pl place, purchase string,
	t term, from *time.Time, single bool, d priceDimension) ([]catalog.PricingRecord, error) {

	if d.RateCode == "" {
		return nil, fmt.Errorf("price dimension has no rateCode")
	}
	if d.Unit == "" {
		return nil, fmt.Errorf("rate %s: missing unit", d.RateCode)
	}
	if len(d.PricePerUnit) == 0 {
		return nil, fmt.Errorf("rate %s: no price", d.RateCode)
	}

	a := prod.Attributes
	appliesTo := ""
	if len(d.AppliesTo) > 0 {
		sorted := append([]string(nil), d.AppliesTo...)
		sort.Strings(sorted)
		appliesTo = strings.Join(sorted, ",")
	}

	var out []catalog.PricingRecord
	for _, currency := range sortedKeys(d.PricePerUnit) {
		amount := d.PricePerUnit[currency]
		if !currencyRE.MatchString(currency) {
			return nil, fmt.Errorf("rate %s: invalid currency %q", d.RateCode, currency)
		}
		// Kept exactly as AWS wrote it; validated as a plain decimal, never a float.
		if !decimalRE.MatchString(amount) {
			return nil, fmt.Errorf("rate %s: invalid %s price %q", d.RateCode, currency, amount)
		}

		// Dimensions: what makes this price different from its neighbours.
		dimensions := compact(map[string]string{
			"rate_code":     d.RateCode,
			"currency":      currency,
			"usage_type":    a["usagetype"],
			"location_type": pl.kind,
			"transfer_type": a["transferType"],
			"request_type":  a["requestType"],
			"group":         a["group"],
		})

		// Attributes: provider context worth keeping but not first-class.
		attributes := compact(map[string]string{
			"product_family":      prod.ProductFamily,
			"offer_term_code":     t.OfferTermCode,
			"location_name":       pl.name,
			"description":         d.Description,
			"request_description": a["requestDescription"],
			"group_description":   a["groupDescription"],
			"restriction":         t.TermAttributes["Restriction"],
			"applies_to_skus":     appliesTo,
		})

		out = append(out, catalog.PricingRecord{
			Provider:          providerName,
			Product:           productName,
			SKU:               sku,
			ProviderProductID: a["servicecode"],
			ProviderSKUID:     sku,
			Region:            pl.region(),
			PurchaseModel:     purchase,
			BillingUnit:       d.Unit,
			PricingDimension:  label,
			Dimensions:        dimensions,
			Price:             catalog.Money{Amount: amount, Currency: currency},
			Tier:              tierFor(d, single),
			EffectiveFrom:     copyTime(from),
			Source:            catalog.Source{Type: sourceType, URL: sourceURL},
			Attributes:        attributes,
		})
	}
	return out, nil
}

// validateRange checks the quantity range before it is used as a tier.
func validateRange(key string, d priceDimension) error {
	if !decimalRE.MatchString(d.BeginRange) {
		return fmt.Errorf("price dimension %s: invalid beginRange %q", key, d.BeginRange)
	}
	if d.EndRange != "Inf" && !decimalRE.MatchString(d.EndRange) {
		return fmt.Errorf("price dimension %s: invalid endRange %q", key, d.EndRange)
	}
	return nil
}

// tierFor returns nil for a plain, non-tiered price (one dimension covering
// 0 to Inf). Otherwise it keeps the range; "Inf" becomes an empty end, which
// the model defines as an open-ended final tier.
func tierFor(d priceDimension, single bool) *catalog.Tier {
	if single && d.BeginRange == "0" && d.EndRange == "Inf" {
		return nil
	}
	t := &catalog.Tier{StartQuantity: d.BeginRange}
	if d.EndRange != "Inf" {
		t.EndQuantity = d.EndRange
	}
	return t
}

func parseEffectiveDate(s string) (*time.Time, error) {
	if s == "" {
		return nil, nil
	}
	t, err := time.Parse(time.RFC3339, s)
	if err != nil {
		return nil, fmt.Errorf("parse effective date %q: %w", s, err)
	}
	t = t.UTC()
	return &t, nil
}

// copyTime gives each record its own time value instead of a shared pointer.
func copyTime(t *time.Time) *time.Time {
	if t == nil {
		return nil
	}
	c := *t
	return &c
}

// compact drops empty values so records only carry fields that mean something.
func compact(m map[string]string) map[string]string {
	for k, v := range m {
		if v == "" {
			delete(m, k)
		}
	}
	return m
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}