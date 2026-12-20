// Package elasticache reads AWS Price List Bulk API offers for Amazon ElastiCache.
package elasticache

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"net/http"
	"slices"
	"strings"
	"time"

	"pricing-catalog/pkg/catalog"
	"pricing-catalog/pkg/connector"
)

const (
	service   = "AmazonElastiCache"
	sourceURL = "https://pricing.us-east-1.amazonaws.com/offers/v1.0/aws/" + service + "/current/index.json"
)

type Connector struct {
	reader io.Reader
	client *http.Client
}

// New reads a single offer from reader. With nil, each Fetch downloads the global offer.
func New(reader io.Reader) *Connector {
	return &Connector{reader: reader, client: &http.Client{Timeout: 2 * time.Minute}}
}

func (*Connector) Name() string { return "aws-elasticache" }

func (c *Connector) Fetch(ctx context.Context) ([]catalog.PricingRecord, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	r := c.reader
	if r == nil {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, sourceURL, nil)
		if err != nil {
			return nil, err
		}
		resp, err := c.client.Do(req)
		if err != nil {
			return nil, &connector.SourceError{Connector: c.Name(), Err: err}
		}
		defer resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			return nil, &connector.SourceError{Connector: c.Name(), Err: fmt.Errorf("HTTP %s", resp.Status)}
		}
		r = resp.Body
	}
	var data offer
	dec := json.NewDecoder(r)
	if err := dec.Decode(&data); err != nil {
		return nil, fmt.Errorf("decode ElastiCache offer: %w", err)
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, fmt.Errorf("unexpected data after ElastiCache offer")
	}
	return data.records(ctx)
}

type offer struct {
	OfferCode string
	Version   string
	Products  map[string]product
	Terms     map[string]map[string]map[string]term
}

type product struct {
	SKU           string
	ProductFamily string
	Attributes    map[string]string
}

type term struct {
	SKU             string
	OfferTermCode   string
	EffectiveDate   time.Time
	TermAttributes  map[string]string
	PriceDimensions map[string]rate
}

type rate struct {
	RateCode     string
	Description  string
	BeginRange   string
	EndRange     string
	Unit         string
	PricePerUnit map[string]string
	AppliesTo    []string
}

func (o offer) records(ctx context.Context) ([]catalog.PricingRecord, error) {
	if o.OfferCode != service {
		return nil, fmt.Errorf("expected %s offer, got %q", service, o.OfferCode)
	}
	var records []catalog.PricingRecord
	priced := make(map[string]bool)
	for _, kind := range slices.Sorted(maps.Keys(o.Terms)) {
		model, ok := map[string]string{"OnDemand": "on_demand", "Reserved": "reserved"}[kind]
		if !ok {
			return nil, fmt.Errorf("unsupported term type %q", kind)
		}
		bySKU := o.Terms[kind]
		for _, sku := range slices.Sorted(maps.Keys(bySKU)) {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			p := o.Products[sku]
			if sku == "" || p.SKU != sku || p.Attributes["servicecode"] != service || p.ProductFamily == "" || p.Attributes["cacheEngine"] == "" || p.Attributes["usagetype"] == "" {
				return nil, fmt.Errorf("missing or invalid ElastiCache product %q", sku)
			}
			if len(bySKU[sku]) == 0 {
				return nil, fmt.Errorf("%s: empty %s terms", sku, kind)
			}
			batch, err := p.prices(bySKU[sku], model, o.Version)
			if err != nil {
				return nil, err
			}
			records = append(records, batch...)
			priced[sku] = true
		}
	}
	if len(records) == 0 {
		return nil, fmt.Errorf("empty ElastiCache offer")
	}
	for sku := range o.Products {
		if !priced[sku] {
			return nil, fmt.Errorf("product %q has no terms", sku)
		}
	}
	return records, nil
}

func (p product) prices(terms map[string]term, model, version string) ([]catalog.PricingRecord, error) {
	var records []catalog.PricingRecord
	for _, key := range slices.Sorted(maps.Keys(terms)) {
		t := terms[key]
		if t.SKU != p.SKU || t.OfferTermCode == "" || key != p.SKU+"."+t.OfferTermCode || t.EffectiveDate.IsZero() || len(t.PriceDimensions) == 0 {
			return nil, fmt.Errorf("%s: invalid %s term %q", p.SKU, model, key)
		}
		if model == "reserved" && (t.TermAttributes["LeaseContractLength"] == "" || t.TermAttributes["PurchaseOption"] == "") {
			return nil, fmt.Errorf("%s: incomplete reservation", key)
		}
		for _, code := range slices.Sorted(maps.Keys(t.PriceDimensions)) {
			d := t.PriceDimensions[code]
			if d.RateCode != code || !strings.HasPrefix(code, key+".") || len(d.PricePerUnit) == 0 {
				return nil, fmt.Errorf("%s: invalid rate %q", key, code)
			}
			for _, currency := range slices.Sorted(maps.Keys(d.PricePerUnit)) {
				rec, err := normalize(p, t, d, model, currency, version)
				if err != nil {
					return nil, fmt.Errorf("rate %s: %w", code, err)
				}
				records = append(records, rec)
			}
		}
	}
	return records, nil
}
