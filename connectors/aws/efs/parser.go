package efs

import (
	"encoding/json"
	"fmt"
	"maps"
	"math/big"
	"net/url"
	"slices"
	"strings"
	"time"

	"pricing-catalog/pkg/catalog"
)

type product struct {
	SKU           string            `json:"sku"`
	ProductFamily string            `json:"productFamily"`
	Attributes    map[string]string `json:"attributes"`
}

type term struct {
	SKU             string            `json:"sku"`
	OfferTermCode   string            `json:"offerTermCode"`
	EffectiveDate   *time.Time        `json:"effectiveDate"`
	TermAttributes  map[string]string `json:"termAttributes"`
	PriceDimensions map[string]rate   `json:"priceDimensions"`
}

type rate struct {
	AppliesTo    []string          `json:"appliesTo"`
	RateCode     string            `json:"rateCode"`
	Description  string            `json:"description"`
	BeginRange   string            `json:"beginRange"`
	EndRange     string            `json:"endRange"`
	Unit         string            `json:"unit"`
	PricePerUnit map[string]string `json:"pricePerUnit"`
}

func parseOffer(data []byte) ([]catalog.PricingRecord, error) {
	var offer struct {
		FormatVersion string                                `json:"formatVersion"`
		Version       string                                `json:"version"`
		OfferCode     string                                `json:"offerCode"`
		Products      map[string]product                    `json:"products"`
		Terms         map[string]map[string]map[string]term `json:"terms"`
	}
	if err := json.Unmarshal(data, &offer); err != nil {
		return nil, fmt.Errorf("decode EFS offer: %w", err)
	}
	if offer.OfferCode != "AmazonEFS" {
		return nil, fmt.Errorf("unexpected EFS offer code %q", offer.OfferCode)
	}
	if offer.FormatVersion != "v1.0" || offer.Version == "" {
		return nil, fmt.Errorf("invalid EFS offer format %q or version %q", offer.FormatVersion, offer.Version)
	}
	sourceURL := offerBaseURL + url.PathEscape(offer.Version) + "/index.json"
	onDemand := offer.Terms["OnDemand"]
	if len(offer.Terms) != 1 || len(onDemand) == 0 || len(onDemand) != len(offer.Products) {
		return nil, fmt.Errorf("expected matching EFS products and OnDemand terms")
	}

	var records []catalog.PricingRecord
	for _, sku := range slices.Sorted(maps.Keys(offer.Products)) {
		p := offer.Products[sku]
		if p.Attributes["servicecode"] != offer.OfferCode {
			return nil, fmt.Errorf("EFS product %q has invalid servicecode", sku)
		}
		terms := onDemand[sku]
		if p.SKU != sku || len(terms) == 0 {
			return nil, fmt.Errorf("EFS product %q has a mismatched SKU or missing terms", sku)
		}
		for _, termID := range slices.Sorted(maps.Keys(terms)) {
			t := terms[termID]
			if t.SKU != sku || t.OfferTermCode == "" || termID != sku+"."+t.OfferTermCode || len(t.PriceDimensions) == 0 {
				return nil, fmt.Errorf("invalid EFS term %q for SKU %q", termID, sku)
			}
			if t.EffectiveDate == nil || len(t.TermAttributes) != 0 {
				return nil, fmt.Errorf("missing effective date or unsupported conditions on EFS term %q", termID)
			}
			for _, code := range slices.Sorted(maps.Keys(t.PriceDimensions)) {
				r := t.PriceDimensions[code]
				dimensionID, belongsToTerm := strings.CutPrefix(code, termID+".")
				if !belongsToTerm || dimensionID == "" || r.RateCode != code {
					return nil, fmt.Errorf("invalid rate code %q for EFS term %q", code, termID)
				}
				record, err := normalizeRate(p, t, r, sourceURL)
				if err != nil {
					return nil, fmt.Errorf("EFS rate %q: %w", code, err)
				}
				records = append(records, record)
			}
		}
	}
	return records, nil
}

func normalizeRate(p product, t term, r rate, sourceURL string) (catalog.PricingRecord, error) {
	if len(r.AppliesTo) != 0 {
		return catalog.PricingRecord{}, fmt.Errorf("unsupported appliesTo restrictions")
	}
	amount, ok := r.PricePerUnit["USD"]
	if !ok || len(r.PricePerUnit) != 1 {
		return catalog.PricingRecord{}, fmt.Errorf("expected a USD price")
	}
	if r.EndRange == "" {
		return catalog.PricingRecord{}, fmt.Errorf("missing endRange")
	}
	tier := &catalog.Tier{StartQuantity: r.BeginRange}
	if r.EndRange != "Inf" {
		tier.EndQuantity = r.EndRange
	}
	dimensions := map[string]string{"rateCode": r.RateCode}
	for _, key := range []string{"storageClass", "accessType", "operation", "throughputClass"} {
		if value := p.Attributes[key]; value != "" {
			dimensions[key] = value
		}
	}
	record := catalog.PricingRecord{
		Provider:          "aws",
		Product:           p.Attributes["servicename"],
		SKU:               p.SKU,
		ProviderProductID: p.Attributes["servicecode"],
		ProviderSKUID:     p.SKU,
		Region:            p.Attributes["regionCode"],
		PurchaseModel:     "on_demand",
		BillingUnit:       r.Unit,
		PricingDimension:  p.Attributes["usagetype"],
		Dimensions:        dimensions,
		Price:             catalog.Money{Amount: amount, Currency: "USD"},
		Tier:              tier,
		EffectiveFrom:     t.EffectiveDate,
		Source:            catalog.Source{Type: "aws-price-list-json", URL: sourceURL},
		Attributes: map[string]string{
			"productFamily": p.ProductFamily,
			"offerTermCode": t.OfferTermCode,
			"description":   r.Description,
		},
	}
	if err := catalog.ValidateRecord(record); err != nil {
		return catalog.PricingRecord{}, err
	}
	if tier.EndQuantity != "" {
		// ValidateRecord has already checked that both quantities are decimal strings.
		start, _ := new(big.Rat).SetString(tier.StartQuantity)
		end, _ := new(big.Rat).SetString(tier.EndQuantity)
		if end.Cmp(start) <= 0 {
			return catalog.PricingRecord{}, fmt.Errorf("endRange must exceed beginRange")
		}
	}
	return record, nil
}
