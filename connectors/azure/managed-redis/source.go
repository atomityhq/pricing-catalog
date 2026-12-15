package azuremanagedredis

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
)

// retailPriceItem is one row of the Azure Retail Prices API.
//
// Numeric fields are json.Number, so prices keep the exact text published by
// Azure and never pass through float64.
//
// Reference: https://learn.microsoft.com/en-us/rest/api/cost-management/retail-prices/azure-retail-prices
type retailPriceItem struct {
	CurrencyCode         string      `json:"currencyCode"`
	TierMinimumUnits     json.Number `json:"tierMinimumUnits"`
	RetailPrice          json.Number `json:"retailPrice"`
	UnitPrice            json.Number `json:"unitPrice"`
	ARMRegionName        string      `json:"armRegionName"`
	Location             string      `json:"location"`
	EffectiveStartDate   string      `json:"effectiveStartDate"`
	EffectiveEndDate     string      `json:"effectiveEndDate"`
	MeterID              string      `json:"meterId"`
	MeterName            string      `json:"meterName"`
	ProductID            string      `json:"productId"`
	SKUID                string      `json:"skuId"`
	ProductName          string      `json:"productName"`
	SKUName              string      `json:"skuName"`
	ServiceName          string      `json:"serviceName"`
	ServiceID            string      `json:"serviceId"`
	ServiceFamily        string      `json:"serviceFamily"`
	UnitOfMeasure        string      `json:"unitOfMeasure"`
	Type                 string      `json:"type"`
	IsPrimaryMeterRegion *bool       `json:"isPrimaryMeterRegion"`
	ARMSKUName           string      `json:"armSkuName"`
	ReservationTerm      string      `json:"reservationTerm"`
}

// A nil Items slice means the array was missing or null. [] is a valid page.
type retailPricePage struct {
	Items              []*retailPriceItem `json:"Items"`
	NextPageLink       *string            `json:"NextPageLink"`
	Count              *int               `json:"Count"`
	BillingCurrency    string             `json:"BillingCurrency"`
	CustomerEntityID   string             `json:"CustomerEntityId"`
	CustomerEntityType string             `json:"CustomerEntityType"`
}

func decodePage(r io.Reader) (*retailPricePage, error) {
	dec := json.NewDecoder(r)
	var page retailPricePage
	if err := dec.Decode(&page); err != nil {
		return nil, fmt.Errorf("decode Azure Managed Redis retail prices: %w", err)
	}
	if page.Items == nil {
		return nil, errors.New(`Azure Managed Redis retail prices: missing or null "Items" array`)
	}
	for i, item := range page.Items {
		if item == nil {
			return nil, fmt.Errorf("Azure Managed Redis: null Items[%d]", i)
		}
	}
	if page.Count != nil && *page.Count < 0 {
		return nil, errors.New("Azure Managed Redis: negative Count")
	}
	var extra json.RawMessage
	if err := dec.Decode(&extra); err != io.EOF {
		if err != nil {
			return nil, fmt.Errorf("decode trailing Azure Managed Redis data: %w", err)
		}
		return nil, errors.New("Azure Managed Redis retail prices: unexpected trailing JSON value")
	}
	return &page, nil
}
