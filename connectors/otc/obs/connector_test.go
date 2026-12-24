package obs

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"

	"pricing-catalog/pkg/connector"
	"pricing-catalog/pkg/connector/testkit"
)

func loadFile(t *testing.T, name string) []byte {
	t.Helper()

	data, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatalf("cannot read %s: %v", name, err)
	}

	return data
}

func TestParseResponseWoss(t *testing.T) {
	data := loadFile(t, "woss.json")

	items, err := parseResponse(data, "woss")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if len(items) != 8 {
		t.Fatalf("got %d items, want 8", len(items))
	}

	first := items[0]

	if first.ID != "OTC_OBSWM_SP_1" {
		t.Errorf("first ID = %q, want OTC_OBSWM_SP_1", first.ID)
	}
	if first.Region != "eu-de" {
		t.Errorf("first region = %q, want eu-de", first.Region)
	}
	if first.PriceAmount != "0.013200 EUR" {
		t.Errorf("first price = %q, want 0.013200 EUR", first.PriceAmount)
	}
}

func TestParseResponseWrongService(t *testing.T) {
	data := loadFile(t, "woss.json")

	_, err := parseResponse(data, "coss")
	if err == nil {
		t.Fatal("expected an error for the wrong service, got nil")
	}
}

func TestParseResponseObs(t *testing.T) {
	data := loadFile(t, "obs.json")

	items, err := parseResponse(data, "obs")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if len(items) != 7 {
		t.Fatalf("got %d items, want 7", len(items))
	}

	first := items[0]

	if first.ID != "OTC_OBST_SP_1" {
		t.Errorf("first ID = %q, want OTC_OBST_SP_1", first.ID)
	}
	if first.Region != "eu-de" {
		t.Errorf("first region = %q, want eu-de", first.Region)
	}
	if first.PriceAmount != "0.000000 EUR" {
		t.Errorf("first price = %q, want 0.000000 EUR", first.PriceAmount)
	}
}

func TestParseResponseCoss(t *testing.T) {
	data := loadFile(t, "coss.json")

	items, err := parseResponse(data, "coss")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if len(items) != 7 {
		t.Fatalf("got %d items, want 7", len(items))
	}

	first := items[0]

	if first.ID != "OTC_OBSCD_SP_1" {
		t.Errorf("first ID = %q, want OTC_OBSCD_SP_1", first.ID)
	}
	if first.Region != "eu-de" {
		t.Errorf("first region = %q, want eu-de", first.Region)
	}
	if first.PriceAmount != "0.004620 EUR" {
		t.Errorf("first price = %q, want 0.004620 EUR", first.PriceAmount)
	}
}

func newTestServer(t *testing.T) *httptest.Server {
	t.Helper()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		service := r.URL.Query().Get("serviceName")

		data, err := os.ReadFile("testdata/" + service + ".json")
		if err != nil {
			http.NotFound(w, r)
			return
		}

		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(data)
	}))

	t.Cleanup(server.Close)

	return server
}

func TestConnectorContract(t *testing.T) {
	server := newTestServer(t)

	newConnector := func() connector.Connector {
		return New(WithAPIBase(server.URL + "/?serviceName="))
	}

	records := testkit.AssertConnectorContract(t, newConnector)

	if len(records) != 22 {
		t.Fatalf("got %d records, want 22", len(records))
	}

	// TODO: Verify SKU OTC_OBSWM_SP_2 after checking
	// the actual record type and its field names.
}

func TestFetchFailsOnServerError(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "boom", http.StatusInternalServerError)
	}))
	defer server.Close()

	c := New(WithAPIBase(server.URL + "/?serviceName="))

	records, err := c.Fetch(context.Background())

	if err == nil {
		t.Fatal("expected an error, got nil")
	}

	if records != nil {
		t.Fatalf("expected nil records on server error, got %v", records)
	}
}
