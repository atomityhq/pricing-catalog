package gcpmemorystore

import "encoding/json"

// gcpResponse is one page of the Cloud Billing Catalog API v1
// services.skus.list response.
type gcpResponse struct {
	Skus          []gcpSKU `json:"skus"`
	NextPageToken string   `json:"nextPageToken"`
}

// gcpSKU is a single billable SKU returned by the Cloud Billing Catalog API.
//
// Name carries the full resource name
// ("services/<service-id>/skus/<sku-id>"), which is how the owning Cloud
// Billing service is recovered for ProviderProductID and Source.URL.
type gcpSKU struct {
	Name                string           `json:"name"`
	SKUID               string           `json:"skuId"`
	Description         string           `json:"description"`
	Category            gcpCategory      `json:"category"`
	ServiceRegions      []string         `json:"serviceRegions"`
	PricingInfo         []gcpPricingInfo `json:"pricingInfo"`
	ServiceProviderName string           `json:"serviceProviderName"`
	GeoTaxonomy         gcpGeoTaxonomy   `json:"geoTaxonomy"`
}

// gcpCategory classifies a SKU into a service, resource family and group, and
// records the usage (purchase) model.
type gcpCategory struct {
	ServiceDisplayName string `json:"serviceDisplayName"`
	ResourceFamily     string `json:"resourceFamily"`
	ResourceGroup      string `json:"resourceGroup"`
	UsageType          string `json:"usageType"`
}

// gcpPricingInfo holds one effective-time price entry for a SKU.
type gcpPricingInfo struct {
	EffectiveTime          string               `json:"effectiveTime"`
	Summary                string               `json:"summary"`
	PricingExpression      gcpPricingExpression `json:"pricingExpression"`
	AggregationInfo        gcpAggregationInfo   `json:"aggregationInfo"`
	CurrencyConversionRate json.Number          `json:"currencyConversionRate"`
}

// gcpPricingExpression defines the billing unit and the tiered unit rates of a
// SKU.
type gcpPricingExpression struct {
	UsageUnit                string        `json:"usageUnit"`
	DisplayQuantity          json.Number   `json:"displayQuantity"`
	TieredRates              []gcpTierRate `json:"tieredRates"`
	UsageUnitDescription     string        `json:"usageUnitDescription"`
	BaseUnit                 string        `json:"baseUnit"`
	BaseUnitDescription      string        `json:"baseUnitDescription"`
	BaseUnitConversionFactor json.Number   `json:"baseUnitConversionFactor"`
}

// gcpTierRate is one quantity bracket inside a pricing expression. GCP only
// publishes the lower bound of each bracket.
type gcpTierRate struct {
	StartUsageAmount json.Number `json:"startUsageAmount"`
	UnitPrice        gcpMoney    `json:"unitPrice"`
}

// gcpMoney is a monetary value split into whole units and nano fractions
// (10^-9). It is the reason prices can be formatted without float64.
type gcpMoney struct {
	CurrencyCode string `json:"currencyCode"`
	Units        string `json:"units"`
	Nanos        int32  `json:"nanos"`
}

// gcpAggregationInfo describes the level and interval over which usage is
// aggregated before tiers are applied.
type gcpAggregationInfo struct {
	AggregationLevel    string `json:"aggregationLevel"`
	AggregationInterval string `json:"aggregationInterval"`
	AggregationCount    int    `json:"aggregationCount"`
}

// gcpGeoTaxonomy describes the geographic scope of a SKU.
type gcpGeoTaxonomy struct {
	Type    string   `json:"type"`
	Regions []string `json:"regions"`
}
