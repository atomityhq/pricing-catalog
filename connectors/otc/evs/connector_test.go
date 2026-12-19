package otcevs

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

func TestConnectorContract(t *testing.T) {
	newConnector := func() connector.Connector {
		data, err := os.ReadFile(filepath.Join("testdata", "source.json"))
		if err != nil {
			t.Fatalf("read fixture: %v", err)
		}
		return New(WithReader(bytes.NewReader(data)))
	}

	records := testkit.AssertConnectorContract(t, newConnector)

	// 8 EVS + 1 VBS + 2 CBR volume backup = 11
	if len(records) != 11 {
		t.Fatalf("expected 11 records, got %d", len(records))
	}

	products := map[string]int{}
	diskTypes := map[string]int{}
	regions := map[string]int{}
	billingUnits := map[string]int{}
	purchaseModels := map[string]int{}
	bySKU := map[string]int{}

	for _, r := range records {
		if r.Provider != "otc" {
			t.Fatalf("expected provider otc, got %q", r.Provider)
		}
		products[r.Product]++
		diskTypes[r.Dimensions["disk_type"]]++
		regions[r.Region]++
		billingUnits[r.BillingUnit]++
		purchaseModels[r.PurchaseModel]++
		bySKU[r.SKU]++

		if r.SKU == "OTC_EL_BLST_SAS" && r.Price.Amount != "0.0660" {
			t.Errorf("expected High I/O eu-de price 0.0660, got %q", r.Price.Amount)
		}
		if r.SKU == "OTC_EL_BLST_SAS-eu-nl" && r.Price.Amount != "0.0594" {
			t.Errorf("expected High I/O eu-nl price 0.0594, got %q", r.Price.Amount)
		}
		if r.SKU == "OTC_EL_BLST_ESSD" && r.Dimensions["disk_type"] != "extreme_ssd" {
			t.Errorf("expected extreme_ssd, got %q", r.Dimensions["disk_type"])
		}
	}

	if products["Elastic Volume Service"] == 0 {
		t.Error("expected Elastic Volume Service product")
	}
	if products["EVS Volume Backup"] == 0 {
		t.Error("expected EVS Volume Backup product")
	}
	if purchaseModels["on_demand"] == 0 {
		t.Errorf("expected on_demand records, got %#v", purchaseModels)
	}
	for _, dt := range []string{"high_io", "gp_ssd", "ultra_high_io", "extreme_ssd"} {
		if diskTypes[dt] == 0 {
			t.Errorf("expected disk_type %q", dt)
		}
	}
	if regions["eu-de"] == 0 || regions["eu-nl"] == 0 {
		t.Errorf("expected eu-de and eu-nl regions, got %#v", regions)
	}
	if billingUnits["GB-month"] == 0 {
		t.Errorf("expected GB-month billing unit, got %#v", billingUnits)
	}
	if bySKU["OTC_CBR_TURBO"] != 0 {
		t.Error("expected non-volume CBR SKU to be filtered out")
	}
}

func TestReservedPackageWhenPresent(t *testing.T) {
	payload := `{
	  "response": {
	    "code": "Success",
	    "result": {
	      "evs": [{
	        "id": "OTC_EL_BLST_SAS",
	        "productId": "ELASTIC VOLUME SERVICE",
	        "productName": "EVS High I/O",
	        "description": "High I/O (SAS)",
	        "opiFlavour": "vss.sas",
	        "currency": "EUR",
	        "priceAmount": "0.066000 EUR",
	        "unit": "GB",
	        "productIdParameter": "evs",
	        "region": "eu-de",
	        "R12": "0.050000 EUR",
	        "R24": "0.000000 EUR",
	        "R36": "0.000000 EUR"
	      }]
	    }
	  }
	}`

	conn := New(WithReader(strings.NewReader(payload)))
	records, err := conn.Fetch(context.Background())
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if len(records) != 2 {
		t.Fatalf("expected on_demand + reserved R12, got %d", len(records))
	}
	foundReserved := false
	for _, r := range records {
		if r.PurchaseModel == "reserved" {
			foundReserved = true
			if r.Dimensions["commitment_term"] != "12_month" {
				t.Errorf("expected commitment_term 12_month, got %q", r.Dimensions["commitment_term"])
			}
			if r.Price.Amount != "0.0500" {
				t.Errorf("expected reserved amount 0.0500, got %q", r.Price.Amount)
			}
		}
	}
	if !foundReserved {
		t.Fatal("expected reserved record")
	}
}

func TestFetchPaginationOverHTTP(t *testing.T) {
	fixture, err := os.ReadFile(filepath.Join("testdata", "source.json"))
	if err != nil {
		t.Fatalf("read fixture: %v", err)
	}
	var env apiEnvelope
	if err := json.Unmarshal(fixture, &env); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	products, err := flattenResult(env.Response.Result)
	if err != nil {
		t.Fatalf("flatten: %v", err)
	}
	if len(products) < 2 {
		t.Fatal("fixture too small for pagination test")
	}
	mid := len(products) / 2
	var requests int

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		w.Header().Set("Content-Type", "application/json")
		limitFrom := r.URL.Query().Get("limitFrom")
		switch limitFrom {
		case "0", "":
			page := map[string]any{
				"response": map[string]any{
					"code": "Success",
					"stats": map[string]any{
						"count": len(products), "recordsCount": mid, "maxPages": 2,
						"recordsPerPage": mid, "currentPage": 1,
					},
					"result": map[string]any{"evs": products[:mid]},
				},
			}
			_ = json.NewEncoder(w).Encode(page)
		default:
			page := map[string]any{
				"response": map[string]any{
					"code": "Success",
					"stats": map[string]any{
						"count": len(products), "recordsCount": len(products) - mid, "maxPages": 2,
						"recordsPerPage": mid, "currentPage": 2,
					},
					"result": map[string]any{"evs": products[mid:]},
				},
			}
			_ = json.NewEncoder(w).Encode(page)
		}
	}))
	defer srv.Close()

	httpConn := New(WithBaseURL(srv.URL+"/"), WithHTTPClient(srv.Client()), WithServices("evs"))
	httpRecords, err := httpConn.Fetch(context.Background())
	if err != nil {
		t.Fatalf("HTTP fetch: %v", err)
	}
	if requests != 2 {
		t.Fatalf("expected 2 requests, got %d", requests)
	}
	if len(httpRecords) == 0 {
		t.Fatal("expected records from paginated fetch")
	}
}

func TestFetchErrors(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer srv.Close()

	if _, err := New(WithBaseURL(srv.URL+"/"), WithHTTPClient(srv.Client())).Fetch(context.Background()); err == nil {
		t.Fatal("expected HTTP 500 error")
	}

	if _, err := New(WithReader(strings.NewReader(`{"response":`))).Fetch(context.Background()); err == nil {
		t.Fatal("expected malformed JSON error")
	}

	empty := New(WithReader(strings.NewReader(`{"response":{"code":"Success","result":{"cbr":[{
		"id":"OTC_CBR_TURBO","productName":"CBR SFS Backup","priceAmount":"0.049500 EUR","unit":"GB","region":"eu-de","productIdParameter":"cbr"
	}]}}}`)))
	if _, err := empty.Fetch(context.Background()); err == nil {
		t.Fatal("expected error when only out-of-scope rows remain")
	}
}
