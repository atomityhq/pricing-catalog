// Package evs converts the published T Cloud Public EVS price-list export
// into canonical pricing records.
package evs

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"sort"
	"strings"

	"pricing-catalog/pkg/catalog"
)

type source struct {
	Provider       string        `json:"provider"`
	SourceURL      string        `json:"source_url"`
	SourceType     string        `json:"source_type"`
	SourceRevision string        `json:"source_revision"`
	Prices         []sourcePrice `json:"prices"`
}

type sourcePrice struct {
	Product          string            `json:"product"`
	SKU              string            `json:"sku"`
	ProviderProduct  string            `json:"provider_product_id"`
	ProviderSKU      string            `json:"provider_sku_id"`
	Region           string            `json:"region"`
	PurchaseModel    string            `json:"purchase_model"`
	BillingUnit      string            `json:"billing_unit"`
	PricingDimension string            `json:"pricing_dimension"`
	Amount           string            `json:"amount"`
	Currency         string            `json:"currency"`
	Dimensions       map[string]string `json:"dimensions,omitempty"`
	Attributes       map[string]string `json:"attributes,omitempty"`
	Tier             *catalog.Tier     `json:"tier,omitempty"`
}

// Connector reads a provider price-list representation and normalizes it.
// A reader is injected so callers can supply a captured export or refreshed
// representation without coupling normalization to a particular transport.
type Connector struct {
	reader io.Reader
}

// New constructs an EVS connector backed by reader.
func New(reader io.Reader) Connector {
	return Connector{reader: reader}
}

// Name returns the stable connector identifier.
func (Connector) Name() string { return "otc-evs" }

// Fetch parses the source and returns canonical records. It deliberately does
// not generate snapshots; the generic pipeline owns validation and snapshots.
func (c Connector) Fetch(ctx context.Context) ([]catalog.PricingRecord, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if c.reader == nil {
		return nil, fmt.Errorf("read EVS source: reader is nil")
	}

	decoder := json.NewDecoder(c.reader)
	var raw source
	if err := decoder.Decode(&raw); err != nil {
		return nil, fmt.Errorf("decode EVS source: %w", err)
	}
	var trailing any
	if err := decoder.Decode(&trailing); err != io.EOF {
		if err == nil {
			return nil, fmt.Errorf("decode EVS source: multiple JSON values")
		}
		return nil, fmt.Errorf("decode EVS source trailing data: %w", err)
	}

	raw.Provider = strings.TrimSpace(raw.Provider)
	raw.SourceURL = strings.TrimSpace(raw.SourceURL)
	raw.SourceType = strings.TrimSpace(raw.SourceType)
	if raw.Provider == "" || raw.SourceURL == "" || raw.SourceType == "" {
		return nil, fmt.Errorf("EVS source requires provider, source_url, and source_type")
	}
	if len(raw.Prices) == 0 {
		return nil, fmt.Errorf("EVS source contains no prices")
	}

	records := make([]catalog.PricingRecord, 0, len(raw.Prices))
	for i, price := range raw.Prices {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		region := strings.ToLower(strings.TrimSpace(price.Region))
		if region == "" {
			return nil, fmt.Errorf("price %d: region is required", i)
		}

		dimensions := cloneMap(price.Dimensions)
		attributes := cloneMap(price.Attributes)
		if raw.SourceRevision != "" {
			if attributes == nil {
				attributes = make(map[string]string, 1)
			}
			attributes["source_revision"] = raw.SourceRevision
		}

		record := catalog.PricingRecord{
			Provider:          raw.Provider,
			Product:           strings.TrimSpace(price.Product),
			SKU:               strings.TrimSpace(price.SKU),
			ProviderProductID: strings.TrimSpace(price.ProviderProduct),
			ProviderSKUID:     strings.TrimSpace(price.ProviderSKU),
			Region:            region,
			PurchaseModel:     strings.TrimSpace(price.PurchaseModel),
			BillingUnit:       strings.TrimSpace(price.BillingUnit),
			PricingDimension:  strings.TrimSpace(price.PricingDimension),
			Dimensions:        dimensions,
			Price: catalog.Money{
				Amount:   strings.TrimSpace(price.Amount),
				Currency: strings.ToUpper(strings.TrimSpace(price.Currency)),
			},
			Tier: price.Tier,
			Source: catalog.Source{
				Type: raw.SourceType,
				URL:  raw.SourceURL,
			},
			Attributes: attributes,
		}
		if err := catalog.ValidateRecord(record); err != nil {
			return nil, fmt.Errorf("normalize EVS price %d (%s): %w", i, price.SKU, err)
		}
		records = append(records, record)
	}

	sort.Slice(records, func(i, j int) bool {
		a, b := records[i], records[j]
		ak := a.Region + "|" + a.SKU + "|" + a.BillingUnit + "|" + a.PricingDimension
		bk := b.Region + "|" + b.SKU + "|" + b.BillingUnit + "|" + b.PricingDimension
		if ak != bk {
			return ak < bk
		}
		return a.Price.Amount < b.Price.Amount
	})
	if err := catalog.ValidateRecords(records); err != nil {
		return nil, fmt.Errorf("validate normalized EVS prices: %w", err)
	}
	return records, nil
}

func cloneMap(values map[string]string) map[string]string {
	if len(values) == 0 {
		return nil
	}
	clone := make(map[string]string, len(values))
	for key, value := range values {
		clone[key] = value
	}
	return clone
}
