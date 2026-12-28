package cloudrun

import (
	"encoding/json"
	"time"
)

type apiResponse struct {
	SKUs          []sku  `json:"skus"`
	NextPageToken string `json:"nextPageToken"`
}

type sku struct {
	Name           string        `json:"name"`
	SKUID          string        `json:"skuId"`
	Description    string        `json:"description"`
	Category       category      `json:"category"`
	ServiceRegions []string      `json:"serviceRegions"`
	PricingInfo    []pricingInfo `json:"pricingInfo"`
}

type category struct {
	ServiceDisplayName string `json:"serviceDisplayName"`
	ResourceFamily     string `json:"resourceFamily"`
	ResourceGroup      string `json:"resourceGroup"`
	UsageType          string `json:"usageType"`
}

type pricingInfo struct {
	Summary                string            `json:"summary"`
	PricingExpression      pricingExpression `json:"pricingExpression"`
	CurrencyConversionRate json.Number       `json:"currencyConversionRate"`
	AggregationInfo        *aggregationInfo  `json:"aggregationInfo"`
	EffectiveTime          time.Time         `json:"effectiveTime"`
}

type pricingExpression struct {
	UsageUnit                string       `json:"usageUnit"`
	DisplayQuantity          json.Number  `json:"displayQuantity"`
	TieredRates              []tieredRate `json:"tieredRates"`
	UsageUnitDescription     string       `json:"usageUnitDescription"`
	BaseUnit                 string       `json:"baseUnit"`
	BaseUnitDescription      string       `json:"baseUnitDescription"`
	BaseUnitConversionFactor json.Number  `json:"baseUnitConversionFactor"`
}

type tieredRate struct {
	StartUsageAmount json.Number `json:"startUsageAmount"`
	UnitPrice        unitPrice   `json:"unitPrice"`
}

type unitPrice struct {
	CurrencyCode string `json:"currencyCode"`
	Units        int64  `json:"units,string"`
	Nanos        int32  `json:"nanos"`
}

type aggregationInfo struct {
	AggregationLevel    string `json:"aggregationLevel"`
	AggregationInterval string `json:"aggregationInterval"`
	AggregationCount    int32  `json:"aggregationCount"`
}
