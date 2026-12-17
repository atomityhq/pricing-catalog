package azurevirtualmachines

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func writePage(t *testing.T, w http.ResponseWriter, items []map[string]any, next string) {
	t.Helper()
	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(map[string]any{
		"Items":        items,
		"NextPageLink": next,
	}); err != nil {
		t.Errorf("encode page: %v", err)
	}
}

func testItem(meterID, amount string) map[string]any {
	return map[string]any{
		"currencyCode":         "USD",
		"tierMinimumUnits":     0.0,
		"retailPrice":          amount,
		"unitPrice":            amount,
		"armRegionName":        "eastus",
		"location":             "US East",
		"effectiveStartDate":   "2024-01-01T00:00:00Z",
		"meterId":              meterID,
		"meterName":            "D2s v3",
		"productId":            "product-1",
		"skuId":                "sku-1",
		"productName":          "Virtual Machines DSv3 Series",
		"skuName":              "D2s v3",
		"serviceName":          "Virtual Machines",
		"serviceId":            "service-1",
		"serviceFamily":        "Compute",
		"unitOfMeasure":        "1 Hour",
		"type":                 "Consumption",
		"isPrimaryMeterRegion": true,
		"armSkuName":           "Standard_D2s_v3",
	}
}

func TestHTTPFetchSuccess(t *testing.T) {
	var gotVersion, gotFilter, gotAccept string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotVersion = r.URL.Query().Get("api-version")
		gotFilter = r.URL.Query().Get("$filter")
		gotAccept = r.Header.Get("Accept")
		writePage(t, w, []map[string]any{testItem("meter-1", "0.096")}, "")
	}))
	defer server.Close()

	records, err := New(WithBaseURL(server.URL)).Fetch(context.Background())
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	if len(records) != 1 || records[0].Price.Amount != "0.096" {
		t.Fatalf("unexpected records: %#v", records)
	}
	if gotVersion != defaultAPIVersion {
		t.Errorf("api-version: got %q, want %q", gotVersion, defaultAPIVersion)
	}
	if gotFilter != vmFilter {
		t.Errorf("$filter: got %q, want %q", gotFilter, vmFilter)
	}
	if gotAccept != "application/json" {
		t.Errorf("Accept header: %q", gotAccept)
	}
}

func TestHTTPError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer server.Close()

	records, err := New(WithBaseURL(server.URL)).Fetch(context.Background())
	if err == nil {
		t.Fatal("expected HTTP error")
	}
	if records != nil {
		t.Errorf("no partial records should be returned, got %#v", records)
	}
	if !strings.Contains(err.Error(), "500") {
		t.Errorf("error should include status code: %v", err)
	}
	if !strings.Contains(err.Error(), "connector "+connectorName) {
		t.Errorf("error should be wrapped in SourceError: %v", err)
	}
}

func TestInvalidJSON(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`{"Items":`))
	}))
	defer server.Close()

	if _, err := New(WithBaseURL(server.URL)).Fetch(context.Background()); err == nil {
		t.Fatal("expected malformed JSON error")
	}
}

func TestPaginationAcrossPages(t *testing.T) {
	var server *httptest.Server
	requests := 0
	server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		if r.URL.Path != "/api/retail/prices" {
			t.Errorf("unexpected path %q", r.URL.Path)
		}
		switch r.URL.Query().Get("skip") {
		case "":
			next := server.URL + "/api/retail/prices?skip=1"
			writePage(t, w, []map[string]any{testItem("meter-1", "0.096")}, next)
		case "1":
			writePage(t, w, []map[string]any{testItem("meter-2", "0.188")}, "")
		default:
			t.Errorf("unexpected page request %q", r.URL.RawQuery)
		}
	}))
	defer server.Close()

	records, err := New(WithBaseURL(server.URL + "/api/retail/prices")).Fetch(context.Background())
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	if requests != 2 {
		t.Errorf("expected 2 requests, got %d", requests)
	}
	if len(records) != 2 {
		t.Fatalf("expected records from both pages, got %d", len(records))
	}
	amounts := map[string]bool{}
	for _, record := range records {
		amounts[record.Price.Amount] = true
	}
	if !amounts["0.096"] || !amounts["0.188"] {
		t.Errorf("pagination lost a price: %#v", amounts)
	}
}

func TestEmptyResponses(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writePage(t, w, nil, "")
	}))
	defer server.Close()

	records, err := New(WithBaseURL(server.URL)).Fetch(context.Background())
	if err != nil {
		t.Fatalf("empty Items array should decode: %v", err)
	}
	if len(records) != 0 {
		t.Fatalf("expected no records, got %d", len(records))
	}

	emptyBody := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	}))
	defer emptyBody.Close()
	if _, err := New(WithBaseURL(emptyBody.URL)).Fetch(context.Background()); err == nil {
		t.Fatal("empty body should be an error")
	}
}

func TestContextCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Error("request should not reach the server")
	}))
	defer server.Close()

	_, err := New(WithBaseURL(server.URL)).Fetch(ctx)
	if err == nil {
		t.Fatal("expected context error")
	}
	if !errors.Is(err, context.Canceled) {
		t.Errorf("expected context.Canceled, got %v", err)
	}

	_, err = New(WithReader(strings.NewReader(`{"Items":[]}`))).Fetch(ctx)
	if !errors.Is(err, context.Canceled) {
		t.Errorf("reader path should respect cancellation, got %v", err)
	}
}

func TestInvalidPaginationURLs(t *testing.T) {
	cases := []struct {
		name string
		next string // {server} is replaced with the test server's URL
		want string
	}{
		{"foreign host", "https://evil.example/api/retail/prices?$skip=1", "host"},
		{"wrong scheme", "ftp://prices.azure.com/api/retail/prices?$skip=1", "scheme"},
		{"user info", "https://user@prices.azure.com/api/retail/prices?$skip=1", "user information"},
		{"wrong path", "{server}/api/other?$skip=1", "path"},
		{"relative URL", "/api/retail/prices?$skip=1", "absolute"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var server *httptest.Server
			server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				next := strings.ReplaceAll(tc.next, "{server}", server.URL)
				writePage(t, w, []map[string]any{testItem("meter-1", "0.096")}, next)
			}))
			defer server.Close()

			_, err := New(WithBaseURL(server.URL + "/api/retail/prices")).Fetch(context.Background())
			if err == nil {
				t.Fatal("expected pagination URL error")
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Errorf("error %q should mention %q", err, tc.want)
			}
		})
	}
}

func TestOfficialNextPageLinkHostWithPort(t *testing.T) {
	connector := New()
	link := "https://prices.azure.com:443/api/retail/prices?api-version=2023-01-01-preview&$skip=1000"
	if _, err := connector.validatePageURL(link); err != nil {
		t.Fatalf("official NextPageLink should be accepted: %v", err)
	}
}

func TestFailureOnSubsequentPage(t *testing.T) {
	var server *httptest.Server
	requests := 0
	server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		if requests == 1 {
			writePage(t, w, []map[string]any{testItem("meter-1", "0.096")}, server.URL+"/api/retail/prices?$skip=1")
			return
		}
		w.WriteHeader(http.StatusBadGateway)
	}))
	defer server.Close()

	records, err := New(WithBaseURL(server.URL + "/api/retail/prices")).Fetch(context.Background())
	if err == nil {
		t.Fatal("expected error from second page")
	}
	if records != nil {
		t.Errorf("partial catalog returned: %#v", records)
	}
	if !strings.Contains(err.Error(), "page 2") || !strings.Contains(err.Error(), "502") {
		t.Errorf("error should identify page 2 and status: %v", err)
	}
}

func TestPaginationCycleIsRejected(t *testing.T) {
	var server *httptest.Server
	server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writePage(t, w, []map[string]any{testItem("meter-1", "0.096")}, server.URL+"/api/retail/prices")
	}))
	defer server.Close()

	_, err := New(WithBaseURL(server.URL + "/api/retail/prices")).Fetch(context.Background())
	if err == nil || !strings.Contains(err.Error(), "cycle") {
		t.Fatalf("expected pagination cycle error, got %v", err)
	}
}

func TestReaderFixtureDoesNotFollowNextPageLink(t *testing.T) {
	input := `{"Items":[` + mustJSON(t, testItem("meter-1", "0.096")) + `],"NextPageLink":"https://evil.example/prices"}`
	records, err := New(WithReader(strings.NewReader(input))).Fetch(context.Background())
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	if len(records) != 1 {
		t.Fatalf("expected 1 record, got %d", len(records))
	}
}

func mustJSON(t *testing.T, value any) string {
	t.Helper()
	encoded, err := json.Marshal(value)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	return string(encoded)
}
