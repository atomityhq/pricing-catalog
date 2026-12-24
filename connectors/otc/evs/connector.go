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

type Connector struct {
	reader io.Reader
}

func New(reader io.Reader) Connector {
	return Connector{reader: reader}
}

func (Connector) Name() string { return "otc-evs" }

func (c Connector) Fetch(ctx context.Context) ([]catalog.PricingRecord, error) {
	select {
	case <-ctx.Done():
		return nil, ctx.Err()
	default:
	}

	if c.reader == nil {
		return nil, fmt.Errorf("EVS source reader is nil")
	}

	decoder := json.NewDecoder(c.reader)
	var raw source
	if err := decoder.Decode(&raw); err != nil {
		return nil, fmt.Errorf("decode EVS source: %w", err)
	}

	var extra json.RawMessage
	if err := decoder.Decode(&extra); err != io.EOF {
		if err == nil {
			return nil, fmt.Errorf("EVS source contains multiple JSON values")
		}
		return nil, fmt.Errorf("decode trailing EVS source data: %w", err)
	}
	if raw.Provider == "" || raw.SourceURL == "" || raw.SourceType == "" {
		return nil, fmt.Errorf("EVS source is missing provider or source information")
	}
	if len(raw.Prices) == 0 {
		return nil, fmt.Errorf("EVS source has no prices")
	}

	records := make([]catalog.PricingRecord, 0, len(raw.Prices))
	for _, price := range raw.Prices {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		default:
		}

		attributes := price.Attributes
		if raw.SourceRevision != "" {
			if attributes == nil {
				attributes = make(map[string]string)
			}
			attributes["source_revision"] = raw.SourceRevision
		}

		record := catalog.PricingRecord{
			Provider:          strings.TrimSpace(raw.Provider),
			Product:           strings.TrimSpace(price.Product),
			SKU:               strings.TrimSpace(price.SKU),
			ProviderProductID: strings.TrimSpace(price.ProviderProduct),
			ProviderSKUID:     strings.TrimSpace(price.ProviderSKU),
			Region:            strings.ToLower(strings.TrimSpace(price.Region)),
			PurchaseModel:     strings.TrimSpace(price.PurchaseModel),
			BillingUnit:       strings.TrimSpace(price.BillingUnit),
			PricingDimension:  strings.TrimSpace(price.PricingDimension),
			Dimensions:        price.Dimensions,
			Price: catalog.Money{
				Amount:   strings.TrimSpace(price.Amount),
				Currency: strings.ToUpper(strings.TrimSpace(price.Currency)),
			},
			Tier:       price.Tier,
			Source:     catalog.Source{Type: strings.TrimSpace(raw.SourceType), URL: strings.TrimSpace(raw.SourceURL)},
			Attributes: attributes,
		}
		records = append(records, record)
	}

	sort.Slice(records, func(i, j int) bool {
		return catalog.RecordKey(records[i]) < catalog.RecordKey(records[j])
	})

	if err := catalog.ValidateRecords(records); err != nil {
		return nil, fmt.Errorf("validate EVS prices: %w", err)
	}
	return records, nil
}
