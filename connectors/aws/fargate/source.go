package fargate

type awsOffer struct {
	FormatVersion   string                `json:"formatVersion"`
	OfferCode       string                `json:"offerCode"`
	Version         string                `json:"version"`
	PublicationDate string                `json:"publicationDate"`
	Products        map[string]awsProduct `json:"products"`
	Terms           awsTerms              `json:"terms"`
}

type awsProduct struct {
	SKU           string            `json:"sku"`
	ProductFamily string            `json:"productFamily"`
	Attributes    map[string]string `json:"attributes"`
}

type awsTerms struct {
	OnDemand map[string]map[string]awsTerm `json:"OnDemand"`
	Reserved map[string]map[string]awsTerm `json:"Reserved"`
}

type awsTerm struct {
	SKU             string                       `json:"sku"`
	OfferTermCode   string                       `json:"offerTermCode"`
	EffectiveDate   string                       `json:"effectiveDate"`
	PriceDimensions map[string]awsPriceDimension `json:"priceDimensions"`
	TermAttributes  map[string]string            `json:"termAttributes"`
}

type awsPriceDimension struct {
	RateCode     string            `json:"rateCode"`
	Description  string            `json:"description"`
	Unit         string            `json:"unit"`
	BeginRange   string            `json:"beginRange"`
	EndRange     string            `json:"endRange"`
	PricePerUnit map[string]string `json:"pricePerUnit"`
	AppliesTo    []string          `json:"appliesTo"`
}

type spotOffer struct {
	Metadata map[string]string `json:"metadata"`
	Prices   []spotPrice       `json:"prices"`
}

type spotPrice struct {
	ID         string            `json:"id"`
	Unit       string            `json:"unit"`
	Price      map[string]string `json:"price"`
	Attributes map[string]string `json:"attributes"`
}
