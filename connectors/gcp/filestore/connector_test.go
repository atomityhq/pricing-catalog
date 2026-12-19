package gcpfilestore

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"pricing-catalog/pkg/connector"
	"pricing-catalog/pkg/connector/testkit"
)

// TestConnectorContract verifies the generic pipeline contract and that
// Filestore service tiers, custom-performance charges, backups, regions and
// exact decimal prices survive normalization.
func TestConnectorContract(t *testing.T) {
	newConnector := func() connector.Connector {
		data, err := os.ReadFile(filepath.Join("testdata", "source.json"))
		if err != nil {
			t.Fatalf("read fixture: %v", err)
		}
		return New(WithReader(bytes.NewReader(data)))
	}

	records := testkit.AssertConnectorContract(t, newConnector)

	// 3+3+3 region capacity SKUs + 6 single-region SKUs + 3 backup regions = 20
	if len(records) != 20 {
		t.Fatalf("expected 20 records, got %d", len(records))
	}

	purchaseModels := make(map[string]int)
	pricingDims := make(map[string]int)
	products := make(map[string]int)
	tiers := make(map[string]int)
	billingUnits := make(map[string]int)
	customPerf := make(map[string]int)
	bySKU := make(map[string]int)

	for _, r := range records {
		if r.Provider != "gcp" {
			t.Fatalf("expected provider %q, got %q", "gcp", r.Provider)
		}
		purchaseModels[r.PurchaseModel]++
		pricingDims[r.PricingDimension]++
		products[r.Product]++
		tiers[r.Dimensions["service_tier"]]++
		billingUnits[r.BillingUnit]++
		customPerf[r.Dimensions["custom_performance"]]++
		bySKU[r.SKU]++

		if r.SKU == "B315-A685-9DC4" && r.Region == "us-central1" && r.Price.Amount != "0.000219178" {
			t.Errorf("expected Basic HDD us-central1 price 0.000219178, got %q", r.Price.Amount)
		}
		if r.SKU == "A511-3202-0505" && r.Region == "us-central1" && r.Price.Amount != "0.000410959" {
			t.Errorf("expected Basic SSD price 0.000410959, got %q", r.Price.Amount)
		}
		if r.SKU == "6DC6-2CAA-F404" && r.Price.Amount != "0.000109589" {
			t.Errorf("expected backup price 0.000109589, got %q", r.Price.Amount)
		}
		if r.SKU == "CF86-5E0A-7C29" && r.Price.Amount != "0.02739726" {
			t.Errorf("expected zonal instance count price 0.02739726, got %q", r.Price.Amount)
		}
	}

	if products["Filestore"] == 0 {
		t.Error("expected product \"Filestore\"")
	}
	if products["Filestore Backup"] == 0 {
		t.Error("expected product \"Filestore Backup\"")
	}

	if len(purchaseModels) != 1 || purchaseModels["on_demand"] == 0 {
		t.Errorf("expected all records on_demand, got %#v", purchaseModels)
	}

	for _, dim := range []string{"capacity", "instance", "provisioned_iops", "backup_storage"} {
		if pricingDims[dim] == 0 {
			t.Errorf("expected pricing dimension %q", dim)
		}
	}

	for _, tier := range []string{"basic_hdd", "basic_ssd", "zonal_high_scale", "regional_enterprise", "zonal", "regional"} {
		if tiers[tier] == 0 {
			t.Errorf("expected service_tier %q", tier)
		}
	}

	if customPerf["on"] == 0 || customPerf["off"] == 0 {
		t.Errorf("expected both custom_performance on and off, got %#v", customPerf)
	}

	if billingUnits["GiB-hour"] == 0 || billingUnits["hour"] == 0 {
		t.Errorf("expected GiB-hour and hour billing units, got %#v", billingUnits)
	}

	for _, excluded := range []string{"0EEC-A626-9F25", "AGENT-VOL-OUT"} {
		if bySKU[excluded] != 0 {
			t.Errorf("expected out-of-scope SKU %q to be filtered out", excluded)
		}
	}

	// Regional price difference for Basic HDD.
	var usPrice, euPrice string
	for _, r := range records {
		if r.SKU == "B315-A685-9DC4" && r.Region == "us-central1" {
			usPrice = r.Price.Amount
		}
		if r.SKU == "559A-0506-7B0A" && r.Region == "europe-west1" {
			euPrice = r.Price.Amount
		}
	}
	if usPrice == "" || euPrice == "" {
		t.Fatal("missing Basic HDD regional samples")
	}
	if usPrice == euPrice {
		t.Errorf("expected distinct US and EU Basic HDD prices, both %q", usPrice)
	}
}

func TestMultiRegionUnroll(t *testing.T) {
	payload := `{
	  "skus": [
	    {
	      "skuId": "test-basic-ssd",
	      "description": "Filestore Capacity Basic SSD (Premium) Iowa/South Carolina/Oregon",
	      "category": {
	        "resourceFamily": "Storage",
	        "resourceGroup": "Filestore",
	        "usageType": "OnDemand"
	      },
	      "serviceRegions": ["us-central1", "europe-west1"],
	      "pricingInfo": [{
	        "effectiveTime": "2026-01-01T00:00:00Z",
	        "pricingExpression": {
	          "usageUnit": "GiBy.h",
	          "tieredRates": [
	            {"startUsageAmount": 0, "unitPrice": {"currencyCode": "USD", "units": "0", "nanos": 410959}}
	          ]
	        }
	      }]
	    }
	  ]
	}`

	conn := New(WithReader(strings.NewReader(payload)))
	records, err := conn.Fetch(context.Background())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(records) != 2 {
		t.Fatalf("expected 2 records, got %d", len(records))
	}
	for _, r := range records {
		if r.Dimensions["service_tier"] != "basic_ssd" {
			t.Errorf("expected service_tier basic_ssd, got %q", r.Dimensions["service_tier"])
		}
		if r.Dimensions["custom_performance"] != "off" {
			t.Errorf("expected custom_performance off, got %q", r.Dimensions["custom_performance"])
		}
		if r.BillingUnit != "GiB-hour" {
			t.Errorf("expected GiB-hour, got %q", r.BillingUnit)
		}
	}
}

func TestFetchPaginationOverHTTP(t *testing.T) {
	t.Setenv("GCP_API_KEY", "")

	fixtureData, err := os.ReadFile(filepath.Join("testdata", "source.json"))
	if err != nil {
		t.Fatalf("read fixture: %v", err)
	}

	var fullResp gcpResponse
	if err := json.Unmarshal(fixtureData, &fullResp); err != nil {
		t.Fatalf("unmarshal fixture: %v", err)
	}
	if len(fullResp.Skus) < 2 {
		t.Fatalf("fixture must contain at least 2 SKUs")
	}

	mid := len(fullResp.Skus) / 2
	var requests int

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Query().Get("pageToken") {
		case "":
			_ = json.NewEncoder(w).Encode(gcpResponse{
				Skus:          fullResp.Skus[:mid],
				NextPageToken: "page-2",
			})
		case "page-2":
			_ = json.NewEncoder(w).Encode(gcpResponse{
				Skus:          fullResp.Skus[mid:],
				NextPageToken: "",
			})
		default:
			t.Errorf("unexpected pageToken: %q", r.URL.Query().Get("pageToken"))
			w.WriteHeader(http.StatusBadRequest)
		}
	}))
	defer srv.Close()

	httpConn := New(WithBaseURL(srv.URL), WithHTTPClient(srv.Client()))
	httpRecords, err := httpConn.Fetch(context.Background())
	if err != nil {
		t.Fatalf("Fetch over HTTP failed: %v", err)
	}
	if requests != 2 {
		t.Fatalf("expected 2 paginated HTTP requests, got %d", requests)
	}

	readerConn := New(WithReader(bytes.NewReader(fixtureData)))
	readerRecords, err := readerConn.Fetch(context.Background())
	if err != nil {
		t.Fatalf("Fetch from reader failed: %v", err)
	}
	if len(httpRecords) != len(readerRecords) {
		t.Fatalf("HTTP (%d) vs reader (%d) record count mismatch", len(httpRecords), len(readerRecords))
	}
}

func TestFetchErrors(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer srv.Close()

	conn := New(WithBaseURL(srv.URL), WithHTTPClient(srv.Client()))
	if _, err := conn.Fetch(context.Background()); err == nil {
		t.Fatal("expected error on HTTP 500")
	}

	badReader := New(WithReader(strings.NewReader(`{"skus": [`)))
	if _, err := badReader.Fetch(context.Background()); err == nil {
		t.Fatal("expected error on malformed JSON")
	}

	outOfScope := New(WithReader(strings.NewReader(`{"skus": [{
		"skuId": "AGENT-VOL-OUT",
		"description": "Filestore Agent Volume Hot Capacity Iowa",
		"category": {"resourceFamily": "Storage", "resourceGroup": "Filestore", "usageType": "OnDemand"},
		"serviceRegions": ["us-central1"],
		"pricingInfo": [{"effectiveTime": "2026-01-01T00:00:00Z",
		  "pricingExpression": {"usageUnit": "GiBy.h",
		    "tieredRates": [{"startUsageAmount": 0,
		      "unitPrice": {"currencyCode": "USD", "units": "0", "nanos": 410959}}]}}]
	}]}`)))
	if _, err := outOfScope.Fetch(context.Background()); err == nil {
		t.Fatal("expected error when no in-scope records are produced")
	}

	missingID := New(WithReader(strings.NewReader(`{"skus": [{
		"description": "Filestore Capacity Basic HDD (Standard) Iowa",
		"category": {"resourceFamily": "Storage", "resourceGroup": "Filestore", "usageType": "OnDemand"},
		"serviceRegions": ["us-central1"],
		"pricingInfo": [{"effectiveTime": "2026-01-01T00:00:00Z",
		  "pricingExpression": {"usageUnit": "GiBy.h",
		    "tieredRates": [{"startUsageAmount": 0,
		      "unitPrice": {"currencyCode": "USD", "units": "0", "nanos": 219178}}]}}]
	}]}`)))
	if _, err := missingID.Fetch(context.Background()); err == nil {
		t.Fatal("expected error on missing skuId")
	}
}
