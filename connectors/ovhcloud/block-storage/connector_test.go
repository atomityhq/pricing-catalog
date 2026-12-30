package ovhcloudblockstorage

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"

	"pricing-catalog/pkg/catalog"
	"pricing-catalog/pkg/connector"
	"pricing-catalog/pkg/connector/testkit"
)

func fixture(t *testing.T) []byte {
	t.Helper()
	data, err := os.ReadFile("testdata/catalog.json")
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestContractAndPrices(t *testing.T) {
	data := fixture(t)
	records := testkit.AssertConnectorContract(t, func() connector.Connector { return New(WithData(data)) })
	if len(records) != 34 {
		t.Fatalf("records = %d, want 34", len(records))
	}
	bySKU := map[string]catalog.PricingRecord{}
	for _, r := range records {
		bySKU[r.SKU] = r
	}
	for _, tc := range []struct{ sku, amount, region, model, unit string }{
		{"volume.classic.consumption", "0.000059", "standard", "on-demand", "gib-hour"},
		{"volume.classic.monthly.postpaid", "0.042", "standard", "monthly-postpaid", "gib-month"},
		{"volume.high-speed-gen2.consumption.LZ.AF", "0.0002357", "local-zone-af", "on-demand", "gib-hour"},
		{"volume.high-speed.consumption.LZ.EU", "0.000131", "local-zone-eu", "on-demand", "gib-hour"},
		{"volume.snapshot.consumption.LZ", "0.000059", "local-zone", "on-demand", "gib-hour"},
		{"volume-backup.storage.hour.consumption.3AZ", "0.00001917", "3-az", "on-demand", "gib-hour"},
		{"volume.classic-luks.consumption", "0.000059", "standard", "on-demand", "gib-hour"},
	} {
		r, ok := bySKU[tc.sku]
		if !ok {
			t.Errorf("missing %s", tc.sku)
			continue
		}
		if r.Price.Amount != tc.amount || r.Price.Currency != "EUR" || r.Region != tc.region ||
			r.PurchaseModel != tc.model || r.BillingUnit != tc.unit {
			t.Errorf("%s = %+v", tc.sku, r)
		}
	}
	if _, ok := bySKU["snapshot.consumption"]; ok {
		t.Error("instance snapshot must be out of scope")
	}
	if got := bySKU["volume.classic-luks.consumption"].Attributes["billing_unit_source"]; got == "" {
		t.Error("inferred unit not marked")
	}
	if _, ok := bySKU["volume.classic.consumption.3AZ"].Attributes["catalog_regions"]; ok {
		t.Error("3AZ plan must not claim the generic region list")
	}
}

func TestFormatPrice(t *testing.T) {
	for in, want := range map[int64]string{0: "0", 1: "0.00000001", 5900: "0.000059", 100_000_000: "1", 250_000_000: "2.5"} {
		if got := formatPrice(in); got != want {
			t.Errorf("formatPrice(%d) = %s, want %s", in, got, want)
		}
	}
}

func TestRejectsBadPayloads(t *testing.T) {
	for name, data := range map[string]string{
		"malformed":  `{`,
		"empty":      `{"addons":[]}`,
		"no price":   `{"addons":[{"planCode":"volume.x.consumption","pricings":[{}]}]}`,
		"no pricing": `{"addons":[{"planCode":"volume.x.consumption"}]}`,
		"commitment": `{"addons":[{"planCode":"volume.x.consumption","pricings":[{"price":1,"commitment":12}]}]}`,
		"bad unit":   `{"addons":[{"planCode":"volume.x.consumption","blobs":{"commercial":{"price":{"unit":"TiB"}}},"pricings":[{"price":1}]}]}`,
	} {
		_, err := New(WithData([]byte(data))).Fetch(context.Background())
		var sourceErr *connector.SourceError
		if !errors.As(err, &sourceErr) {
			t.Errorf("%s: error = %v", name, err)
		}
	}
}

func TestHTTP(t *testing.T) {
	data := fixture(t)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/fail" {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		_, _ = w.Write(data)
	}))
	defer server.Close()
	if _, err := New(WithSourceURL(server.URL)).Fetch(context.Background()); err != nil {
		t.Fatal(err)
	}
	if _, err := New(WithSourceURL(server.URL + "/fail")).Fetch(context.Background()); err == nil {
		t.Fatal("want status error")
	}
}
