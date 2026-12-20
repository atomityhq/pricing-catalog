package elasticache

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"reflect"
	"strings"
	"testing"

	"pricing-catalog/pkg/catalog"
	"pricing-catalog/pkg/connector"
	"pricing-catalog/pkg/connector/testkit"
)

func fixture(t *testing.T) []byte {
	t.Helper()
	b, err := os.ReadFile("testdata/offer.json")
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestConnectorContract(t *testing.T) {
	data := fixture(t)
	records := testkit.AssertConnectorContract(t, func() connector.Connector { return New(bytes.NewReader(data)) })
	if len(records) != 21 {
		t.Fatalf("got %d rates, want 21", len(records))
	}
	onDemand := map[string]catalog.PricingRecord{}
	reserved := map[string]string{}
	for _, r := range records {
		if r.Provider != "aws" || r.Product != "Amazon ElastiCache" || r.ProviderProductID != service || r.ProviderSKUID != r.SKU || r.Source.URL != sourceURL || r.Price.Currency != "USD" || r.EffectiveFrom == nil || r.Attributes["version"] != "20261210175511" {
			t.Fatalf("lost product or source information: %+v", r)
		}
		if r.BillingUnit == "Quantity" {
			if r.Tier != nil || r.PricingDimension != "upfront_fee" {
				t.Fatalf("unexpected upfront fee: %+v", r)
			}
		} else if r.Tier == nil || *r.Tier != (catalog.Tier{StartQuantity: "0"}) {
			t.Fatalf("unexpected usage range: %+v", r)
		}
		if r.PurchaseModel == "on_demand" {
			onDemand[r.SKU] = r
			continue
		}
		d := r.Dimensions
		if r.PurchaseModel != "reserved" || r.SKU != "8D4S82BF99GDFJBY" || d["OfferingClass"] != "standard" || d["instanceType"] != "cache.m6g.large" || r.Region != "us-east-1" {
			t.Fatalf("unexpected reservation: %+v", r)
		}
		reserved[d["LeaseContractLength"]+" "+d["PurchaseOption"]+" "+r.BillingUnit] = r.Price.Amount
	}
	want := map[string]string{
		"1yr No Upfront Hrs": "0.0816000000", "3yr No Upfront Hrs": "0.0616000000",
		"1yr All Upfront Hrs": "0.0000000000", "3yr All Upfront Hrs": "0.0000000000",
		"1yr All Upfront Quantity": "661.6", "3yr All Upfront Quantity": "1406.4",
		"1yr Partial Upfront Hrs": "0.0392000000", "3yr Partial Upfront Hrs": "0.0288000000",
		"1yr Partial Upfront Quantity": "337.6", "3yr Partial Upfront Quantity": "748",
	}
	if !reflect.DeepEqual(reserved, want) {
		t.Errorf("reservation components: got %v, want %v", reserved, want)
	}
	for _, tc := range []struct{ sku, engine, meter, unit, amount string }{
		{"WW2TZ2AB7DE92568", "Memcached", "node_hours", "Hrs", "0.1490000000"},
		{"BCWUFWUMAS4WVJ4Q", "Redis", "node_hours", "Hrs", "0.1490000000"},
		{"8D4S82BF99GDFJBY", "Valkey", "node_hours", "Hrs", "0.1192000000"},
		{"R9M9AUZHY8MBH3TC", "Valkey", "node_hours", "Hrs", "1.2480000000"},
		{"3RCMQJ2SRMSDWXN4", "Valkey", "serverless_ecpu", "ElastiCacheProcessingUnit", "0.0000000031"},
		{"CSYRXDCZDY5NBDAC", "Memcached", "serverless_storage", "GB-Hours", "0.1400000000"},
		{"563DHBH2Y8X6AKNM", "Valkey", "serverless_backup", "GB-months", "0.0850000000"},
		{"AYXQHPEAR75KB3SD", "Valkey", "backup_storage", "GB-Mo", "0.0850000000"},
		{"F4V68Y2QSDNAWT4P", "Valkey", "global_datastore_transfer", "GigaBytes", "0.0200000000"},
		{"NVYXW7V8NF94DQWU", "Redis", "extended_support", "Hrs", "3.4940000000"},
		{"3AMMDMTDQZ8D43AF", "Valkey", "sync_durability", "Hrs", "0.2835000000"},
	} {
		r := onDemand[tc.sku]
		if r.Dimensions["cache_engine"] != tc.engine || r.PricingDimension != tc.meter || r.BillingUnit != tc.unit || r.Price.Amount != tc.amount {
			t.Errorf("want %+v, got %+v", tc, r)
		}
	}
	if onDemand["R9M9AUZHY8MBH3TC"].Dimensions["ssd"] != "199.07 GiB" || onDemand["3RCMQJ2SRMSDWXN4"].Region != "af-south-1" {
		t.Error("lost SSD capacity or region")
	}
}

func TestCurrenciesAndBoundedRange(t *testing.T) {
	data := strings.Replace(string(fixture(t)), `"USD": "0.0000000031"`, `"USD": "0.0000000031", "EUR": "0.0000000029"`, 1)
	data = strings.Replace(data, `"endRange": "Inf"`, `"endRange": "10.5"`, 1)
	records := testkit.AssertConnectorContract(t, func() connector.Connector { return New(strings.NewReader(data)) })
	var eur, bounded bool
	for _, r := range records {
		if r.Price.Currency == "EUR" && r.Price.Amount == "0.0000000029" {
			eur = true
		}
		if r.Tier != nil && r.Tier.EndQuantity == "10.5" {
			bounded = true
		}
	}
	if len(records) != 22 || !eur || !bounded {
		t.Fatal("lost currency or tier")
	}
}

func TestInvalidOfferFailsWithoutPartialResults(t *testing.T) {
	data := string(fixture(t))
	for _, tc := range []struct{ from, to string }{
		{"AmazonElastiCache", "AmazonEC2"},
		{`"sku": "3RCMQJ2SRMSDWXN4"`, `"sku": "wrong"`},
		{"af-south-1", ""}, {"0.0000000031", "3.1e-9"},
		{`"endRange": "Inf"`, `"endRange": "0"`},
		{`"PurchaseOption"`, `"missing"`},
		{`"rateCode"`, `"missing"`},
		{`"pricePerUnit"`, `"missing"`},
		{`"effectiveDate"`, `"missing"`},
		{`"Reserved"`, `"Other"`},
		{`"unit": "GB-Hours"`, `"unit": "unknown"`},
	} {
		t.Run(tc.from, func(t *testing.T) {
			bad := strings.Replace(data, tc.from, tc.to, 1)
			if bad == data {
				t.Fatal("fixture substitution failed")
			}
			if r, err := New(strings.NewReader(bad)).Fetch(t.Context()); err == nil || r != nil {
				t.Fatalf("got %d records, err %v", len(r), err)
			}
		})
	}
	for _, bad := range []string{"{", data + "{}", `{"offerCode":"AmazonElastiCache"}`} {
		if _, err := New(strings.NewReader(bad)).Fetch(t.Context()); err == nil {
			t.Fatal("accepted malformed or empty offer")
		}
	}
}

type transport func(*http.Request) (*http.Response, error)

func (f transport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestFetch(t *testing.T) {
	c := New(nil)
	status := 200
	c.client.Transport = transport(func(req *http.Request) (*http.Response, error) {
		if req.URL.String() != sourceURL || req.Method != "GET" {
			t.Fatalf("unexpected request %v", req)
		}
		return &http.Response{StatusCode: status, Status: http.StatusText(status), Body: io.NopCloser(bytes.NewReader(fixture(t)))}, nil
	})
	if r, err := c.Fetch(t.Context()); err != nil || len(r) != 21 {
		t.Fatalf("got %d records: %v", len(r), err)
	}
	status = 503
	var src *connector.SourceError
	if _, err := c.Fetch(t.Context()); !errors.As(err, &src) {
		t.Fatalf("expected source error, got %v", err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := c.Fetch(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected cancellation, got %v", err)
	}
}
