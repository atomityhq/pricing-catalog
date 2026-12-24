package ovhcloudcompute

import "encoding/json"

// The types in this file model only the parts of the OVHcloud catalog payload
// that the connector consumes. In particular, formattedPrice, tax and the
// per-addon precision field are deliberately absent: prices come from the
// exact integer price scaled by 1e-8, never from rendered/rounded strings or
// from the varying precision hint (see DESIGN.md).
type catalogFile struct {
	Locale catalogLocale `json:"locale"`
	Addons []addon       `json:"addons"`
}

type catalogLocale struct {
	CurrencyCode string `json:"currencyCode"`
	Subsidiary   string `json:"subsidiary"`
}

type addon struct {
	PlanCode                 string                    `json:"planCode"`
	InvoiceName              string                    `json:"invoiceName"`
	Product                  string                    `json:"product"`
	PricingType              string                    `json:"pricingType"`
	ConsumptionConfiguration *consumptionConfiguration `json:"consumptionConfiguration"`
	AddonFamilies            []addonFamily             `json:"addonFamilies"`
	Configurations           []configuration           `json:"configurations"`
	Pricings                 []pricing                 `json:"pricings"`
	Blobs                    *addonBlobs               `json:"blobs"`
}

type consumptionConfiguration struct {
	BillingStrategy string `json:"billingStrategy"`
	ProrataUnit     string `json:"prorataUnit"`
	PingEndPolicy   string `json:"pingEndPolicy"`
}

type addonFamily struct {
	Name      string   `json:"name"`
	Addons    []string `json:"addons"`
	Exclusive bool     `json:"exclusive"`
	Mandatory bool     `json:"mandatory"`
}

type configuration struct {
	Name   string   `json:"name"`
	Values []string `json:"values"`
}

type pricing struct {
	Phase        int               `json:"phase"`
	Commitment   int               `json:"commitment"`
	Mode         string            `json:"mode"`
	Strategy     string            `json:"strategy"`
	Price        int64             `json:"price"`
	Interval     int               `json:"interval"`
	IntervalUnit string            `json:"intervalUnit"`
	Quantity     pricingQuantity   `json:"quantity"`
	Promotions   []json.RawMessage `json:"promotions"`
}

// pricingQuantity uses pointers because the final tier of a tiered addon has a
// null maximum. A plain int64 would decode it as zero and silently close the
// open-ended tier.
type pricingQuantity struct {
	Min *int64 `json:"min"`
	Max *int64 `json:"max"`
}

type addonBlobs struct {
	Commercial *commercial `json:"commercial"`
	Tags       []string    `json:"tags"`
	Technical  *technical  `json:"technical"`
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

type technical struct {
	Name      string              `json:"name"`
	CPU       *technicalCPU       `json:"cpu"`
	Memory    *technicalMemory    `json:"memory"`
	GPU       *technicalGPU       `json:"gpu"`
	Storage   *technicalStorage   `json:"storage"`
	NVMe      *technicalStorage   `json:"nvme"`
	Bandwidth *technicalBandwidth `json:"bandwidth"`
	VRack     *technicalBandwidth `json:"vrack"`
	OS        *technicalOS        `json:"os"`
}

type technicalGPU struct {
	Model  string              `json:"model"`
	Number int                 `json:"number"`
	Memory *technicalGPUMemory `json:"memory"`
}

type technicalGPUMemory struct {
	Size      json.Number `json:"size"`
	Interface string      `json:"interface"`
}

type technicalCPU struct {
	Brand        string      `json:"brand"`
	Cores        int         `json:"cores"`
	Frequency    json.Number `json:"frequency"`
	MaxFrequency json.Number `json:"maxFrequency"`
	Model        string      `json:"model"`
	Threads      int         `json:"threads"`
	Type         string      `json:"type"`
}

type technicalMemory struct {
	Size     json.Number `json:"size"`
	SizeUnit string      `json:"sizeUnit"`
}

type technicalStorage struct {
	Disks []technicalDisk `json:"disks"`
	Raid  string          `json:"raid"`
}

type technicalDisk struct {
	Capacity   json.Number `json:"capacity"`
	Interface  string      `json:"interface"`
	IOPS       json.Number `json:"iops"`
	Number     *int        `json:"number"`
	Technology string      `json:"technology"`
}

type technicalBandwidth struct {
	Guaranteed bool        `json:"guaranteed"`
	Level      json.Number `json:"level"`
	Unlimited  bool        `json:"unlimited"`
}

type technicalOS struct {
	Family string `json:"family"`
}
