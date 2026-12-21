package ovhcloudobjectstorage

// The types in this file model only the parts of the OVHcloud catalog payload
// that the connector consumes. Fields such as precision, formattedPrice and
// display are deliberately absent: not decoding them is how the connector
// refuses to trust values that are rounded or wrong (see DESIGN.md).
type catalogFile struct {
	Locale catalogLocale `json:"locale"`
	Addons []addon       `json:"addons"`
}

type catalogLocale struct {
	CurrencyCode string `json:"currencyCode"`
	Subsidiary   string `json:"subsidiary"`
}

type addon struct {
	PlanCode                 string                   `json:"planCode"`
	InvoiceName              string                   `json:"invoiceName"`
	Product                  string                   `json:"product"`
	PricingType              string                   `json:"pricingType"`
	ConsumptionConfiguration consumptionConfiguration `json:"consumptionConfiguration"`
	Blobs                    addonBlobs               `json:"blobs"`
	Pricings                 []pricing                `json:"pricings"`
}

type consumptionConfiguration struct {
	BillingStrategy string `json:"billingStrategy"`
	ProrataUnit     string `json:"prorataUnit"`
}

type addonBlobs struct {
	Commercial commercial `json:"commercial"`
}

type commercial struct {
	Brick        string          `json:"brick"`
	BrickSubtype string          `json:"brickSubtype"`
	Name         string          `json:"name"`
	Price        commercialPrice `json:"price"`
}

type commercialPrice struct {
	Unit     string `json:"unit"`
	Interval string `json:"interval"`
}

type pricing struct {
	Phase      int             `json:"phase"`
	Commitment int             `json:"commitment"`
	Mode       string          `json:"mode"`
	Strategy   string          `json:"strategy"`
	Price      int64           `json:"price"`
	Quantity   pricingQuantity `json:"quantity"`
}

// pricingQuantity uses pointers because the final tier of a tiered addon has a
// null maximum. A plain int64 would decode it as zero and silently close the
// open-ended tier.
type pricingQuantity struct {
	Min *int64 `json:"min"`
	Max *int64 `json:"max"`
}
