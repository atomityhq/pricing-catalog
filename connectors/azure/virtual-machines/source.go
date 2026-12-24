package azurevirtualmachines

import (
	"encoding/json"
	"errors"
	"fmt"
)

// priceItem is one row of the Azure Retail Prices API.
//
// Numeric fields are json.Number, so prices keep the exact text Azure publishes
// and never pass through float64.
type priceItem struct {
	CurrencyCode         string        `json:"currencyCode"`
	TierMinimumUnits     json.Number   `json:"tierMinimumUnits"`
	RetailPrice          json.Number   `json:"retailPrice"`
	ARMRegionName        string        `json:"armRegionName"`
	Location             string        `json:"location"`
	EffectiveStartDate   string        `json:"effectiveStartDate"`
	EffectiveEndDate     string        `json:"effectiveEndDate"`
	MeterID              string        `json:"meterId"`
	MeterName            string        `json:"meterName"`
	ProductID            string        `json:"productId"`
	SKUID                string        `json:"skuId"`
	ProductName          string        `json:"productName"`
	SKUName              string        `json:"skuName"`
	ServiceName          string        `json:"serviceName"`
	UnitOfMeasure        string        `json:"unitOfMeasure"`
	Type                 string        `json:"type"`
	IsPrimaryMeterRegion bool          `json:"isPrimaryMeterRegion"`
	ARMSKUName           string        `json:"armSkuName"`
	ReservationTerm      string        `json:"reservationTerm"`
	SavingsPlan          []savingsPlan `json:"savingsPlan"`
}

// savingsPlan is a savings plan rate nested inside a pay-as-you-go row. The API
// only returns it for preview API versions.
type savingsPlan struct {
	RetailPrice json.Number `json:"retailPrice"`
	Term        string      `json:"term"`
}

// pricePage is one page of the API response.
type pricePage struct {
	Items        []priceItem `json:"Items"`
	NextPageLink string      `json:"NextPageLink"`
}

// decodePage parses one page. A response without an "Items" array is an error,
// so a broken response never looks like an empty catalog.
func decodePage(data []byte) (pricePage, error) {
	var page pricePage
	if err := json.Unmarshal(data, &page); err != nil {
		return pricePage{}, fmt.Errorf("decode Azure retail prices: %w", err)
	}
	if page.Items == nil {
		return pricePage{}, errors.New(`response has no "Items" array`)
	}
	return page, nil
}
