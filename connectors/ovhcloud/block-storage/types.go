package ovhcloudblockstorage

import "encoding/json"

// catalogResponse is the subset of the OVHcloud order catalog this connector
// reads. Unknown fields are ignored.
type catalogResponse struct {
	Locale *catalogLocale `json:"locale"`
	Addons []addon        `json:"addons"`
}

type catalogLocale struct {
	CurrencyCode string `json:"currencyCode"`
}

// addon is one catalog plan (one SKU). Block storage SKUs are addons whose
// product starts with "publiccloud-volume-".
type addon struct {
	PlanCode                 string                   `json:"planCode"`
	InvoiceName              string                   `json:"invoiceName"`
	Product                  string                   `json:"product"`
	PricingType              string                   `json:"pricingType"`
	ConsumptionConfiguration consumptionConfiguration `json:"consumptionConfiguration"`
	Pricings                 []pricing                `json:"pricings"`
	Configurations           []configuration          `json:"configurations"`
	Blobs                    *blobs                   `json:"blobs"`
}

type consumptionConfiguration struct {
	BillingStrategy string `json:"billingStrategy"`
	ProrataUnit     string `json:"prorataUnit"`
}

// pricing is one price entry of an addon. Prices are integers in units of
// 1/100,000,000 of the catalog currency (see priceScale in normalize.go).
// json.Number is used so no value ever passes through float64.
type pricing struct {
	Phase        int         `json:"phase"`
	Capacities   []string    `json:"capacities"`
	Commitment   int         `json:"commitment"`
	Interval     int         `json:"interval"`
	IntervalUnit string      `json:"intervalUnit"`
	Quantity     quantity    `json:"quantity"`
	Price        json.Number `json:"price"`
	Tax          json.Number `json:"tax"`
	Mode         string      `json:"mode"`
	Strategy     string      `json:"strategy"`
	Type         string      `json:"type"`
}

// quantity is the volume range a price entry applies to. Max is null for an
// open-ended range.
type quantity struct {
	Min json.Number  `json:"min"`
	Max *json.Number `json:"max"`
}

type configuration struct {
	Name   string   `json:"name"`
	Values []string `json:"values"`
}

type blobs struct {
	Technical *technical `json:"technical"`
}

type technical struct {
	Name      string       `json:"name"`
	Bandwidth *bandwidth   `json:"bandwidth"`
	Volume    *volumeSpecs `json:"volume"`
}

type bandwidth struct {
	Guaranteed bool        `json:"guaranteed"`
	Level      json.Number `json:"level"`
	Max        json.Number `json:"max"`
	MaxUnit    string      `json:"maxUnit"`
	Unit       string      `json:"unit"`
}

type volumeSpecs struct {
	Capacity *capacity `json:"capacity"`
	IOPS     *iops     `json:"iops"`
}

type capacity struct {
	Max json.Number `json:"max"`
}

type iops struct {
	Guaranteed bool        `json:"guaranteed"`
	Level      json.Number `json:"level"`
	Max        json.Number `json:"max"`
	MaxUnit    string      `json:"maxUnit"`
	Unit       string      `json:"unit"`
}
