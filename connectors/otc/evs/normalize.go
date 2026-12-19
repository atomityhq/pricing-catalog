package otcevs

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"pricing-catalog/pkg/catalog"
)

func normalize(products []otcProduct) ([]catalog.PricingRecord, error) {
	var records []catalog.PricingRecord

	for _, p := range products {
		if !isSupportedScope(p) {
			continue
		}
		recs, err := normalizeProduct(p)
		if err != nil {
			return nil, fmt.Errorf("product %q: %w", p.ID, err)
		}
		records = append(records, recs...)
	}

	if len(records) == 0 {
		return nil, fmt.Errorf("no canonical pricing records produced")
	}
	return records, nil
}

// isSupportedScope keeps EVS disk rows, legacy VBS, and CBR volume-backup rows.
// Other CBR products (server, SFS, cross-region traffic) are out of EVS scope.
func isSupportedScope(p otcProduct) bool {
	svc := strings.ToLower(strings.TrimSpace(p.ProductIDParameter))
	name := strings.ToLower(p.ProductName)
	id := strings.ToUpper(p.ID)

	switch svc {
	case "evs":
		return true
	case "vbs":
		return true
	case "cbr":
		return strings.Contains(name, "volume backup") || strings.HasPrefix(id, "OTC_CBR_VOLUME")
	default:
		// Fixtures may omit productIdParameter; infer from id / product name.
		if strings.HasPrefix(id, "OTC_EL_BLST_") || strings.HasPrefix(strings.ToLower(name), "evs ") {
			return true
		}
		if strings.Contains(name, "volume backup") || strings.HasPrefix(id, "OTC_VOL_B") || strings.HasPrefix(id, "OTC_CBR_VOLUME") {
			return true
		}
		return false
	}
}

func normalizeProduct(p otcProduct) ([]catalog.PricingRecord, error) {
	if strings.TrimSpace(p.ID) == "" {
		return nil, fmt.Errorf("missing id")
	}

	amount, currency, err := parseMoney(p.PriceAmount, p.Currency)
	if err != nil {
		return nil, fmt.Errorf("parse priceAmount: %w", err)
	}

	region := strings.ToLower(strings.TrimSpace(p.Region))
	if region == "" {
		region = "global"
	}

	product := resolveProduct(p)
	diskType := resolveDiskType(p)
	pricingDimension := resolvePricingDimension(p)
	billingUnit := normalizeBillingUnit(p.Unit)
	dims := extractDimensions(p, diskType)

	base := catalog.PricingRecord{
		Provider:          providerName,
		Product:           product,
		SKU:               p.ID,
		ProviderProductID: firstNonEmpty(p.ProductID, "ELASTIC VOLUME SERVICE"),
		ProviderSKUID:     p.ID,
		Region:            region,
		PurchaseModel:     "on_demand",
		BillingUnit:       billingUnit,
		PricingDimension:  pricingDimension,
		Dimensions:        dims,
		Price: catalog.Money{
			Amount:   amount,
			Currency: currency,
		},
		Tier: buildQuantityTier(p),
		Source: catalog.Source{
			Type: defaultSourceType,
			URL:  defaultBaseURL,
		},
		Attributes: buildAttributes(p),
	}

	out := []catalog.PricingRecord{base}

	// Reserved package prices (R12/R24/R36) when the API publishes non-zero values.
	for term, raw := range map[string]json.RawMessage{
		"12_month": p.R12,
		"24_month": p.R24,
		"36_month": p.R36,
	} {
		reservedAmount, reservedCurrency, err := parseMoney(raw, p.Currency)
		if err != nil || reservedAmount == "" || isZeroAmount(reservedAmount) {
			continue
		}
		rec := base
		rec.PurchaseModel = "reserved"
		rec.Price = catalog.Money{Amount: reservedAmount, Currency: reservedCurrency}
		rec.Dimensions = cloneMap(base.Dimensions)
		if rec.Dimensions == nil {
			rec.Dimensions = map[string]string{}
		}
		rec.Dimensions["commitment_term"] = term
		rec.Attributes = cloneMap(base.Attributes)
		out = append(out, rec)
	}

	return out, nil
}

func resolveProduct(p otcProduct) string {
	svc := strings.ToLower(p.ProductIDParameter)
	name := strings.ToLower(p.ProductName)
	id := strings.ToUpper(p.ID)
	switch {
	case svc == "vbs", strings.HasPrefix(id, "OTC_VOL_B"), strings.Contains(name, "volume backup service"):
		return "EVS Volume Backup"
	case svc == "cbr", strings.Contains(name, "volume backup"), strings.HasPrefix(id, "OTC_CBR_VOLUME"):
		return "EVS Volume Backup"
	default:
		return "Elastic Volume Service"
	}
}

func resolvePricingDimension(p otcProduct) string {
	if resolveProduct(p) == "EVS Volume Backup" {
		return "backup_storage"
	}
	return "capacity"
}

func resolveDiskType(p otcProduct) string {
	blob := strings.ToLower(strings.Join([]string{
		p.ProductName, p.Description, p.OpiFlavour, p.StorageType, p.ID,
	}, " "))

	switch {
	case strings.Contains(blob, "extreme ssd") || strings.Contains(blob, "blst_essd") ||
		(strings.Contains(blob, "essd") && !strings.Contains(blob, "gpssd")):
		return "extreme_ssd"
	case strings.Contains(blob, "ultra-high") || strings.Contains(blob, "ultra high"):
		return "ultra_high_io"
	case strings.Contains(blob, "blst_ssd") && !strings.Contains(blob, "gpssd") && !strings.Contains(blob, "essd"):
		return "ultra_high_io"
	case strings.Contains(blob, "gp ssd") || strings.Contains(blob, "gpssd") || strings.Contains(blob, "blst_gpssd"):
		return "gp_ssd"
	case strings.Contains(blob, "high i/o") || strings.Contains(blob, "high io") || strings.Contains(blob, "blst_sas"):
		return "high_io"
	case strings.Contains(blob, "common i/o") || strings.Contains(blob, "common io"):
		return "common_io"
	case resolveProduct(p) == "EVS Volume Backup":
		return ""
	default:
		return "unknown"
	}
}

func extractDimensions(p otcProduct, diskType string) map[string]string {
	dims := map[string]string{}
	if diskType != "" {
		dims["disk_type"] = diskType
	}
	if flavour := strings.TrimSpace(p.OpiFlavour); flavour != "" {
		dims["opi_flavour"] = flavour
	}
	if resolveProduct(p) == "EVS Volume Backup" {
		dims["charge"] = "backup_storage"
		svc := strings.ToLower(p.ProductIDParameter)
		if svc == "" {
			if strings.HasPrefix(strings.ToUpper(p.ID), "OTC_CBR_") {
				svc = "cbr"
			} else {
				svc = "vbs"
			}
		}
		dims["backup_service"] = svc
	} else {
		dims["charge"] = "capacity"
	}
	return dims
}

func buildAttributes(p otcProduct) map[string]string {
	attrs := map[string]string{
		"product_name": p.ProductName,
	}
	if p.Description != "" {
		attrs["description"] = p.Description
	}
	if p.ProductFamily != "" {
		attrs["product_family"] = p.ProductFamily
	}
	if p.ProductCategory != "" {
		attrs["product_category"] = p.ProductCategory
	}
	if p.ProductIDParameter != "" {
		attrs["service"] = p.ProductIDParameter
	}
	if p.OSUnit != "" {
		attrs["os_unit"] = p.OSUnit
	}
	if p.Unit != "" {
		attrs["source_unit"] = p.Unit
	}
	return attrs
}

func buildQuantityTier(p otcProduct) *catalog.Tier {
	start := strings.TrimSpace(p.FromOn.String())
	end := strings.TrimSpace(p.UpTo.String())
	if start == "" && end == "" {
		return nil
	}
	if start == "" {
		start = "0"
	}
	// Open-ended upper bounds from the API use a sentinel large integer.
	if end == "999999999999" || end == "0" {
		end = ""
	}
	if start == "1" && end == "" {
		// Default full-range open tier is not commercially distinctive.
		return nil
	}
	return &catalog.Tier{StartQuantity: start, EndQuantity: end}
}

func normalizeBillingUnit(unit string) string {
	u := strings.TrimSpace(strings.ToLower(unit))
	switch u {
	case "gb":
		return "GB-month"
	case "gb/month", "gb-month":
		return "GB-month"
	case "hour", "h":
		return "hour"
	case "":
		return "GB-month"
	default:
		return unit
	}
}

func parseMoney(raw json.RawMessage, fallbackCurrency string) (amount, currency string, err error) {
	if len(raw) == 0 || string(raw) == "null" {
		return "", "", fmt.Errorf("empty price")
	}

	currency = strings.ToUpper(strings.TrimSpace(fallbackCurrency))
	if currency == "" {
		currency = "EUR"
	}

	// Numeric JSON
	var num json.Number
	if err := json.Unmarshal(raw, &num); err == nil {
		amt, err := normalizeDecimal(num.String())
		if err != nil {
			return "", "", err
		}
		return amt, currency, nil
	}

	// String forms: "0.066000 EUR" or "0.066"
	var s string
	if err := json.Unmarshal(raw, &s); err != nil {
		return "", "", fmt.Errorf("unsupported priceAmount %s", string(raw))
	}
	s = strings.TrimSpace(s)
	parts := strings.Fields(s)
	if len(parts) == 0 {
		return "", "", fmt.Errorf("empty price string")
	}
	amt, err := normalizeDecimal(parts[0])
	if err != nil {
		return "", "", err
	}
	if len(parts) > 1 {
		currency = strings.ToUpper(parts[1])
	}
	return amt, currency, nil
}

func normalizeDecimal(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return "", fmt.Errorf("empty decimal")
	}
	if strings.HasPrefix(raw, "-") || strings.ContainsAny(raw, "eE") {
		return "", fmt.Errorf("invalid decimal %q", raw)
	}
	if strings.HasPrefix(raw, "+") {
		raw = raw[1:]
	}

	intPart, frac, hasDot := strings.Cut(raw, ".")
	if intPart == "" {
		intPart = "0"
	}
	if _, err := strconv.ParseUint(intPart, 10, 64); err != nil {
		return "", fmt.Errorf("invalid decimal %q", raw)
	}
	if !hasDot || frac == "" {
		return intPart + ".0000", nil
	}
	if _, err := strconv.ParseUint(frac, 10, 64); err != nil {
		return "", fmt.Errorf("invalid decimal %q", raw)
	}
	frac = strings.TrimRight(frac, "0")
	if frac == "" {
		return intPart + ".0000", nil
	}
	if len(frac) < 4 {
		frac += strings.Repeat("0", 4-len(frac))
	}
	return intPart + "." + frac, nil
}

func isZeroAmount(amount string) bool {
	digits := strings.ReplaceAll(amount, ".", "")
	return strings.TrimLeft(digits, "0") == ""
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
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
