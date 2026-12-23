// Package blobstorage ingests public Azure block blob retail pricing.
package blobstorage

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"pricing-catalog/pkg/catalog"
)

const Endpoint = "https://prices.azure.com/api/retail/prices"
const maxPageBytes = 16 << 20

var products = []string{"Blob Storage", "General Block Blob", "General Block Blob v2", "General Block Blob v2 Hierarchical Namespace", "Premium Block Blob", "Premium Block Blob v2 Hierarchical Namespace"}

// Connector is safe to reuse. Client and URL are injectable for offline tests.
// A zero Connector uses the public USD catalog and a bounded HTTP timeout.
type Connector struct {
	Client *http.Client
	URL    string
}

func New() *Connector           { return &Connector{} }
func (*Connector) Name() string { return "azure-blob-storage" }

type page struct {
	Items []item `json:"Items"`
	Next  string `json:"NextPageLink"`
}
type item struct {
	Currency  string      `json:"currencyCode"`
	Minimum   json.Number `json:"tierMinimumUnits"`
	Retail    json.Number `json:"retailPrice"`
	UnitPrice json.Number `json:"unitPrice"`
	Region    string      `json:"armRegionName"`
	Location  string      `json:"location"`
	Effective string      `json:"effectiveStartDate"`
	MeterID   string      `json:"meterId"`
	Meter     string      `json:"meterName"`
	ProductID string      `json:"productId"`
	SKUID     string      `json:"skuId"`
	Product   string      `json:"productName"`
	SKU       string      `json:"skuName"`
	Service   string      `json:"serviceName"`
	ServiceID string      `json:"serviceId"`
	Unit      string      `json:"unitOfMeasure"`
	Type      string      `json:"type"`
	Term      string      `json:"reservationTerm"`
	ARM       string      `json:"armSkuName"`
	Primary   *bool       `json:"isPrimaryMeterRegion"`
}

// Fetch retrieves every page before normalizing. Any failed page invalidates
// the entire refresh; a partial catalog is never returned.
func (c *Connector) Fetch(ctx context.Context) ([]catalog.PricingRecord, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	endpoint := c.URL
	if endpoint == "" {
		endpoint = Endpoint
	}
	base, err := url.Parse(endpoint)
	if err != nil || base.Host == "" || (base.Scheme != "https" && base.Scheme != "http") {
		return nil, fmt.Errorf("invalid pricing endpoint")
	}
	q := base.Query()
	clauses := make([]string, len(products))
	for i, p := range products {
		clauses[i] = "productName eq '" + p + "'"
	}
	q.Set("$filter", "serviceName eq 'Storage' and ("+strings.Join(clauses, " or ")+")")
	q.Set("currencyCode", "'USD'")
	base.RawQuery = q.Encode()
	next := base.String()
	client := c.Client
	if client == nil {
		client = &http.Client{Timeout: 30 * time.Second}
	}
	// Clone the client: redirects may not leave the public source origin.
	safeClient := *client
	safeClient.CheckRedirect = func(req *http.Request, via []*http.Request) error {
		if len(via) >= 10 || !sameOrigin(base, req.URL) {
			return fmt.Errorf("unsafe pricing redirect")
		}
		if client.CheckRedirect != nil {
			return client.CheckRedirect(req, via)
		}
		return nil
	}
	visited := map[string]bool{}
	var all []item
	for next != "" {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		u, err := base.Parse(next)
		if err != nil || !sameOrigin(base, u) || u.Path != base.Path || u.User != nil || u.Fragment != "" {
			return nil, fmt.Errorf("unsafe pagination URL")
		}
		next = u.String()
		if visited[next] {
			return nil, fmt.Errorf("pagination cycle")
		}
		visited[next] = true
		if len(visited) > 10000 {
			return nil, fmt.Errorf("pagination limit exceeded")
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, next, nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("Accept", "application/json")
		resp, err := safeClient.Do(req)
		if err != nil {
			return nil, fmt.Errorf("fetch Azure prices: %w", err)
		}
		data, readErr := io.ReadAll(io.LimitReader(resp.Body, maxPageBytes+1))
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			return nil, fmt.Errorf("Azure pricing HTTP %d", resp.StatusCode)
		}
		if readErr != nil {
			return nil, fmt.Errorf("read Azure prices: %w", readErr)
		}
		if len(data) > maxPageBytes {
			return nil, fmt.Errorf("pricing page too large")
		}
		var p page
		if err := json.Unmarshal(data, &p); err != nil {
			return nil, fmt.Errorf("decode Azure prices: %w", err)
		}
		if p.Items == nil {
			return nil, fmt.Errorf("missing Items array")
		}
		all = append(all, p.Items...)
		next = p.Next
	}
	return normalize(all, base.String())
}

func sameOrigin(a, b *url.URL) bool {
	return a.Scheme == b.Scheme && strings.EqualFold(a.Hostname(), b.Hostname()) && port(a) == port(b)
}
func port(u *url.URL) string {
	if u.Port() != "" {
		return u.Port()
	}
	if u.Scheme == "https" {
		return "443"
	}
	return "80"
}

// decimal expands JSON exponent notation without ever using floating point.
var decimalSyntax = regexp.MustCompile(`^[0-9]+(\.[0-9]+)?([eE][+-]?[0-9]+)?$`)

func decimal(n json.Number) (string, error) {
	s := n.String()
	if s == "" {
		return "", fmt.Errorf("missing decimal")
	}
	if !decimalSyntax.MatchString(s) {
		return "", fmt.Errorf("invalid non-negative decimal %q", s)
	}
	parts := strings.FieldsFunc(s, func(r rune) bool { return r == 'e' || r == 'E' })
	if len(parts) > 2 {
		return "", fmt.Errorf("invalid decimal %q", s)
	}
	exp := 0
	var err error
	if len(parts) == 2 {
		exp, err = strconv.Atoi(parts[1])
		if err != nil || exp > 1000 || exp < -1000 {
			return "", fmt.Errorf("invalid decimal exponent")
		}
	}
	mantissa := parts[0]
	if strings.HasPrefix(mantissa, "-") {
		return "", fmt.Errorf("negative decimal %q", s)
	}
	dot := strings.IndexByte(mantissa, '.')
	scale := 0
	if dot >= 0 {
		scale = len(mantissa) - dot - 1
		mantissa = strings.ReplaceAll(mantissa, ".", "")
	}
	for _, v := range mantissa {
		if v < '0' || v > '9' {
			return "", fmt.Errorf("invalid decimal %q", s)
		}
	}
	mantissa = strings.TrimLeft(mantissa, "0")
	if mantissa == "" {
		return "0", nil
	}
	scale -= exp
	if scale <= 0 {
		return mantissa + strings.Repeat("0", -scale), nil
	}
	var result string
	if scale >= len(mantissa) {
		result = "0." + strings.Repeat("0", scale-len(mantissa)) + mantissa
	} else {
		result = mantissa[:len(mantissa)-scale] + "." + mantissa[len(mantissa)-scale:]
	}
	return strings.TrimRight(strings.TrimRight(result, "0"), "."), nil
}

func normalize(items []item, source string) ([]catalog.PricingRecord, error) {
	records := []catalog.PricingRecord{}
	seen := map[string]catalog.PricingRecord{}
	for i, v := range items {
		supported := false
		for _, p := range products {
			if v.Product == p {
				supported = true
			}
		}
		if v.Service != "Storage" || !supported {
			continue
		}
		if v.ProductID == "" || v.SKUID == "" || v.MeterID == "" || v.Meter == "" || v.SKU == "" {
			return nil, fmt.Errorf("item %d: missing provider identity", i)
		}
		amount, err := decimal(v.Retail)
		if err != nil {
			return nil, fmt.Errorf("item %d price: %w", i, err)
		}
		min, err := decimal(v.Minimum)
		if err != nil {
			return nil, fmt.Errorf("item %d tier: %w", i, err)
		}
		model := ""
		switch v.Type {
		case "Consumption":
			model = "on_demand"
		case "Reservation":
			model = "committed"
		case "DevTestConsumption":
			model = "dev_test"
		default:
			return nil, fmt.Errorf("item %d: unsupported price type %q", i, v.Type)
		}
		if model == "committed" && v.Term == "" {
			return nil, fmt.Errorf("item %d: reservation term missing", i)
		}
		dims := map[string]string{"meter_id": v.MeterID, "meter_name": v.Meter, "sku_name": v.SKU, "currency": v.Currency, "price_type": v.Type}
		if v.Term != "" {
			dims["reservation_term"] = v.Term
		}
		if v.Primary != nil {
			dims["primary_meter_region"] = strconv.FormatBool(*v.Primary)
		}
		for _, tier := range []string{"Hot", "Cool", "Cold", "Archive", "Premium"} {
			if strings.HasPrefix(v.SKU, tier+" ") || v.SKU == tier {
				dims["access_tier"] = strings.ToLower(tier)
			}
		}
		for _, redundancy := range []string{"RA-GZRS", "RA-GRS", "GZRS", "GRS", "ZRS", "LRS"} {
			if strings.HasSuffix(v.SKU, " "+redundancy) {
				dims["redundancy"] = strings.ToLower(redundancy)
				break
			}
		}
		attrs := map[string]string{"location": v.Location, "service_id": v.ServiceID, "arm_sku_name": v.ARM}
		if v.UnitPrice != "" {
			unit, err := decimal(v.UnitPrice)
			if err != nil {
				return nil, fmt.Errorf("item %d unit price: %w", i, err)
			}
			attrs["unit_price"] = unit
		}
		r := catalog.PricingRecord{Provider: "azure", Product: v.Product, SKU: v.SKUID + "/" + v.MeterID, ProviderProductID: v.ProductID, ProviderSKUID: v.SKUID, Region: v.Region, PurchaseModel: model, BillingUnit: v.Unit, PricingDimension: v.Meter, Dimensions: dims, Attributes: attrs, Price: catalog.Money{Amount: amount, Currency: v.Currency}, Tier: &catalog.Tier{StartQuantity: min}, Source: catalog.Source{Type: "api", URL: source}}
		if v.Effective != "" {
			t, err := time.Parse(time.RFC3339, v.Effective)
			if err != nil {
				return nil, fmt.Errorf("item %d effective date: %w", i, err)
			}
			r.EffectiveFrom = &t
		}
		if err := catalog.ValidateRecord(r); err != nil {
			return nil, fmt.Errorf("item %d: %w", i, err)
		}
		key := catalog.RecordKey(r)
		if prev, ok := seen[key]; ok {
			a, _ := json.Marshal(prev)
			b, _ := json.Marshal(r)
			if string(a) != string(b) {
				return nil, fmt.Errorf("conflicting duplicate meter %s", v.MeterID)
			}
			continue
		}
		seen[key] = r
		records = append(records, r)
	}
	if len(records) == 0 {
		return nil, fmt.Errorf("no supported Azure block blob prices")
	}
	// Derive exclusive tier upper bounds only within the same full meter identity.
	groups := map[string][]int{}
	for i, r := range records {
		r.Tier = nil
		groups[catalog.RecordKey(r)] = append(groups[catalog.RecordKey(r)], i)
	}
	for _, indexes := range groups {
		sort.Slice(indexes, func(i, j int) bool {
			a, _ := new(big.Rat).SetString(records[indexes[i]].Tier.StartQuantity)
			b, _ := new(big.Rat).SetString(records[indexes[j]].Tier.StartQuantity)
			return a.Cmp(b) < 0
		})
		for i := 0; i+1 < len(indexes); i++ {
			records[indexes[i]].Tier.EndQuantity = records[indexes[i+1]].Tier.StartQuantity
		}
	}
	sort.Slice(records, func(i, j int) bool { return catalog.RecordKey(records[i]) < catalog.RecordKey(records[j]) })
	if err := catalog.ValidateRecords(records); err != nil {
		return nil, err
	}
	return records, nil
}
