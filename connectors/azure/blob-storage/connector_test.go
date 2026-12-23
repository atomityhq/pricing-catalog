package blobstorage

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"pricing-catalog/pkg/connector"
	"pricing-catalog/pkg/connector/testkit"
)

func fixture(t *testing.T) []byte {
	t.Helper()
	b, err := os.ReadFile("testdata/prices.json")
	if err != nil {
		t.Fatal(err)
	}
	return b
}
func sample(t *testing.T) item {
	t.Helper()
	var p page
	if err := json.Unmarshal(fixture(t), &p); err != nil {
		t.Fatal(err)
	}
	return p.Items[0]
}

func TestContractAndMapping(t *testing.T) {
	b := fixture(t)
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("currencyCode") != "'USD'" || !strings.Contains(r.URL.Query().Get("$filter"), "General Block Blob v2") {
			t.Error("missing Azure query scope")
		}
		w.Header().Set("Content-Type", "application/json")
		w.Write(b)
	}))
	defer s.Close()
	records := testkit.AssertConnectorContract(t, func() connector.Connector { return &Connector{URL: s.URL, Client: s.Client()} })
	if len(records) != 35 {
		t.Fatalf("got %d records", len(records))
	}
	regions := map[string]bool{}
	tiers := map[string]bool{}
	kinds := map[string]bool{}
	for _, r := range records {
		regions[r.Region] = true
		tiers[r.Dimensions["access_tier"]] = true
		if strings.Contains(r.PricingDimension, "Early Delete") {
			kinds["early"] = true
		}
		if strings.Contains(r.PricingDimension, "Priority Data Retrieval") {
			kinds["priority"] = true
		}
		if r.BillingUnit == "10K" {
			kinds["operations"] = true
		}
		if r.Provider != "azure" || r.ProviderProductID == "" || r.ProviderSKUID == "" || r.Dimensions["meter_id"] == "" {
			t.Fatalf("lost identity: %+v", r)
		}
		if r.Region == "westeurope" && r.Product == "General Block Blob v2" && r.Dimensions["sku_name"] == "Hot GZRS" && strings.Contains(r.PricingDimension, "Data Stored") {
			expected := map[string][2]string{"0": {"51200", "0.046"}, "51200": {"512000", "0.04416"}, "512000": {"", "0.04232"}}
			want, ok := expected[r.Tier.StartQuantity]
			if !ok || r.Tier.EndQuantity != want[0] || r.Price.Amount != want[1] {
				t.Fatalf("wrong tier: %+v", r)
			}
			kinds["capacity-tier-"+r.Tier.StartQuantity] = true
		}
	}
	for _, r := range []string{"eastus", "westeurope"} {
		if !regions[r] {
			t.Errorf("missing region %s", r)
		}
	}
	for _, tier := range []string{"hot", "cool", "cold", "archive", "premium"} {
		if !tiers[tier] {
			t.Errorf("missing access tier %s", tier)
		}
	}
	for _, kind := range []string{"early", "priority", "operations", "capacity-tier-0", "capacity-tier-51200", "capacity-tier-512000"} {
		if !kinds[kind] {
			t.Errorf("missing case %s", kind)
		}
	}
}

func TestPaginationAndDuplicatePages(t *testing.T) {
	b := fixture(t)
	var calls int
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		var p page
		json.Unmarshal(b, &p)
		if r.URL.Query().Get("page") == "" {
			p.Next = "?page=2"
		}
		json.NewEncoder(w).Encode(p)
	}))
	defer s.Close()
	rs, err := (&Connector{URL: s.URL, Client: s.Client()}).Fetch(context.Background())
	if err != nil || len(rs) != 35 || calls != 2 {
		t.Fatalf("records=%d calls=%d err=%v", len(rs), calls, err)
	}
}

func TestFetchFailures(t *testing.T) {
	for _, tc := range []struct {
		name, body string
		status     int
	}{
		{"status", `{}`, http.StatusTooManyRequests},
		{"malformed", `{"Items":`, 200},
		{"trailing", `{"Items":[]} {}`, 200},
		{"missing-items", `{}`, 200},
		{"null-items", `{"Items":null}`, 200},
		{"empty", `{"Items":[]}`, 200},
		{"foreign-page", `{"Items":[],"NextPageLink":"https://example.invalid/steal"}`, 200},
		{"different-path", `{"Items":[],"NextPageLink":"/other"}`, 200},
		{"cycle", `{"Items":[],"NextPageLink":"?page=2"}`, 200},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(tc.status); fmt.Fprint(w, tc.body) }))
			defer s.Close()
			rs, err := (&Connector{URL: s.URL, Client: s.Client()}).Fetch(context.Background())
			if err == nil || rs != nil {
				t.Fatalf("must fail closed: %v, %v", rs, err)
			}
		})
	}
	t.Run("cancel", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		_, err := New().Fetch(ctx)
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("%v", err)
		}
	})
	t.Run("bad-endpoint", func(t *testing.T) {
		_, err := (&Connector{URL: "file:///tmp/secret"}).Fetch(context.Background())
		if err == nil {
			t.Fatal("accepted file URL")
		}
	})
	t.Run("later-page", func(t *testing.T) {
		s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Query().Get("page") == "2" {
				w.WriteHeader(500)
				return
			}
			json.NewEncoder(w).Encode(page{Items: []item{sample(t)}, Next: "?page=2"})
		}))
		defer s.Close()
		rs, err := (&Connector{URL: s.URL}).Fetch(context.Background())
		if err == nil || rs != nil {
			t.Fatal("returned partial catalog")
		}
	})
	t.Run("redirect", func(t *testing.T) {
		s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, "https://example.invalid", 302) }))
		defer s.Close()
		if _, err := (&Connector{URL: s.URL}).Fetch(context.Background()); err == nil {
			t.Fatal("accepted foreign redirect")
		}
	})
}

func TestNormalizeValidation(t *testing.T) {
	for _, tc := range []struct {
		name   string
		change func(*item)
	}{
		{"price", func(i *item) { i.Retail = "-0.1" }},
		{"missing-price", func(i *item) { i.Retail = "" }},
		{"missing-tier", func(i *item) { i.Minimum = "" }},
		{"currency", func(i *item) { i.Currency = "usd" }},
		{"region", func(i *item) { i.Region = "" }},
		{"meter", func(i *item) { i.MeterID = "" }},
		{"unit", func(i *item) { i.Unit = "" }},
		{"date", func(i *item) { i.Effective = "not-a-date" }},
		{"type", func(i *item) { i.Type = "future-type" }},
		{"reservation-term", func(i *item) { i.Type = "Reservation"; i.Term = "" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			v := sample(t)
			tc.change(&v)
			if _, err := normalize([]item{v}, Endpoint); err == nil {
				t.Fatal("accepted invalid item")
			}
		})
	}
}

func TestExactDecimals(t *testing.T) {
	for _, tc := range []struct{ in, want string }{{"0.000000000000000000123456789", "0.000000000000000000123456789"}, {"1e-8", "0.00000001"}, {"1.25e3", "1250"}, {"51200.0", "51200"}, {"0.0100", "0.01"}, {"0e5", "0"}} {
		got, err := decimal(json.Number(tc.in))
		if err != nil || got != tc.want {
			t.Errorf("%s -> %q (%v)", tc.in, got, err)
		}
	}
	for _, bad := range []string{"", "NaN", "-1", "e", ".", "1e100000"} {
		if _, err := decimal(json.Number(bad)); err == nil {
			t.Errorf("accepted %q", bad)
		}
	}
	v := sample(t)
	v.Retail = "0.000000000000000000123456789"
	rs, err := normalize([]item{v}, Endpoint)
	if err != nil || rs[0].Price.Amount != v.Retail.String() {
		t.Fatalf("precision lost: %v", err)
	}
}

func TestDistinctPricingAndConflicts(t *testing.T) {
	v := sample(t)
	commit := v
	commit.Type = "Reservation"
	commit.Term = "1 Year"
	commit.Unit = "1 GB/Month"
	dev := v
	dev.Type = "DevTestConsumption"
	euro := v
	euro.Currency = "EUR"
	other := v
	other.Region = "westeurope"
	rs, err := normalize([]item{v, commit, dev, euro, other, v}, Endpoint)
	if err != nil || len(rs) != 5 {
		t.Fatalf("lost pricing distinctions: %d %v", len(rs), err)
	}
	for _, r := range rs {
		if r.PurchaseModel == "committed" && r.Dimensions["reservation_term"] != "1 Year" {
			t.Fatal("lost commitment")
		}
	}
	conflict := v
	conflict.Retail = "99"
	if _, err := normalize([]item{v, conflict}, Endpoint); err == nil {
		t.Fatal("accepted conflicting duplicate")
	}
	excluded := v
	excluded.Product = "Standard Page Blob"
	rs, err = normalize([]item{excluded, v}, Endpoint)
	if err != nil || len(rs) != 1 {
		t.Fatal("scope filter failed")
	}
	// A different currency must not become an upper bound of a USD tier.
	euro.Minimum = "100"
	rs, err = normalize([]item{v, euro}, Endpoint)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range rs {
		if r.Tier.EndQuantity != "" {
			t.Fatal("mixed currency tiers")
		}
	}
}

func TestLive(t *testing.T) {
	if os.Getenv("AZURE_BLOB_LIVE") != "1" {
		t.Skip("opt-in provider network test")
	}
	rs, err := New().Fetch(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("validated %d live pricing records", len(rs))
}
