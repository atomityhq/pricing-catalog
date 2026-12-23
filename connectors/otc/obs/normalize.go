package obs

import (
	"fmt"
	"regexp"
	"sort"
	"strings"

	"pricing-catalog/pkg/catalog"
)

const (
	providerName  = "otc"
	productName   = "Object Storage Service"
	purchaseModel = "on_demand"
	sourceType    = "api"
	sourceBaseURL = "https://calculator.otc-service.com/en/open-telekom-price-api/?serviceName="

	// openEnded is the smallest "upTo" value that means "no upper limit".
	openEnded = 999999999999
)

var (
	amountPattern   = regexp.MustCompile(`^(0|[1-9][0-9]*)(\.[0-9]+)?$`)
	currencyPattern = regexp.MustCompile(`^[A-Z]{3}$`)
)

// storageClass maps the API service name to the storage class.
var storageClass = map[string]string{
	"obs":  "standard",
	"woss": "warm",
	"coss": "cold",
}

// minStorageDays is the minimum storage period OTC states for each class
// (service description, section 6.1.2). Standard has none.
var minStorageDays = map[string]string{
	"woss": "30",
	"coss": "90",
}

// kind says what a group of price items means in the catalog.
type kind struct {
	dimension string
	unit      string
	detail    map[string]string
}

// kinds is keyed by IDGroupTiered for tiered items and by IDGroup otherwise.
// An item whose key is missing here makes normalization fail on purpose.
var kinds = map[string]kind{
	// Storage
	"OTC_OBST_SP":    {dimension: "storage", unit: "GB-month"},
	"OTC_OBSWM_SP":   {dimension: "storage", unit: "GB-month"},
	"OTC_OBSCD_SP":   {dimension: "storage", unit: "GB-month"},
	"OTC_OBSS3CD_SP": {dimension: "storage", unit: "GB-month", detail: map[string]string{"component": "object_storage_buffer"}},

	// Requests (the price is per 1000 requests)
	"OTC_OBST_REQ":  {dimension: "requests", unit: "1000-requests"},
	"OTC_OBSWM_REQ": {dimension: "requests", unit: "1000-requests"},
	"OTC_OBSCD_REQ": {dimension: "requests", unit: "1000-requests"},
	"OTC_OBSWM_TR":  {dimension: "requests", unit: "1000-requests", detail: map[string]string{"request_type": "transition"}},
	"OTC_OBSCD_TR":  {dimension: "requests", unit: "1000-requests", detail: map[string]string{"request_type": "transition"}},

	// Early deletion
	"OTC_OBSWM_ELDEL": {dimension: "early_deletion", unit: "GB-month"},
	"OTC_OBSCD_ELDEL": {dimension: "early_deletion", unit: "GB-month"},

	// Outbound to the internet (tiered, shared by all three services)
	"OTC_OBST_OUTB": {dimension: "data_transfer", unit: "GB", detail: map[string]string{"direction": "out", "traffic_scope": "internet"}},

	// Other traffic
	"OTC_OBST_OUTB_I":    {dimension: "data_transfer", unit: "GB", detail: map[string]string{"direction": "out", "traffic_scope": "internal"}},
	"OTC_OBST_INB":       {dimension: "data_transfer", unit: "GB", detail: map[string]string{"direction": "in", "traffic_scope": "internet"}},
	"OTC_OBST_INB_I":     {dimension: "data_transfer", unit: "GB", detail: map[string]string{"direction": "in", "traffic_scope": "internal"}},
	"OTC_OBSCRR_INB":     {dimension: "data_transfer", unit: "GB", detail: map[string]string{"direction": "in", "traffic_scope": "cross_region"}},
	"OTC_OBSCRR_OUTB":    {dimension: "data_transfer", unit: "GB", detail: map[string]string{"direction": "out", "traffic_scope": "cross_region"}},
	"OTC_OBSWMCRR_OUTB":  {dimension: "data_transfer", unit: "GB", detail: map[string]string{"direction": "out", "traffic_scope": "cross_region"}},
	"OTC_OBSS3CD_OUTB":   {dimension: "data_transfer", unit: "GB", detail: map[string]string{"direction": "out", "traffic_scope": "internet"}},
	"OTC_OBSS3CD_OUTB_I": {dimension: "data_transfer", unit: "GB", detail: map[string]string{"direction": "out", "traffic_scope": "internal"}},

	// Retrieval and restore
	"OTC_OBSWM_RTSZ":    {dimension: "retrieval", unit: "GB", detail: map[string]string{"retrieval_type": "restore_volume"}},
	"OTC_OBSCD_RTSD":    {dimension: "retrieval", unit: "1000-requests", detail: map[string]string{"retrieval_type": "restore_request", "restore_speed": "standard"}},
	"OTC_OBSCD_RTEX":    {dimension: "retrieval", unit: "1000-requests", detail: map[string]string{"retrieval_type": "restore_request", "restore_speed": "expedited"}},
	"OTC_OBSCD_RTBK":    {dimension: "retrieval", unit: "1000-requests", detail: map[string]string{"retrieval_type": "restore_request", "restore_speed": "bulk"}},
	"OTC_OBSCD_RTSZ":    {dimension: "retrieval", unit: "GB", detail: map[string]string{"retrieval_type": "restore_volume", "restore_speed": "standard"}},
	"OTC_OBSCD_RTEZ":    {dimension: "retrieval", unit: "GB", detail: map[string]string{"retrieval_type": "restore_volume", "restore_speed": "expedited"}},
	"OTC_OBSCD_RTBZ":    {dimension: "retrieval", unit: "GB", detail: map[string]string{"retrieval_type": "restore_volume", "restore_speed": "bulk"}},
	"OTC_OBSCD_RTSZ_DA": {dimension: "retrieval", unit: "GB-month", detail: map[string]string{"retrieval_type": "direct_access"}},
}

// hasMinimumPeriod reports whether the minimum storage period applies to a
// price group. It applies to storage and early deletion prices, but not to the
// Cold object storage buffer, which the official text does not tie to it.
func hasMinimumPeriod(k kind) bool {
	if k.dimension != "storage" && k.dimension != "early_deletion" {
		return false
	}
	return k.detail["component"] != "object_storage_buffer"
}

// sourceURL returns the API address a service's prices come from.
func sourceURL(service string) string {
	return sourceBaseURL + service
}

// splitPrice turns "0.012650 EUR" into "0.012650" and "EUR".
func splitPrice(raw string) (amount, currency string, err error) {
	parts := strings.Fields(raw)
	if len(parts) != 2 {
		return "", "", fmt.Errorf("price %q: want \"<amount> <currency>\"", raw)
	}
	amount, currency = parts[0], parts[1]
	if !amountPattern.MatchString(amount) {
		return "", "", fmt.Errorf("price %q: invalid amount %q", raw, amount)
	}
	if !currencyPattern.MatchString(currency) {
		return "", "", fmt.Errorf("price %q: invalid currency %q", raw, currency)
	}
	return amount, currency, nil
}

// tierFor returns the quantity tier of a price item, or nil for a single price.
// OTC publishes inclusive whole-number boundaries, which are copied unchanged.
func tierFor(item PriceItem) (*catalog.Tier, error) {
	if item.IDGroupTiered == "" {
		return nil, nil
	}

	start := item.FromOn.String()
	if !amountPattern.MatchString(start) {
		return nil, fmt.Errorf("item %s: invalid fromOn %q", item.ID, start)
	}

	upTo, err := item.UpTo.Int64()
	if err != nil {
		return nil, fmt.Errorf("item %s: invalid upTo %q: %w", item.ID, item.UpTo.String(), err)
	}

	tier := &catalog.Tier{StartQuantity: start}
	if upTo < openEnded {
		tier.EndQuantity = item.UpTo.String()
	}
	return tier, nil
}

// normalizeItem converts one price item into a canonical pricing record.
func normalizeItem(item PriceItem, service string) (catalog.PricingRecord, error) {
	class, ok := storageClass[service]
	if !ok {
		return catalog.PricingRecord{}, fmt.Errorf("item %s: unknown service %q", item.ID, service)
	}

	key := item.IDGroupTiered
	if key == "" {
		key = item.IDGroup
	}
	k, ok := kinds[key]
	if !ok {
		return catalog.PricingRecord{}, fmt.Errorf("item %s: unsupported price group %q", item.ID, key)
	}

	amount, currency, err := splitPrice(item.PriceAmount)
	if err != nil {
		return catalog.PricingRecord{}, fmt.Errorf("item %s: %w", item.ID, err)
	}
	if currency != item.Currency {
		return catalog.PricingRecord{}, fmt.Errorf("item %s: price currency %q differs from item currency %q", item.ID, currency, item.Currency)
	}

	tier, err := tierFor(item)
	if err != nil {
		return catalog.PricingRecord{}, err
	}

	dims := map[string]string{"storage_class": class}
	for name, value := range k.detail {
		dims[name] = value
	}

	attrs := map[string]string{
		"product_name": item.ProductName,
		"source_unit":  item.Unit,
		"id_group":     key,
		"from_on":      item.FromOn.String(),
		"up_to":        item.UpTo.String(),
	}
	if days, ok := minStorageDays[service]; ok && hasMinimumPeriod(k) {
		attrs["minimum_storage_duration_days"] = days
	}

	return catalog.PricingRecord{
		Provider:          providerName,
		Product:           productName,
		SKU:               item.ID,
		ProviderProductID: item.ProductID,
		ProviderSKUID:     item.ID,
		Region:            item.Region,
		PurchaseModel:     purchaseModel,
		BillingUnit:       k.unit,
		PricingDimension:  k.dimension,
		Dimensions:        dims,
		Price:             catalog.Money{Amount: amount, Currency: currency},
		Tier:              tier,
		Source:            catalog.Source{Type: sourceType, URL: sourceURL(service)},
		Attributes:        attrs,
	}, nil
}

// normalizeAll converts every item of one service. Any failure stops the
// whole run, so the caller never receives partial data.
func normalizeAll(items []PriceItem, service string) ([]catalog.PricingRecord, error) {
	records := make([]catalog.PricingRecord, 0, len(items))
	for _, item := range items {
		record, err := normalizeItem(item, service)
		if err != nil {
			return nil, err
		}
		records = append(records, record)
	}

	sort.Slice(records, func(i, j int) bool { return records[i].SKU < records[j].SKU })
	return records, nil
}
