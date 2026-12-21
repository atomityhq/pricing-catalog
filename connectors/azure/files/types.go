// This file defines the data structures for Azure pricing data

package files

import "encoding/json"

type PricePage struct {
	Items        []PriceItem `json:"Items"`
	NextPageLink string      `json:"NextPageLink"`
}

type PriceItem struct {
	ProductName     string      `json:"productName"`
	ProductID       string      `json:"productId"`
	SKUName         string      `json:"skuName"`
	SKUID           string      `json:"skuId"`
	MeterName       string      `json:"meterName"`
	MeterID         string      `json:"meterId"`
	Region          string      `json:"armRegionName"`
	Currency        string      `json:"currencyCode"`
	Price           json.Number `json:"retailPrice"`
	Unit            string      `json:"unitOfMeasure"`
	Type            string      `json:"type"`
	TierMinimum     json.Number `json:"tierMinimumUnits"`
	ReservationTerm string      `json:"reservationTerm"`
	EffectiveStart  string      `json:"effectiveStartDate"`
	EffectiveEnd    string      `json:"effectiveEndDate"`
}
