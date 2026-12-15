package gcpmemorystore

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"pricing-catalog/pkg/catalog"
	"pricing-catalog/pkg/connector"
	"pricing-catalog/pkg/connector/testkit"
)

// fixtureSKUCount is the number of SKUs captured in testdata/source.json.
const fixtureSKUCount = 17

// newFixtureConnector returns a connector backed by testdata/source.json.
func newFixtureConnector(t *testing.T) *Connector {
	t.Helper()

	data, err := os.ReadFile(filepath.Join("testdata", "source.json"))
	if err != nil {
		t.Fatalf("read fixture: %v", err)
	}

	return New(WithReader(bytes.NewReader(data)))
}

// TestLoadSKUsFromFixture checks that the captured payload decodes and that
// every SKU carries the identifiers normalization relies on.
func TestLoadSKUsFromFixture(t *testing.T) {
	skus, err := newFixtureConnector(t).loadSKUs(context.Background())
	if err != nil {
		t.Fatalf("load SKUs: %v", err)
	}

	if len(skus) != fixtureSKUCount {
		t.Fatalf("expected %d fixture SKUs, got %d", fixtureSKUCount, len(skus))
	}

	known := map[string]bool{
		redisServiceID:     true,
		valkeyServiceID:    true,
		memcachedServiceID: true,
	}

	for _, sku := range skus {
		if sku.SKUID == "" {
			t.Errorf("fixture SKU with empty skuId: %q", sku.Description)
		}
		if sku.Description == "" {
			t.Errorf("SKU %q has no description", sku.SKUID)
		}
		if len(sku.PricingInfo) == 0 {
			t.Errorf("SKU %q has no pricingInfo", sku.SKUID)
		}
		if len(sku.PricingInfo) > 0 && len(sku.PricingInfo[0].PricingExpression.TieredRates) == 0 {
			t.Errorf("SKU %q has no tieredRates", sku.SKUID)
		}

		serviceID := providerProductID(sku)
		if serviceID == "" {
			t.Errorf("SKU %q has no service identifier in its resource name", sku.SKUID)
			continue
		}
		if !known[serviceID] {
			t.Errorf("SKU %q belongs to unexpected service %q", sku.SKUID, serviceID)
		}
	}
}

// TestLoadSKUsPagination verifies that the live path follows nextPageToken and
// that the paged result matches the fixture read through WithReader.
func TestLoadSKUsPagination(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("testdata", "source.json"))
	if err != nil {
		t.Fatalf("read fixture: %v", err)
	}

	var full gcpResponse
	if err := json.Unmarshal(data, &full); err != nil {
		t.Fatalf("unmarshal fixture: %v", err)
	}
	if len(full.Skus) < 2 {
		t.Fatal("fixture must contain at least 2 SKUs to test pagination")
	}

	mid := len(full.Skus) / 2
	var requests int

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		w.Header().Set("Content-Type", "application/json")

		switch r.URL.Query().Get("pageToken") {
		case "":
			_ = json.NewEncoder(w).Encode(gcpResponse{Skus: full.Skus[:mid], NextPageToken: "page-2"})
		case "page-2":
			_ = json.NewEncoder(w).Encode(gcpResponse{Skus: full.Skus[mid:]})
		default:
			t.Errorf("unexpected pageToken %q", r.URL.Query().Get("pageToken"))
			w.WriteHeader(http.StatusBadRequest)
		}
	}))
	defer srv.Close()

	c := New(
		WithBaseURL(srv.URL),
		WithHTTPClient(srv.Client()),
		WithServiceIDs("services/TEST"),
	)

	skus, err := c.loadSKUs(context.Background())
	if err != nil {
		t.Fatalf("load SKUs over HTTP: %v", err)
	}
	if requests != 2 {
		t.Fatalf("expected 2 paginated requests, got %d", requests)
	}
	if len(skus) != len(full.Skus) {
		t.Fatalf("paged SKU count %d does not match fixture count %d", len(skus), len(full.Skus))
	}
}

// TestLoadSKUsAllServices verifies that the live path queries every configured
// Cloud Billing service, because Memorystore is split across three of them.
func TestLoadSKUsAllServices(t *testing.T) {
	var requests int

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(gcpResponse{})
	}))
	defer srv.Close()

	c := New(WithBaseURL(srv.URL), WithHTTPClient(srv.Client()))
	if _, err := c.loadSKUs(context.Background()); err != nil {
		t.Fatalf("load SKUs: %v", err)
	}

	if want := len(defaultServiceIDs()); requests != want {
		t.Fatalf("expected %d service requests, got %d", want, requests)
	}
}

// TestLoadSKUsErrors verifies that fetch and decode failures are returned
// rather than silently producing an empty or partial catalog.
func TestLoadSKUsErrors(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
	}))
	defer srv.Close()

	httpConn := New(
		WithBaseURL(srv.URL),
		WithHTTPClient(srv.Client()),
		WithServiceIDs("services/TEST"),
	)
	if _, err := httpConn.loadSKUs(context.Background()); err == nil {
		t.Fatal("expected an error on HTTP 500, got nil")
	}

	badJSON := New(WithReader(bytes.NewBufferString(`{"skus": [`)))
	if _, err := badJSON.loadSKUs(context.Background()); err == nil {
		t.Fatal("expected an error on malformed JSON, got nil")
	}
}

// TestConnectorContract runs the connector through the generic
// connector -> validation -> snapshot pipeline.
//
// It skips while the conversion stubs still return ErrNotImplemented; once the
// pricing mapping is written it must pass unchanged.
func TestConnectorContract(t *testing.T) {
	ctx := context.Background()

	if _, err := newFixtureConnector(t).Fetch(ctx); errors.Is(err, ErrNotImplemented) {
		t.Skipf("conversion logic not written yet: %v", err)
	} else if err != nil {
		t.Fatalf("fetch fixture: %v", err)
	}

	records := testkit.AssertConnectorContract(t, func() connector.Connector {
		return newFixtureConnector(t)
	})

	for _, record := range records {
		if record.Provider != providerName {
			t.Fatalf("expected provider %q, got %q", providerName, record.Provider)
		}
		if record.SKU != record.ProviderSKUID {
			t.Errorf("sku %q: canonical and provider SKU identifiers disagree (%q)", record.SKU, record.ProviderSKUID)
		}
		if record.ProviderProductID == "" {
			t.Errorf("sku %q: provider_product_id is empty", record.SKU)
		}
		if record.Source.Type != defaultSourceType {
			t.Errorf("sku %q: unexpected source type %q", record.SKU, record.Source.Type)
		}
		if record.Region == "" {
			t.Errorf("sku %q: empty region", record.SKU)
		}
	}

	if !slices.IsSortedFunc(records, func(a, b catalog.PricingRecord) int {
		return cmp.Compare(catalog.RecordKey(a), catalog.RecordKey(b))
	}) {
		t.Error("records are not sorted by their canonical key")
	}
}

// recordExpectation describes the records one fixture SKU must produce.
type recordExpectation struct {
	sku           string
	description   string
	records       int
	price         string
	billingUnit   string
	purchaseModel string
	dimensions    map[string]string
}

// fixtureRecordExpectations is the end-to-end spec for the fixture: one row per
// SKU whose treatment is settled. The keys listed in dimensions are the
// proposed vocabulary from normalize.go; extra dimensions are allowed.
//
// SKUs deliberately absent from this table: the Redis Cluster AOF storage and
// network transfer SKUs. Whether those belong in scope is your call, so this
// test does not assert either way (see DESIGN.md). If you narrow the scope to
// one engine, delete the Valkey and Memcached rows and say so in DESIGN.md.
var fixtureRecordExpectations = []recordExpectation{
	{
		sku:           "38BC-F861-2EB5",
		description:   "Redis Capacity Basic M1 (three regions)",
		records:       3,
		price:         "0.0490",
		billingUnit:   "GiB-hour",
		purchaseModel: "on_demand",
		dimensions: map[string]string{
			"engine":        "redis",
			"service_tier":  "basic",
			"capacity_tier": "M1",
			"billing_basis": "capacity",
		},
	},
	{
		sku:           "BF59-06FF-4968",
		description:   "Redis Capacity Basic M2 (three regions)",
		records:       3,
		price:         "0.0270",
		billingUnit:   "GiB-hour",
		purchaseModel: "on_demand",
		dimensions: map[string]string{
			"engine":        "redis",
			"service_tier":  "basic",
			"capacity_tier": "M2",
			"billing_basis": "capacity",
		},
	},
	{
		sku:           "BCFE-C13E-AAB3",
		description:   "Redis Capacity Basic M3 (three regions)",
		records:       3,
		price:         "0.0230",
		billingUnit:   "GiB-hour",
		purchaseModel: "on_demand",
		dimensions: map[string]string{
			"engine":        "redis",
			"service_tier":  "basic",
			"capacity_tier": "M3",
		},
	},
	{
		sku:           "2F0E-CD28-0C69",
		description:   "Redis Capacity Basic M4 (three regions)",
		records:       3,
		price:         "0.0190",
		billingUnit:   "GiB-hour",
		purchaseModel: "on_demand",
		dimensions: map[string]string{
			"engine":        "redis",
			"service_tier":  "basic",
			"capacity_tier": "M4",
		},
	},
	{
		sku:           "3840-99EF-A5FE",
		description:   "Redis Capacity Basic M5 (three regions)",
		records:       3,
		price:         "0.0160",
		billingUnit:   "GiB-hour",
		purchaseModel: "on_demand",
		dimensions: map[string]string{
			"engine":        "redis",
			"service_tier":  "basic",
			"capacity_tier": "M5",
		},
	},
	{
		sku:           "6CC9-917B-40AB",
		description:   "Redis Capacity Standard M1 (three regions)",
		records:       3,
		price:         "0.0640",
		billingUnit:   "GiB-hour",
		purchaseModel: "on_demand",
		dimensions: map[string]string{
			"engine":        "redis",
			"service_tier":  "standard",
			"capacity_tier": "M1",
			"billing_basis": "capacity",
		},
	},
	{
		sku:           "7B1D-4C2E-9A10",
		description:   "Redis Capacity Standard M2 on demand (three regions)",
		records:       3,
		price:         "0.0540",
		billingUnit:   "GiB-hour",
		purchaseModel: "on_demand",
		dimensions: map[string]string{
			"engine":        "redis",
			"service_tier":  "standard",
			"capacity_tier": "M2",
		},
	},
	{
		sku:           "8C2E-5D3F-0B21",
		description:   "Redis Capacity Standard M2, one year commitment (three regions)",
		records:       3,
		price:         "0.0432",
		billingUnit:   "GiB-hour",
		purchaseModel: "committed",
		dimensions: map[string]string{
			"engine":          "redis",
			"service_tier":    "standard",
			"capacity_tier":   "M2",
			"commitment_term": "1_year",
		},
	},
	{
		sku:           "9D3F-6E40-1C32",
		description:   "Redis Capacity Standard M2, three year commitment (three regions)",
		records:       3,
		price:         "0.0324",
		billingUnit:   "GiB-hour",
		purchaseModel: "committed",
		dimensions: map[string]string{
			"engine":          "redis",
			"service_tier":    "standard",
			"capacity_tier":   "M2",
			"commitment_term": "3_year",
		},
	},
	{
		sku:           "AE50-7F51-2D43",
		description:   "Standard M4 node billed per node for read replicas",
		records:       1,
		price:         "0.0190",
		billingUnit:   "hour",
		purchaseModel: "on_demand",
		dimensions: map[string]string{
			"engine":        "redis",
			"service_tier":  "standard",
			"capacity_tier": "M4",
			"billing_basis": "node",
			"replicas":      "enabled",
		},
	},
	{
		sku:           "B1C7-8A62-3E54",
		description:   "Valkey highmem-medium node",
		records:       1,
		price:         "0.1923",
		billingUnit:   "hour",
		purchaseModel: "on_demand",
		dimensions: map[string]string{
			"engine":        "valkey",
			"node_type":     "highmem-medium",
			"billing_basis": "node",
		},
	},
	{
		sku:           "51C9-83DD-1F83",
		description:   "Memcached vCPU charge",
		records:       1,
		price:         "0.0500",
		billingUnit:   "hour",
		purchaseModel: "on_demand",
		dimensions: map[string]string{
			"engine":        "memcached",
			"billing_basis": "vcpu",
		},
	},
	{
		sku:           "EB18-89D1-036F",
		description:   "Memcached memory charge, nodes up to 4 GiB",
		records:       1,
		price:         "0.0044",
		billingUnit:   "GiB-hour",
		purchaseModel: "on_demand",
		dimensions: map[string]string{
			"engine":        "memcached",
			"billing_basis": "memory",
		},
	},
	{
		sku:           "AF84-AD5F-E9AC",
		description:   "Memcached memory charge, nodes above 4 GiB",
		records:       1,
		price:         "0.0089",
		billingUnit:   "GiB-hour",
		purchaseModel: "on_demand",
		dimensions: map[string]string{
			"engine":        "memcached",
			"billing_basis": "memory",
		},
	},
}

// TestCandidate_FixtureRecords is the end-to-end conversion test: it fails
// until the stubs in normalize.go are implemented, then it locks the fixture's
// expected records in place.
func TestCandidate_FixtureRecords(t *testing.T) {
	records, err := newFixtureConnector(t).Fetch(context.Background())
	if errors.Is(err, ErrNotImplemented) {
		t.Skipf("conversion logic not written yet: %v", err)
	}
	if err != nil {
		t.Fatalf("fetch fixture: %v", err)
	}

	bySKU := make(map[string][]catalog.PricingRecord, len(fixtureRecordExpectations))
	for _, record := range records {
		bySKU[record.SKU] = append(bySKU[record.SKU], record)
	}

	for _, want := range fixtureRecordExpectations {
		got := bySKU[want.sku]
		if len(got) != want.records {
			t.Errorf("%s (%s): got %d records, want %d", want.sku, want.description, len(got), want.records)
			continue
		}

		regions := make(map[string]struct{}, len(got))
		for _, record := range got {
			regions[record.Region] = struct{}{}

			if record.Price.Amount != want.price {
				t.Errorf("%s (%s): price %q, want %q", want.sku, want.description, record.Price.Amount, want.price)
			}
			if record.Price.Currency != "USD" {
				t.Errorf("%s (%s): currency %q, want USD", want.sku, want.description, record.Price.Currency)
			}
			if record.BillingUnit != want.billingUnit {
				t.Errorf("%s (%s): billing unit %q, want %q", want.sku, want.description, record.BillingUnit, want.billingUnit)
			}
			if record.PurchaseModel != want.purchaseModel {
				t.Errorf("%s (%s): purchase model %q, want %q", want.sku, want.description, record.PurchaseModel, want.purchaseModel)
			}
			if record.PricingDimension == "" {
				t.Errorf("%s (%s): empty pricing dimension", want.sku, want.description)
			}
			for key, value := range want.dimensions {
				if record.Dimensions[key] != value {
					t.Errorf("%s (%s): dimension %q = %q, want %q", want.sku, want.description, key, record.Dimensions[key], value)
				}
			}
		}

		if len(regions) != want.records {
			t.Errorf("%s (%s): %d distinct regions for %d records, want one record per region", want.sku, want.description, len(regions), want.records)
		}
	}
}
