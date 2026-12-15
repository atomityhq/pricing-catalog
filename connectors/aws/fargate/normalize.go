package fargate

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"pricing-catalog/pkg/catalog"
)

const (
	providerName      = "aws"
	productName       = "AWS Fargate"
	offerSourceType   = "aws_price_list"
	spotSourceType    = "aws_fargate_spot_prices"
	purchaseOnDemand  = "on_demand"
	purchaseSpot      = "spot"
	dimVCPU           = "vcpu"
	dimMemory         = "memory"
	dimStorage        = "ephemeral_storage"
	dimOSLicense      = "os_license"
	unitVCPUHour      = "vcpu-hour"
	unitGBHour        = "GB-hour"
	maxDecimalAbsExp  = 1000
	defaultECSSvcCode = "AmazonECS"
)

type fargateClassification struct {
	orchestrator     string
	pricingDimension string
	billingUnit      string
	operatingSystem  string
	cpuArchitecture  string
}

func normalizeOfferRecords(products map[string]sourceProduct, terms []sourceTerm, sourceURL string) ([]catalog.PricingRecord, error) {
	records := make([]catalog.PricingRecord, 0, len(terms))

	for _, term := range terms {
		prod, ok := products[term.SKU]
		if !ok {
			continue
		}

		if term.TermType != "OnDemand" {
			return nil, fmt.Errorf("SKU %s term %s: unsupported term type %q", term.SKU, term.OfferTermCode, term.TermType)
		}

		var effectiveFrom *time.Time
		if term.EffectiveDate != "" {
			parsed, err := time.Parse(time.RFC3339, term.EffectiveDate)
			if err != nil {
				return nil, fmt.Errorf("SKU %s term %s: invalid effectiveDate %q: %w",
					term.SKU, term.OfferTermCode, term.EffectiveDate, err)
			}
			utc := parsed.UTC()
			effectiveFrom = &utc
		}

		class, err := classifyOfferProduct(prod)
		if err != nil {
			return nil, fmt.Errorf("SKU %s: %w", term.SKU, err)
		}

		for _, dim := range term.PriceDimensions {
			if strings.TrimSpace(dim.Unit) == "" {
				return nil, fmt.Errorf("SKU %s term %s rate %s: empty billing unit",
					term.SKU, term.OfferTermCode, dim.RateCode)
			}

			tier := buildTier(dim)
			currencies := sortedKeys(dim.PricePerUnit)
			if len(currencies) == 0 {
				return nil, fmt.Errorf("SKU %s term %s rate %s: no currency amounts in pricePerUnit",
					term.SKU, term.OfferTermCode, dim.RateCode)
			}

			for _, currency := range currencies {
				rawAmount := dim.PricePerUnit[currency]
				amount, err := normalizeDecimal(rawAmount)
				if err != nil {
					return nil, fmt.Errorf("SKU %s term %s rate %s currency %s: %w",
						term.SKU, term.OfferTermCode, dim.RateCode, currency, err)
				}

				normCurrency := strings.ToUpper(strings.TrimSpace(currency))
				providerSKUID := term.OfferTermCode + "|" + dim.RateCode + "|" + normCurrency

				rec := catalog.PricingRecord{
					Provider:          providerName,
					Product:           productName,
					SKU:               prod.SKU,
					ProviderProductID: prod.SKU,
					ProviderSKUID:     providerSKUID,
					Region:            prod.RegionCode,
					PurchaseModel:     purchaseOnDemand,
					BillingUnit:       class.billingUnit,
					PricingDimension:  class.pricingDimension,
					Dimensions:        buildOfferDimensions(prod, class),
					Price: catalog.Money{
						Amount:   amount,
						Currency: normCurrency,
					},
					Tier:          tier,
					EffectiveFrom: effectiveFrom,
					Source: catalog.Source{
						Type: offerSourceType,
						URL:  sourceURL,
					},
					Attributes: buildOfferAttributes(prod, term, dim, normCurrency),
				}

				if err := catalog.ValidateRecord(rec); err != nil {
					return nil, fmt.Errorf("SKU %s term %s rate %s currency %s: %w",
						term.SKU, term.OfferTermCode, dim.RateCode, normCurrency, err)
				}

				records = append(records, rec)
			}
		}
	}

	return records, nil
}

func normalizeSpotRecords(feed spotPriceFeed, sourceURL string) ([]catalog.PricingRecord, error) {
	records := make([]catalog.PricingRecord, 0, len(feed.Prices))

	for i, entry := range feed.Prices {
		if strings.TrimSpace(entry.ID) == "" {
			return nil, fmt.Errorf("spot price entry %d: missing id", i)
		}

		region := strings.TrimSpace(entry.Attributes["aws:region"])
		if region == "" {
			return nil, fmt.Errorf("spot price entry %q: missing aws:region", entry.ID)
		}

		class, err := classifySpotEntry(entry.Unit)
		if err != nil {
			return nil, fmt.Errorf("spot price entry %q: %w", entry.ID, err)
		}

		if len(entry.Price) == 0 {
			return nil, fmt.Errorf("spot price entry %q: missing price map", entry.ID)
		}

		for _, currency := range sortedKeys(entry.Price) {
			amount, err := normalizeDecimal(entry.Price[currency])
			if err != nil {
				return nil, fmt.Errorf("spot price entry %q currency %s: %w", entry.ID, currency, err)
			}

			normCurrency := strings.ToUpper(strings.TrimSpace(currency))
			rec := catalog.PricingRecord{
				Provider:          providerName,
				Product:           productName,
				SKU:               entry.ID,
				ProviderProductID: entry.ID,
				ProviderSKUID:     entry.ID + "|" + normCurrency,
				Region:            region,
				PurchaseModel:     purchaseSpot,
				BillingUnit:       class.billingUnit,
				PricingDimension:  class.pricingDimension,
				Dimensions:        buildSpotDimensions(entry, class),
				Price: catalog.Money{
					Amount:   amount,
					Currency: normCurrency,
				},
				Source: catalog.Source{
					Type: spotSourceType,
					URL:  sourceURL,
				},
				Attributes: buildSpotAttributes(entry, feed.Metadata, normCurrency),
			}

			if err := catalog.ValidateRecord(rec); err != nil {
				return nil, fmt.Errorf("spot price entry %q currency %s: %w", entry.ID, normCurrency, err)
			}

			records = append(records, rec)
		}
	}

	return records, nil
}

func classifyOfferProduct(p sourceProduct) (fargateClassification, error) {
	orchestrator, err := normalizeOrchestrator(p.ServiceCode)
	if err != nil {
		return fargateClassification{}, err
	}

	pattern := usagePattern(p.UsageType)

	var dim, unit string
	switch {
	case strings.Contains(pattern, "Windows-OS-Hours") || strings.Contains(p.CPUType, "OS License Fee"):
		dim = dimOSLicense
		unit = unitVCPUHour
	case strings.Contains(pattern, "EphemeralStorage") || p.StorageType != "":
		dim = dimStorage
		unit = unitGBHour
	case strings.Contains(pattern, "vCPU-Hours") || strings.Contains(p.CPUType, "perCPU"):
		dim = dimVCPU
		unit = unitVCPUHour
	case strings.Contains(pattern, "GB-Hours") || p.MemoryType == "perGB":
		dim = dimMemory
		unit = unitGBHour
	default:
		return fargateClassification{}, fmt.Errorf("unrecognized Fargate usage type %q", p.UsageType)
	}

	var osName, arch string
	if dim != dimStorage {
		osName = normalizeOS(p.OperatingSystem, pattern)
		arch = normalizeArch(p.CPUArchitecture, pattern)
	}

	return fargateClassification{
		orchestrator:     orchestrator,
		pricingDimension: dim,
		billingUnit:      unit,
		operatingSystem:  osName,
		cpuArchitecture:  arch,
	}, nil
}

func classifySpotEntry(unit string) (fargateClassification, error) {
	switch strings.TrimSpace(unit) {
	case "vCPU-Hours":
		return fargateClassification{
			orchestrator:     "ecs",
			pricingDimension: dimVCPU,
			billingUnit:      unitVCPUHour,
			operatingSystem:  "Linux",
			cpuArchitecture:  "x86_64",
		}, nil
	case "GB-Hours":
		return fargateClassification{
			orchestrator:     "ecs",
			pricingDimension: dimMemory,
			billingUnit:      unitGBHour,
			operatingSystem:  "Linux",
			cpuArchitecture:  "x86_64",
		}, nil
	case "ARM-vCPU-Hours":
		return fargateClassification{
			orchestrator:     "ecs",
			pricingDimension: dimVCPU,
			billingUnit:      unitVCPUHour,
			operatingSystem:  "Linux",
			cpuArchitecture:  "arm64",
		}, nil
	case "ARM-GB-Hours":
		return fargateClassification{
			orchestrator:     "ecs",
			pricingDimension: dimMemory,
			billingUnit:      unitGBHour,
			operatingSystem:  "Linux",
			cpuArchitecture:  "arm64",
		}, nil
	default:
		return fargateClassification{}, fmt.Errorf("unsupported spot unit %q", unit)
	}
}

func normalizeOrchestrator(serviceCode string) (string, error) {
	switch strings.TrimSpace(serviceCode) {
	case "AmazonECS":
		return "ecs", nil
	case "AmazonEKS":
		return "eks", nil
	default:
		return "", fmt.Errorf("unsupported servicecode %q for Fargate", serviceCode)
	}
}

func usagePattern(usageType string) string {
	idx := strings.Index(usageType, "Fargate-")
	if idx < 0 {
		return usageType
	}
	return usageType[idx:]
}

func normalizeOS(rawOS, pattern string) string {
	if strings.EqualFold(strings.TrimSpace(rawOS), "Windows") || strings.Contains(pattern, "Windows") {
		return "Windows"
	}
	if strings.TrimSpace(rawOS) != "" {
		return strings.TrimSpace(rawOS)
	}
	return "Linux"
}

func normalizeArch(rawArch, pattern string) string {
	switch strings.ToUpper(strings.TrimSpace(rawArch)) {
	case "ARM", "ARM64":
		return "arm64"
	case "X86", "X86_64", "AMD64":
		return "x86_64"
	}
	if strings.Contains(pattern, "Fargate-ARM-") {
		return "arm64"
	}
	return "x86_64"
}

func buildTier(dim sourcePriceDimension) *catalog.Tier {
	begin := strings.TrimSpace(dim.BeginRange)
	end := strings.TrimSpace(dim.EndRange)

	if begin == "" {
		begin = "0"
	}
	if end == "" {
		end = "Inf"
	}

	if begin == "0" && end == "Inf" {
		return nil
	}

	endQty := ""
	if end != "Inf" {
		endQty = end
	}

	return &catalog.Tier{
		StartQuantity: begin,
		EndQuantity:   endQty,
	}
}

func buildOfferDimensions(p sourceProduct, class fargateClassification) map[string]string {
	dims := map[string]string{
		"orchestrator":  class.orchestrator,
		"resource_type": class.pricingDimension,
	}
	if class.operatingSystem != "" {
		dims["operating_system"] = class.operatingSystem
	}
	if class.cpuArchitecture != "" {
		dims["cpu_architecture"] = class.cpuArchitecture
	}
	if p.StorageType != "" {
		dims["storage_type"] = p.StorageType
	}
	if p.Tenancy != "" {
		dims["tenancy"] = p.Tenancy
	}
	if p.UsageType != "" {
		dims["usage_type"] = p.UsageType
	}
	if p.Location != "" {
		dims["location"] = p.Location
	}
	return dims
}

func buildOfferAttributes(p sourceProduct, term sourceTerm, dim sourcePriceDimension, currency string) map[string]string {
	attrs := make(map[string]string)
	setIfNonEmpty := func(k, v string) {
		if v != "" {
			attrs[k] = v
		}
	}

	setIfNonEmpty("service_code", p.ServiceCode)
	setIfNonEmpty("service_name", p.ServiceName)
	setIfNonEmpty("product_family", p.ProductFamily)
	setIfNonEmpty("term_type", term.TermType)
	setIfNonEmpty("term_code", term.OfferTermCode)
	setIfNonEmpty("rate_code", dim.RateCode)
	setIfNonEmpty("currency", currency)
	setIfNonEmpty("description", dim.Description)
	setIfNonEmpty("unit", dim.Unit)
	setIfNonEmpty("cputype", p.CPUType)
	setIfNonEmpty("memorytype", p.MemoryType)
	setIfNonEmpty("storagetype", p.StorageType)
	setIfNonEmpty("resource", p.Resource)

	if len(attrs) == 0 {
		return nil
	}
	return attrs
}

func buildSpotDimensions(entry spotPriceEntry, class fargateClassification) map[string]string {
	return map[string]string{
		"orchestrator":     class.orchestrator,
		"resource_type":    class.pricingDimension,
		"operating_system": class.operatingSystem,
		"cpu_architecture": class.cpuArchitecture,
		"usage_type":       entry.Unit,
	}
}

func buildSpotAttributes(entry spotPriceEntry, meta spotMetadata, currency string) map[string]string {
	attrs := map[string]string{
		"service_code": defaultECSSvcCode,
		"spot_id":      entry.ID,
		"unit":         entry.Unit,
		"currency":     currency,
	}
	if label := entry.Attributes["aws:label"]; label != "" {
		attrs["label"] = label
	}
	if meta.SourceVersion != "" {
		attrs["source_version"] = meta.SourceVersion
	}
	return attrs
}

// normalizeDecimal converts a non-negative decimal or scientific-notation string
// (e.g. "7.83E-4") into an exact canonical decimal string without using float64.
func normalizeDecimal(raw string) (string, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", fmt.Errorf("empty price amount")
	}
	if strings.HasPrefix(s, "-") || strings.HasPrefix(s, "+") {
		return "", fmt.Errorf("invalid price amount %q: signs are not allowed on mantissa", raw)
	}

	mantissa := s
	exp := 0
	if idx := strings.IndexAny(s, "eE"); idx >= 0 {
		mantissa = s[:idx]
		expStr := s[idx+1:]
		if expStr == "" {
			return "", fmt.Errorf("invalid price amount %q: empty exponent", raw)
		}
		parsedExp, err := strconv.Atoi(expStr)
		if err != nil {
			return "", fmt.Errorf("invalid price amount %q: invalid exponent: %w", raw, err)
		}
		if parsedExp > maxDecimalAbsExp || parsedExp < -maxDecimalAbsExp {
			return "", fmt.Errorf("invalid price amount %q: exponent out of range", raw)
		}
		exp = parsedExp
	}

	intPart := mantissa
	fracPart := ""
	if dotIdx := strings.IndexByte(mantissa, '.'); dotIdx >= 0 {
		if strings.IndexByte(mantissa[dotIdx+1:], '.') >= 0 {
			return "", fmt.Errorf("invalid price amount %q: multiple decimal points", raw)
		}
		intPart = mantissa[:dotIdx]
		fracPart = mantissa[dotIdx+1:]
		if intPart == "" && fracPart == "" {
			return "", fmt.Errorf("invalid price amount %q", raw)
		}
	}

	if !isAllDigits(intPart) || !isAllDigits(fracPart) {
		return "", fmt.Errorf("invalid price amount %q: non-digit character", raw)
	}

	// Preserve plain non-scientific decimals directly after normalizing leading zeros.
	if exp == 0 {
		if intPart == "" {
			intPart = "0"
		} else {
			intPart = trimLeadingZeros(intPart)
		}
		if fracPart != "" {
			return intPart + "." + fracPart, nil
		}
		return intPart, nil
	}

	digits := intPart + fracPart
	if strings.Trim(digits, "0") == "" {
		return "0", nil
	}

	dotPos := len(intPart) + exp
	switch {
	case dotPos <= 0:
		return "0." + strings.Repeat("0", -dotPos) + digits, nil
	case dotPos >= len(digits):
		return trimLeadingZeros(digits + strings.Repeat("0", dotPos-len(digits))), nil
	default:
		left := trimLeadingZeros(digits[:dotPos])
		right := digits[dotPos:]
		return left + "." + right, nil
	}
}

func isAllDigits(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

func trimLeadingZeros(s string) string {
	trimmed := strings.TrimLeft(s, "0")
	if trimmed == "" {
		return "0"
	}
	return trimmed
}
