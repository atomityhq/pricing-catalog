package fargate

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"sort"
	"strings"
)

type sourceKind string

const (
	sourceKindOffer sourceKind = "offer"
	sourceKindSpot  sourceKind = "spot"
)

type sourceProduct struct {
	SKU             string
	ProductFamily   string
	ServiceCode     string
	ServiceName     string
	RegionCode      string
	Location        string
	LocationType    string
	UsageType       string
	Operation       string
	OperatingSystem string
	CPUArchitecture string
	CPUType         string
	MemoryType      string
	StorageType     string
	Tenancy         string
	Resource        string
}

type sourcePriceDimension struct {
	RateCode     string
	Description  string
	Unit         string
	BeginRange   string
	EndRange     string
	PricePerUnit map[string]string
}

type sourceTerm struct {
	OfferTermCode   string
	SKU             string
	EffectiveDate   string
	TermType        string
	PriceDimensions []sourcePriceDimension
}

func decodeAutoSource(ctx context.Context, r io.Reader) (
	kind sourceKind,
	offerCode string,
	products map[string]sourceProduct,
	terms []sourceTerm,
	spotFeed spotPriceFeed,
	err error,
) {
	dec := json.NewDecoder(r)
	tok, err := dec.Token()
	if err != nil {
		return "", "", nil, nil, spotPriceFeed{}, fmt.Errorf("source JSON: expected opening '{': %w", err)
	}
	if delim, ok := tok.(json.Delim); !ok || delim != '{' {
		return "", "", nil, nil, spotPriceFeed{}, fmt.Errorf("source JSON: expected '{', got %v", tok)
	}

	if !dec.More() {
		return "", "", nil, nil, spotPriceFeed{}, fmt.Errorf("source JSON: empty object")
	}

	firstTok, err := dec.Token()
	if err != nil {
		return "", "", nil, nil, spotPriceFeed{}, fmt.Errorf("source JSON: reading first key: %w", err)
	}
	firstKey, ok := firstTok.(string)
	if !ok {
		return "", "", nil, nil, spotPriceFeed{}, fmt.Errorf("source JSON: expected string key, got %T", firstTok)
	}

	if firstKey == "metadata" || firstKey == "prices" {
		feed, err := parseSpotObjectFromFirstKey(ctx, dec, firstKey)
		if err != nil {
			return "", "", nil, nil, spotPriceFeed{}, err
		}
		return sourceKindSpot, "", nil, nil, feed, nil
	}

	offerCode, products, terms, err = parseOfferObjectFromFirstKey(ctx, dec, firstKey)
	if err != nil {
		return "", "", nil, nil, spotPriceFeed{}, err
	}
	return sourceKindOffer, offerCode, products, terms, spotPriceFeed{}, nil
}

func decodeOfferFile(ctx context.Context, r io.Reader) (string, map[string]sourceProduct, []sourceTerm, error) {
	dec := json.NewDecoder(r)
	tok, err := dec.Token()
	if err != nil {
		return "", nil, nil, fmt.Errorf("offer file: expected opening '{': %w", err)
	}
	if delim, ok := tok.(json.Delim); !ok || delim != '{' {
		return "", nil, nil, fmt.Errorf("offer file: expected '{', got %v", tok)
	}

	if !dec.More() {
		return "", nil, nil, fmt.Errorf("offer file: empty object")
	}

	firstTok, err := dec.Token()
	if err != nil {
		return "", nil, nil, fmt.Errorf("offer file: reading first key: %w", err)
	}
	firstKey, ok := firstTok.(string)
	if !ok {
		return "", nil, nil, fmt.Errorf("offer file: expected string key, got %T", firstTok)
	}

	return parseOfferObjectFromFirstKey(ctx, dec, firstKey)
}

func parseOfferObjectFromFirstKey(ctx context.Context, dec *json.Decoder, firstKey string) (string, map[string]sourceProduct, []sourceTerm, error) {
	var (
		offerCode string
		products  map[string]sourceProduct
		terms     []sourceTerm
	)

	handleSection := func(sectionName string) error {
		switch sectionName {
		case "offerCode":
			if err := dec.Decode(&offerCode); err != nil {
				return fmt.Errorf("offer file: decoding offerCode: %w", err)
			}
		case "products":
			var err error
			products, err = parseProducts(ctx, dec)
			if err != nil {
				return err
			}
		case "terms":
			if products == nil {
				return fmt.Errorf("offer file: 'terms' section found before 'products'")
			}
			if err := parseTerms(ctx, dec, products, func(t sourceTerm) error {
				terms = append(terms, t)
				return nil
			}); err != nil {
				return err
			}
		default:
			if err := skipValue(dec); err != nil {
				return fmt.Errorf("offer file: skipping section %q: %w", sectionName, err)
			}
		}
		return nil
	}

	if err := handleSection(firstKey); err != nil {
		return "", nil, nil, err
	}

	for dec.More() {
		if err := ctx.Err(); err != nil {
			return "", nil, nil, err
		}

		tok, err := dec.Token()
		if err != nil {
			return "", nil, nil, fmt.Errorf("offer file: reading section key: %w", err)
		}
		sectionName, ok := tok.(string)
		if !ok {
			return "", nil, nil, fmt.Errorf("offer file: expected string section key, got %T", tok)
		}

		if err := handleSection(sectionName); err != nil {
			return "", nil, nil, err
		}
	}

	tok, err := dec.Token()
	if err != nil {
		return "", nil, nil, fmt.Errorf("offer file: expected closing '}': %w", err)
	}
	if delim, ok := tok.(json.Delim); !ok || delim != '}' {
		return "", nil, nil, fmt.Errorf("offer file: expected '}', got %v", tok)
	}

	if products == nil {
		return "", nil, nil, fmt.Errorf("offer file: missing 'products' section")
	}

	return offerCode, products, terms, nil
}

func parseProducts(ctx context.Context, dec *json.Decoder) (map[string]sourceProduct, error) {
	tok, err := dec.Token()
	if err != nil {
		return nil, fmt.Errorf("products: expected opening '{': %w", err)
	}
	if delim, ok := tok.(json.Delim); !ok || delim != '{' {
		return nil, fmt.Errorf("products: expected '{', got %v", tok)
	}

	products := make(map[string]sourceProduct)

	for dec.More() {
		if err := ctx.Err(); err != nil {
			return nil, err
		}

		tok, err = dec.Token()
		if err != nil {
			return nil, fmt.Errorf("products: reading SKU key: %w", err)
		}
		sku, ok := tok.(string)
		if !ok {
			return nil, fmt.Errorf("products: expected string SKU key, got %T", tok)
		}

		var raw struct {
			SKU           string `json:"sku"`
			ProductFamily string `json:"productFamily"`
			Attributes    struct {
				ServiceCode     string `json:"servicecode"`
				ServiceName     string `json:"servicename"`
				RegionCode      string `json:"regionCode"`
				Location        string `json:"location"`
				LocationType    string `json:"locationType"`
				UsageType       string `json:"usagetype"`
				Operation       string `json:"operation"`
				OperatingSystem string `json:"operatingSystem"`
				CPUArchitecture string `json:"cpuArchitecture"`
				CPUType         string `json:"cputype"`
				MemoryType      string `json:"memorytype"`
				StorageType     string `json:"storagetype"`
				Tenancy         string `json:"tenancy"`
				Resource        string `json:"resource"`
			} `json:"attributes"`
		}
		if err := dec.Decode(&raw); err != nil {
			return nil, fmt.Errorf("products: decoding SKU %q: %w", sku, err)
		}

		prodSKU := raw.SKU
		if prodSKU == "" {
			prodSKU = sku
		}

		prod := sourceProduct{
			SKU:             prodSKU,
			ProductFamily:   raw.ProductFamily,
			ServiceCode:     raw.Attributes.ServiceCode,
			ServiceName:     raw.Attributes.ServiceName,
			RegionCode:      raw.Attributes.RegionCode,
			Location:        raw.Attributes.Location,
			LocationType:    raw.Attributes.LocationType,
			UsageType:       raw.Attributes.UsageType,
			Operation:       raw.Attributes.Operation,
			OperatingSystem: raw.Attributes.OperatingSystem,
			CPUArchitecture: raw.Attributes.CPUArchitecture,
			CPUType:         raw.Attributes.CPUType,
			MemoryType:      raw.Attributes.MemoryType,
			StorageType:     raw.Attributes.StorageType,
			Tenancy:         raw.Attributes.Tenancy,
			Resource:        raw.Attributes.Resource,
		}

		if !isFargateProductInScope(prod) {
			continue
		}

		products[sku] = prod
	}

	tok, err = dec.Token()
	if err != nil {
		return nil, fmt.Errorf("products: expected closing '}': %w", err)
	}
	if delim, ok := tok.(json.Delim); !ok || delim != '}' {
		return nil, fmt.Errorf("products: expected '}', got %v", tok)
	}

	return products, nil
}

func isFargateProductInScope(p sourceProduct) bool {
	if p.ProductFamily != "Compute" {
		return false
	}
	if !strings.Contains(p.UsageType, "Fargate-") {
		return false
	}
	if strings.TrimSpace(p.RegionCode) == "" {
		return false
	}
	return true
}

func parseTerms(ctx context.Context, dec *json.Decoder, products map[string]sourceProduct, emit func(sourceTerm) error) error {
	tok, err := dec.Token()
	if err != nil {
		return fmt.Errorf("terms: expected opening '{': %w", err)
	}
	if delim, ok := tok.(json.Delim); !ok || delim != '{' {
		return fmt.Errorf("terms: expected '{', got %v", tok)
	}

	for dec.More() {
		if err := ctx.Err(); err != nil {
			return err
		}

		tok, err = dec.Token()
		if err != nil {
			return fmt.Errorf("terms: reading category key: %w", err)
		}
		categoryName, ok := tok.(string)
		if !ok {
			return fmt.Errorf("terms: expected string category key, got %T", tok)
		}

		switch categoryName {
		case "OnDemand":
			if err := parseTermCategory(ctx, dec, categoryName, products, emit); err != nil {
				return err
			}
		default:
			if err := skipValue(dec); err != nil {
				return fmt.Errorf("terms: skipping category %q: %w", categoryName, err)
			}
		}
	}

	tok, err = dec.Token()
	if err != nil {
		return fmt.Errorf("terms: expected closing '}': %w", err)
	}
	if delim, ok := tok.(json.Delim); !ok || delim != '}' {
		return fmt.Errorf("terms: expected '}', got %v", tok)
	}

	return nil
}

func parseTermCategory(ctx context.Context, dec *json.Decoder, category string, products map[string]sourceProduct, emit func(sourceTerm) error) error {
	tok, err := dec.Token()
	if err != nil {
		return fmt.Errorf("terms.%s: expected opening '{': %w", category, err)
	}
	if delim, ok := tok.(json.Delim); !ok || delim != '{' {
		return fmt.Errorf("terms.%s: expected '{', got %v", category, tok)
	}

	for dec.More() {
		if err := ctx.Err(); err != nil {
			return err
		}

		tok, err = dec.Token()
		if err != nil {
			return fmt.Errorf("terms.%s: reading SKU key: %w", category, err)
		}
		sku, ok := tok.(string)
		if !ok {
			return fmt.Errorf("terms.%s: expected string SKU key, got %T", category, tok)
		}

		if _, hasProduct := products[sku]; !hasProduct {
			if err := skipValue(dec); err != nil {
				return fmt.Errorf("terms.%s: skipping unmatched SKU %q: %w", category, sku, err)
			}
			continue
		}

		if err := parseTermsForSKU(ctx, dec, category, sku, emit); err != nil {
			return err
		}
	}

	tok, err = dec.Token()
	if err != nil {
		return fmt.Errorf("terms.%s: expected closing '}': %w", category, err)
	}
	if delim, ok := tok.(json.Delim); !ok || delim != '}' {
		return fmt.Errorf("terms.%s: expected '}', got %v", category, tok)
	}

	return nil
}

func parseTermsForSKU(ctx context.Context, dec *json.Decoder, category, sku string, emit func(sourceTerm) error) error {
	tok, err := dec.Token()
	if err != nil {
		return fmt.Errorf("terms.%s.%s: expected opening '{': %w", category, sku, err)
	}
	if delim, ok := tok.(json.Delim); !ok || delim != '{' {
		return fmt.Errorf("terms.%s.%s: expected '{', got %v", category, sku, tok)
	}

	for dec.More() {
		if err := ctx.Err(); err != nil {
			return err
		}

		tok, err = dec.Token()
		if err != nil {
			return fmt.Errorf("terms.%s.%s: reading term key: %w", category, sku, err)
		}
		if _, ok := tok.(string); !ok {
			return fmt.Errorf("terms.%s.%s: expected string term key, got %T", category, sku, tok)
		}

		var rawTerm struct {
			OfferTermCode   string `json:"offerTermCode"`
			SKU             string `json:"sku"`
			EffectiveDate   string `json:"effectiveDate"`
			PriceDimensions map[string]struct {
				RateCode     string            `json:"rateCode"`
				Description  string            `json:"description"`
				Unit         string            `json:"unit"`
				BeginRange   string            `json:"beginRange"`
				EndRange     string            `json:"endRange"`
				PricePerUnit map[string]string `json:"pricePerUnit"`
			} `json:"priceDimensions"`
		}
		if err := dec.Decode(&rawTerm); err != nil {
			return fmt.Errorf("terms.%s.%s: decoding term: %w", category, sku, err)
		}
		if rawTerm.SKU == "" {
			return fmt.Errorf("terms.%s.%s: missing sku", category, sku)
		}
		if rawTerm.SKU != sku {
			return fmt.Errorf("terms.%s.%s: term sku %q does not match outer sku %q", category, sku, rawTerm.SKU, sku)
		}
		if rawTerm.OfferTermCode == "" {
			return fmt.Errorf("terms.%s.%s: missing offerTermCode", category, sku)
		}
		if len(rawTerm.PriceDimensions) == 0 {
			return fmt.Errorf("terms.%s.%s: missing priceDimensions", category, sku)
		}

		term := sourceTerm{
			OfferTermCode: rawTerm.OfferTermCode,
			SKU:           rawTerm.SKU,
			EffectiveDate: rawTerm.EffectiveDate,
			TermType:      category,
		}

		for _, rateCode := range sortedKeys(rawTerm.PriceDimensions) {
			dim := rawTerm.PriceDimensions[rateCode]
			if dim.RateCode == "" {
				return fmt.Errorf("terms.%s.%s: missing rateCode for price dimension %q", category, sku, rateCode)
			}
			if len(dim.PricePerUnit) == 0 {
				return fmt.Errorf("terms.%s.%s rate %s: missing pricePerUnit", category, sku, dim.RateCode)
			}
			term.PriceDimensions = append(term.PriceDimensions, sourcePriceDimension{
				RateCode:     dim.RateCode,
				Description:  dim.Description,
				Unit:         dim.Unit,
				BeginRange:   dim.BeginRange,
				EndRange:     dim.EndRange,
				PricePerUnit: dim.PricePerUnit,
			})
		}

		if err := emit(term); err != nil {
			return err
		}
	}

	tok, err = dec.Token()
	if err != nil {
		return fmt.Errorf("terms.%s.%s: expected closing '}': %w", category, sku, err)
	}
	if delim, ok := tok.(json.Delim); !ok || delim != '}' {
		return fmt.Errorf("terms.%s.%s: expected '}', got %v", category, sku, tok)
	}

	return nil
}

func skipValue(dec *json.Decoder) error {
	tok, err := dec.Token()
	if err != nil {
		return err
	}

	switch tok := tok.(type) {
	case json.Delim:
		switch tok {
		case '{':
			for dec.More() {
				if _, err := dec.Token(); err != nil {
					return err
				}
				if err := skipValue(dec); err != nil {
					return err
				}
			}
			if _, err := dec.Token(); err != nil {
				return err
			}
		case '[':
			for dec.More() {
				if err := skipValue(dec); err != nil {
					return err
				}
			}
			if _, err := dec.Token(); err != nil {
				return err
			}
		}
	}

	return nil
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
