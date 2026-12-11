package cloudfront

import (
	"encoding/json"
	"fmt"

	"pricing-catalog/pkg/catalog"
)

// The structs below mirror the AWS Price List JSON. They hold no logic; they
// only describe the shape of the file.

type offer struct {
	OfferCode string             `json:"offerCode"`
	Products  map[string]product `json:"products"`
	// terms -> term type ("OnDemand") -> product SKU -> "<sku>.<termCode>" -> term
	Terms map[string]map[string]map[string]term `json:"terms"`
}

type product struct {
	SKU           string            `json:"sku"`
	ProductFamily string            `json:"productFamily"`
	Attributes    map[string]string `json:"attributes"`
}

type term struct {
	OfferTermCode   string                    `json:"offerTermCode"`
	EffectiveDate   string                    `json:"effectiveDate"`
	PriceDimensions map[string]priceDimension `json:"priceDimensions"`
	TermAttributes  map[string]string         `json:"termAttributes"`
}

type priceDimension struct {
	RateCode     string            `json:"rateCode"`
	Description  string            `json:"description"`
	BeginRange   string            `json:"beginRange"`
	EndRange     string            `json:"endRange"`
	Unit         string            `json:"unit"`
	PricePerUnit map[string]string `json:"pricePerUnit"`
	AppliesTo    []string          `json:"appliesTo"`
}

// parseOffer is the single entry point Fetch uses: raw bytes in, canonical
// records out.
func parseOffer(data []byte) ([]catalog.PricingRecord, error) {
	var o offer
	if err := json.Unmarshal(data, &o); err != nil {
		return nil, fmt.Errorf("decode CloudFront offer: %w", err)
	}
	return normalize(o)
}
