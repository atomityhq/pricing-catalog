package ovhcloudblockstorage

import (
	"bytes"
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"pricing-catalog/pkg/catalog"
	"pricing-catalog/pkg/connector"
	"pricing-catalog/pkg/connector/testkit"
)

const fixtureSourceURL = "https://api.ovh.com/v1/order/catalog/public/cloud?ovhSubsidiary=GB"

func readFixture(t *testing.T) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", "source.json"))
	if err != nil {
		t.Fatalf("read fixture: %v", err)
	}
	return data
}

// The fixture is a filtered capture of the GB catalog, which carries no
// locale block, so the currency is supplied explicitly.
func newFixtureConnector(t *testing.T) connector.Connector {
	t.Helper()
	return New(WithReader(bytes.NewReader(readFixture(t))), WithCurrency("GBP"))
}

func fixtureRecords(t *testing.T) map[string]catalog.PricingRecord {
	t.Helper()
	records := testkit.AssertConnectorContract(t, func() connector.Connector {
		return newFixtureConnector(t)
	})

	bySKU := make(map[string]catalog.PricingRecord, len(records))
	for _, r := range records {
		bySKU[r.SKU] = r
	}
	return bySKU
}

func TestConnectorContract(t *testing.T) {
	records := testkit.AssertConnectorContract(t, func() connector.Connector {
		return newFixtureConnector(t)
	})

	// 34 block storage add-ons in the fixture; 3 unrelated add-ons are
	// present to prove they are excluded.
	if len(records) != 34 {
		t.Fatalf("expected 34 records, got %d", len(records))
	}

	for _, r := range records {
		if r.Provider != "ovhcloud" || r.Region != "global" || r.PurchaseModel != "on_demand" {
			t.Errorf("%s: unexpected identity fields: %+v", r.SKU, r)
		}
		if r.Price.Currency != "GBP" {
			t.Errorf("%s: currency = %q, want GBP", r.SKU, r.Price.Currency)
		}
		if r.Tier != nil {
			t.Errorf("%s: catalog has no real tiers, got %+v", r.SKU, r.Tier)
		}
		if r.Source.Type != "ovhcloud_order_catalog" || r.Source.URL != fixtureSourceURL {
			t.Errorf("%s: unexpected source %+v", r.SKU, r.Source)
		}
		if !strings.HasPrefix(r.ProviderProductID, "publiccloud-volume-") {
			t.Errorf("%s: out-of-scope product %q", r.SKU, r.ProviderProductID)
		}
	}
}

// Prices are cross-checked against OVHcloud's public Public Cloud price page
// (GBP, excluding VAT): Classic 0.000042, High Speed 0.000084,
// High Speed Gen2 0.000084, snapshot 0.000042, backup 0.000011 per GB-hour.
func TestExactPrices(t *testing.T) {
	bySKU := fixtureRecords(t)

	tests := []struct {
		sku    string
		amount string
		unit   string
	}{
		{"volume.classic.consumption", "0.000042", "GiB-hour"},
		{"volume.high-speed.consumption", "0.000084", "GiB-hour"},
		{"volume.high-speed-gen2.consumption", "0.000084", "GiB-hour"},
		{"volume.snapshot.consumption", "0.000042", "GiB-hour"},
		{"volume-backup.storage.hour.consumption", "0.000011", "GiB-hour"},
		{"volume.classic.consumption.3AZ", "0.000042", "GiB-hour"},
		{"volume.classic.consumption.LZ.EU", "0.000058", "GiB-hour"},
		{"volume.classic.consumption.LZ.AF", "0.0000996", "GiB-hour"},
		{"volume.high-speed.consumption.LZ.AF", "0.000204", "GiB-hour"},
		{"volume.classic-luks.consumption", "0.000042", "GiB-hour"},
		{"volume.high-speed-gen2-luks.consumption", "0.000084", "GiB-hour"},
		{"volume.classic.monthly.postpaid", "0.03", "GiB-month"},
		{"volume.high-speed.monthly.postpaid", "0.06", "GiB-month"},
		{"volume.high-speed-gen2.monthly.postpaid", "0.06", "GiB-month"},
		{"volume.snapshot.monthly.postpaid", "0.03", "GiB-month"},
	}
	for _, tt := range tests {
		r, ok := bySKU[tt.sku]
		if !ok {
			t.Errorf("%s: record missing", tt.sku)
			continue
		}
		if r.Price.Amount != tt.amount || r.BillingUnit != tt.unit {
			t.Errorf("%s: got %s per %s, want %s per %s",
				tt.sku, r.Price.Amount, r.BillingUnit, tt.amount, tt.unit)
		}
		if r.ProviderSKUID != tt.sku {
			t.Errorf("%s: provider SKU id = %q", tt.sku, r.ProviderSKUID)
		}
	}
}

func TestProductsAndDimensions(t *testing.T) {
	bySKU := fixtureRecords(t)

	tests := []struct {
		sku        string
		product    string
		dimension  string
		dimensions map[string]string
	}{
		{
			"volume.classic.consumption", "Block Storage Volume", "storage",
			map[string]string{"deployment": "standard", "volume_type": "classic", "encryption": "none", "multi_attach": "false"},
		},
		{
			"volume.high-speed-gen2-luks.consumption", "Block Storage Volume", "storage",
			map[string]string{"deployment": "standard", "volume_type": "high-speed-gen2", "encryption": "luks", "multi_attach": "false"},
		},
		{
			"volume.classic-multiattach.consumption.3AZ", "Block Storage Volume", "storage",
			map[string]string{"deployment": "3az", "volume_type": "classic", "encryption": "none", "multi_attach": "true"},
		},
		{
			"volume.snapshot.consumption.LZ.EU", "Block Storage Snapshot", "snapshot_storage",
			map[string]string{"deployment": "lz-eu"},
		},
		{
			"volume-backup.storage.hour.consumption.LZ.AF", "Block Storage Backup", "backup_storage",
			map[string]string{"deployment": "lz-af"},
		},
	}
	for _, tt := range tests {
		r, ok := bySKU[tt.sku]
		if !ok {
			t.Errorf("%s: record missing", tt.sku)
			continue
		}
		if r.Product != tt.product || r.PricingDimension != tt.dimension {
			t.Errorf("%s: product/dimension = %q/%q, want %q/%q",
				tt.sku, r.Product, r.PricingDimension, tt.product, tt.dimension)
		}
		if len(r.Dimensions) != len(tt.dimensions) {
			t.Errorf("%s: dimensions = %v, want %v", tt.sku, r.Dimensions, tt.dimensions)
			continue
		}
		for k, v := range tt.dimensions {
			if r.Dimensions[k] != v {
				t.Errorf("%s: dimension %s = %q, want %q", tt.sku, k, r.Dimensions[k], v)
			}
		}
	}
}

// Classic standard / 3AZ / local zone share a price but are different
// products to a consumer; they must remain distinct records.
func TestDeploymentVariantsStayDistinct(t *testing.T) {
	bySKU := fixtureRecords(t)

	var deployments []string
	for _, r := range bySKU {
		if r.Dimensions["volume_type"] == "classic" &&
			r.Dimensions["encryption"] == "none" &&
			r.Dimensions["multi_attach"] == "false" &&
			r.BillingUnit == "GiB-hour" {
			deployments = append(deployments, r.Dimensions["deployment"])
		}
	}
	sort.Strings(deployments)

	want := []string{"3az", "lz", "lz-af", "lz-eu", "standard"}
	if strings.Join(deployments, ",") != strings.Join(want, ",") {
		t.Fatalf("classic hourly deployments = %v, want %v", deployments, want)
	}
}

func TestPerformanceAttributesPreserved(t *testing.T) {
	bySKU := fixtureRecords(t)

	classic := bySKU["volume.classic.consumption"]
	for k, v := range map[string]string{
		"iops_guaranteed": "true",
		"iops_level":      "500",
		"capacity_max":    "12000",
		"tax_amount":      "0.0000084",
		"prorata_unit":    "second",
	} {
		if classic.Attributes[k] != v {
			t.Errorf("classic attribute %s = %q, want %q", k, classic.Attributes[k], v)
		}
	}
	if got := classic.Attributes["listed_regions"]; !strings.HasPrefix(got, "BHS1,BHS3,BHS5,DE1,GRA1") ||
		strings.Count(got, ",") != 13 {
		t.Errorf("classic listed_regions = %q, want 14 sorted region codes", got)
	}

	gen2 := bySKU["volume.high-speed-gen2.consumption"]
	for k, v := range map[string]string{
		"iops_guaranteed":      "false",
		"iops_level":           "30",
		"iops_max":             "20000",
		"iops_unit":            "IOPS/GB",
		"bandwidth_level":      "0.5",
		"bandwidth_max":        "512",
		"bandwidth_unit":       "MB/s/GB",
		"bandwidth_max_unit":   "MB/s",
		"bandwidth_guaranteed": "false",
	} {
		if gen2.Attributes[k] != v {
			t.Errorf("gen2 attribute %s = %q, want %q", k, gen2.Attributes[k], v)
		}
	}
	if _, ok := gen2.Attributes["listed_regions"]; ok {
		t.Errorf("gen2 has no region configuration, got listed_regions %q", gen2.Attributes["listed_regions"])
	}

	if bySKU["volume.classic.monthly.postpaid"].Attributes["billing_strategy"] != "ping" {
		t.Errorf("monthly plan should keep billing strategy: %v", bySKU["volume.classic.monthly.postpaid"].Attributes)
	}
}

func TestOutOfScopeAddonsExcluded(t *testing.T) {
	bySKU := fixtureRecords(t)

	for _, sku := range []string{
		"snapshot.consumption",
		"share-snapshot.standard.hour.consumption",
		"databases.postgresql-essential-backup-gb.hour.consumption",
	} {
		if _, ok := bySKU[sku]; ok {
			t.Errorf("%s must not be emitted", sku)
		}
	}
}

func TestFetchFromHTTPServer(t *testing.T) {
	fixture := readFixture(t)

	var gotSubsidiary, gotAccept string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotSubsidiary = r.URL.Query().Get("ovhSubsidiary")
		gotAccept = r.Header.Get("Accept")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(fixture)
	}))
	defer server.Close()

	c := New(WithBaseURL(server.URL), WithSubsidiary("FR"), WithCurrency("EUR"))
	records, err := c.Fetch(context.Background())
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	if len(records) != 34 {
		t.Fatalf("expected 34 records, got %d", len(records))
	}
	if gotSubsidiary != "FR" || gotAccept != "application/json" {
		t.Fatalf("request: subsidiary=%q accept=%q", gotSubsidiary, gotAccept)
	}
	if !strings.HasSuffix(records[0].Source.URL, "?ovhSubsidiary=FR") ||
		!strings.HasPrefix(records[0].Source.URL, server.URL) {
		t.Fatalf("source URL = %q", records[0].Source.URL)
	}
	if records[0].Price.Currency != "EUR" {
		t.Fatalf("currency = %q, want EUR", records[0].Price.Currency)
	}
}

func TestFetchHTTPErrorsAreReturned(t *testing.T) {
	failing := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "boom", http.StatusInternalServerError)
	}))
	defer failing.Close()

	if _, err := New(WithBaseURL(failing.URL), WithCurrency("GBP")).Fetch(context.Background()); err == nil ||
		!strings.Contains(err.Error(), "500") {
		t.Fatalf("expected HTTP 500 error, got %v", err)
	}

	garbage := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("<html>not json</html>"))
	}))
	defer garbage.Close()

	if _, err := New(WithBaseURL(garbage.URL), WithCurrency("GBP")).Fetch(context.Background()); err == nil {
		t.Fatal("expected decode error for non-JSON body")
	}
}

func TestFetchRejectsBadInput(t *testing.T) {
	tests := []struct {
		name string
		c    *Connector
	}{
		{"invalid subsidiary", New(WithSubsidiary("gb"), WithReader(strings.NewReader("{}")))},
		{"malformed json", New(WithReader(strings.NewReader("{not json")), WithCurrency("GBP"))},
		{"empty catalog", New(WithReader(strings.NewReader(`{"addons":[]}`)), WithCurrency("GBP"))},
	}
	for _, tt := range tests {
		if _, err := tt.c.Fetch(context.Background()); err == nil {
			t.Errorf("%s: expected an error", tt.name)
		}
	}
}

func TestFetchHonoursCancelledContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	c := New(WithReader(bytes.NewReader(readFixture(t))), WithCurrency("GBP"))
	if _, err := c.Fetch(ctx); err == nil {
		t.Fatal("expected context error")
	}
}
