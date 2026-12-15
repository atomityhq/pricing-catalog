package gcpmemorystore

import (
	"encoding/json"
	"errors"
	"testing"
)

// The tests in this file come in two groups.
//
// Generic helpers (extractRegions, buildTier, providerProductID) are already
// implemented and their tests pass today. They are here so a regression in the
// plumbing shows up immediately.
//
// The TestCandidate_* tests exercise the conversion stubs in normalize.go. They
// skip while a stub still returns ErrNotImplemented and start running for real
// as soon as it is implemented. Those are the tests you are expected to turn
// green.

// skipWhileNotImplemented skips the calling test while the stub it exercises is
// still unwritten, so the scaffold stays green instead of red.
func skipWhileNotImplemented(t *testing.T, err error) {
	t.Helper()
	if errors.Is(err, ErrNotImplemented) {
		t.Skipf("conversion logic not written yet: %v", err)
	}
}

// serviceDisplayName returns the Cloud Billing service display name that
// carries the given service identifier, matching the live API.
func serviceDisplayName(serviceID string) string {
	switch serviceID {
	case redisServiceID:
		return "Cloud Memorystore for Redis"
	case memcachedServiceID:
		return "Cloud Memorystore for Memcached"
	default:
		return "Cloud Memorystore"
	}
}

// testSKU builds a minimal Cloud Billing Catalog SKU for a unit test.
func testSKU(serviceID, skuID, description, usageType, usageUnit string, nanos int32, regions ...string) gcpSKU {
	return gcpSKU{
		Name:        serviceID + "/skus/" + skuID,
		SKUID:       skuID,
		Description: description,
		Category: gcpCategory{
			ServiceDisplayName: serviceDisplayName(serviceID),
			ResourceFamily:     "ApplicationServices",
			ResourceGroup:      "Memorystore",
			UsageType:          usageType,
		},
		ServiceRegions: regions,
		PricingInfo: []gcpPricingInfo{{
			EffectiveTime: "2026-11-01T00:00:00Z",
			PricingExpression: gcpPricingExpression{
				UsageUnit: usageUnit,
				TieredRates: []gcpTierRate{{
					StartUsageAmount: json.Number("0"),
					UnitPrice:        gcpMoney{CurrencyCode: "USD", Units: "0", Nanos: nanos},
				}},
			},
		}},
		ServiceProviderName: "Google",
	}
}

// TestExtractRegions covers the region unrolling used by every record.
func TestExtractRegions(t *testing.T) {
	cases := []struct {
		name string
		sku  gcpSKU
		want []string
	}{
		{
			name: "three regions from the Iowa/South Carolina/Oregon combo",
			sku:  testSKU(redisServiceID, "X", "Redis Capacity Basic M1", "OnDemand", "GiBy.h", 49000000, "us-central1", "us-east1", "us-west1"),
			want: []string{"us-central1", "us-east1", "us-west1"},
		},
		{
			name: "duplicates and mixed case collapse",
			sku:  testSKU(redisServiceID, "X", "Redis Capacity Basic M1", "OnDemand", "GiBy.h", 49000000, "US-Central1", "us-central1", " "),
			want: []string{"us-central1"},
		},
		{
			name: "geoTaxonomy regions are the fallback",
			sku: gcpSKU{
				SKUID:       "X",
				Description: "Memorystore for Redis Cluster: Network Data Transfer",
				GeoTaxonomy: gcpGeoTaxonomy{Type: "MULTI_REGIONAL", Regions: []string{"europe-west1"}},
			},
			want: []string{"europe-west1"},
		},
		{
			name: "no region information falls back to global",
			sku:  gcpSKU{SKUID: "X", Description: "Redis Capacity Basic M1"},
			want: []string{"global"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := extractRegions(tc.sku)
			if len(got) != len(tc.want) {
				t.Fatalf("got %v, want %v", got, tc.want)
			}
			for i := range got {
				if got[i] != tc.want[i] {
					t.Fatalf("got %v, want %v", got, tc.want)
				}
			}
		})
	}
}

// TestBuildTier covers the tier interval construction, which turns GCP's
// lower-bound-only brackets into canonical [start, end) tiers.
func TestBuildTier(t *testing.T) {
	rates := []gcpTierRate{
		{StartUsageAmount: json.Number("0")},
		{StartUsageAmount: json.Number("100")},
	}

	first, err := buildTier(rates, 0)
	if err != nil {
		t.Fatalf("build tier 0: %v", err)
	}
	if first.StartQuantity != "0" || first.EndQuantity != "100" {
		t.Fatalf("tier 0 = %+v, want 0..100", first)
	}

	last, err := buildTier(rates, 1)
	if err != nil {
		t.Fatalf("build tier 1: %v", err)
	}
	if last.StartQuantity != "100" || last.EndQuantity != "" {
		t.Fatalf("final tier = %+v, want 100..open", last)
	}

	if _, err := buildTier(rates, 2); err == nil {
		t.Fatal("expected an error for an out-of-range tier index")
	}
}

// TestProviderProductID covers recovering the Cloud Billing service from a SKU
// resource name.
func TestProviderProductID(t *testing.T) {
	sku := testSKU(valkeyServiceID, "B1C7-8A62-3E54", "Memorystore for Valkey: highmem-medium Iowa", "OnDemand", "h", 192300000, "us-central1")
	if got := providerProductID(sku); got != valkeyServiceID {
		t.Fatalf("provider product id = %q, want %q", got, valkeyServiceID)
	}
	if got := sourceURL(sku); got != serviceURL(valkeyServiceID) {
		t.Fatalf("source url = %q, want %q", got, serviceURL(valkeyServiceID))
	}
	if got := providerProductID(gcpSKU{SKUID: "X"}); got != "" {
		t.Fatalf("expected empty provider product id, got %q", got)
	}
}

// TestCandidate_FormatPrice pins the exact decimal rule: integer units plus
// nanos expanded without float64, trailing zeros trimmed, at least four
// decimal places.
func TestCandidate_FormatPrice(t *testing.T) {
	_, err := formatPrice(gcpMoney{})
	skipWhileNotImplemented(t, err)

	valid := []struct {
		name  string
		money gcpMoney
		want  string
	}{
		{"basic m1 capacity", gcpMoney{Units: "0", Nanos: 49000000}, "0.0490"},
		{"one year commitment", gcpMoney{Units: "0", Nanos: 43200000}, "0.0432"},
		{"sub-cent aof storage", gcpMoney{Units: "0", Nanos: 547950}, "0.00054795"},
		{"valkey backup rate", gcpMoney{Units: "0", Nanos: 111110}, "0.00011111"},
		{"valkey node rate", gcpMoney{Units: "0", Nanos: 192300000}, "0.1923"},
		{"memcached memory rate", gcpMoney{Units: "0", Nanos: 4400000}, "0.0044"},
		{"five cents", gcpMoney{Units: "0", Nanos: 50000000}, "0.0500"},
		{"large node", gcpMoney{Units: "1", Nanos: 627400000}, "1.6274"},
		{"whole units", gcpMoney{Units: "12", Nanos: 0}, "12.0000"},
		{"zero", gcpMoney{Units: "0", Nanos: 0}, "0.0000"},
	}

	for _, tc := range valid {
		t.Run(tc.name, func(t *testing.T) {
			got, err := formatPrice(tc.money)
			if err != nil {
				t.Fatalf("formatPrice: %v", err)
			}
			if got != tc.want {
				t.Fatalf("formatPrice(%+v) = %q, want %q", tc.money, got, tc.want)
			}
		})
	}

	invalid := []struct {
		name  string
		money gcpMoney
	}{
		{"negative units", gcpMoney{Units: "-1", Nanos: 0}},
		{"nanos out of range", gcpMoney{Units: "0", Nanos: 1000000000}},
		{"negative nanos", gcpMoney{Units: "0", Nanos: -1}},
		{"non-numeric units", gcpMoney{Units: "abc", Nanos: 0}},
	}

	for _, tc := range invalid {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := formatPrice(tc.money); err == nil {
				t.Fatalf("formatPrice(%+v) returned no error", tc.money)
			}
		})
	}
}

// TestCandidate_NormalizeBillingUnit pins the canonical billing units.
func TestCandidate_NormalizeBillingUnit(t *testing.T) {
	_, err := normalizeBillingUnit("")
	skipWhileNotImplemented(t, err)

	cases := []struct {
		unit string
		want string
	}{
		{"GiBy.h", "GiB-hour"},
		{"h", "hour"},
		{"GBy.h", "GB-hour"},
		{"GiBy", "GiB"},
		{"GiBy.mo", "GiB-month"},
		{"", "unit"},
		{"weird_unit", "weird_unit"},
	}

	for _, tc := range cases {
		t.Run(tc.unit, func(t *testing.T) {
			got, err := normalizeBillingUnit(tc.unit)
			if err != nil {
				t.Fatalf("normalizeBillingUnit(%q): %v", tc.unit, err)
			}
			if got != tc.want {
				t.Fatalf("normalizeBillingUnit(%q) = %q, want %q", tc.unit, got, tc.want)
			}
		})
	}
}

// TestCandidate_PurchaseModel pins the purchase model mapping, including how
// GCP publishes committed use as separate SKUs.
func TestCandidate_PurchaseModel(t *testing.T) {
	_, err := resolvePurchaseModel(gcpSKU{})
	skipWhileNotImplemented(t, err)

	cases := []struct {
		name      string
		usageType string
		want      string
	}{
		{"pay as you go", "OnDemand", "on_demand"},
		{"one year commitment", "Commit1Yr", "committed"},
		{"three year commitment", "Commit3Yr", "committed"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			sku := testSKU(redisServiceID, "X", "Redis Capacity Standard M2", tc.usageType, "GiBy.h", 54000000, "us-central1")
			got, err := resolvePurchaseModel(sku)
			if err != nil {
				t.Fatalf("resolvePurchaseModel: %v", err)
			}
			if got != tc.want {
				t.Fatalf("resolvePurchaseModel(%q) = %q, want %q", tc.usageType, got, tc.want)
			}
		})
	}
}

// TestCandidate_ResolveProduct pins one product per engine.
func TestCandidate_ResolveProduct(t *testing.T) {
	_, err := resolveProduct(gcpSKU{})
	skipWhileNotImplemented(t, err)

	cases := []struct {
		name string
		sku  gcpSKU
		want string
	}{
		{
			name: "redis instance capacity",
			sku:  testSKU(redisServiceID, "X", "Redis Capacity Basic M1 Iowa", "OnDemand", "GiBy.h", 49000000, "us-central1"),
			want: "Memorystore for Redis",
		},
		{
			name: "valkey node",
			sku:  testSKU(valkeyServiceID, "X", "Memorystore for Valkey: highmem-medium Iowa", "OnDemand", "h", 192300000, "us-central1"),
			want: "Memorystore for Valkey",
		},
		{
			name: "memcached memory",
			sku:  testSKU(memcachedServiceID, "X", "Custom RAM M1 Iowa", "OnDemand", "GiBy.h", 4400000, "us-central1"),
			want: "Memorystore for Memcached",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := resolveProduct(tc.sku)
			if err != nil {
				t.Fatalf("resolveProduct: %v", err)
			}
			if got != tc.want {
				t.Fatalf("resolveProduct(%q) = %q, want %q", tc.sku.Description, got, tc.want)
			}
		})
	}
}

// TestCandidate_PricingDimension pins the primary priced thing per SKU kind.
func TestCandidate_PricingDimension(t *testing.T) {
	_, err := resolvePricingDimension(gcpSKU{})
	skipWhileNotImplemented(t, err)

	cases := []struct {
		name string
		sku  gcpSKU
		want string
	}{
		{
			name: "redis provisioned capacity",
			sku:  testSKU(redisServiceID, "X", "Redis Capacity Standard M2 Iowa", "OnDemand", "GiBy.h", 54000000, "us-central1"),
			want: "capacity",
		},
		{
			name: "valkey node",
			sku:  testSKU(valkeyServiceID, "X", "Memorystore for Valkey: highmem-medium Iowa", "OnDemand", "h", 192300000, "us-central1"),
			want: "node",
		},
		{
			name: "memcached vcpu",
			sku:  testSKU(memcachedServiceID, "X", "Custom Core M1 Iowa", "OnDemand", "h", 50000000, "us-central1"),
			want: "vcpu",
		},
		{
			name: "memcached memory",
			sku:  testSKU(memcachedServiceID, "X", "Custom RAM M2 Iowa", "OnDemand", "GiBy.h", 8900000, "us-central1"),
			want: "memory",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := resolvePricingDimension(tc.sku)
			if err != nil {
				t.Fatalf("resolvePricingDimension: %v", err)
			}
			if got != tc.want {
				t.Fatalf("resolvePricingDimension(%q) = %q, want %q", tc.sku.Description, got, tc.want)
			}
		})
	}
}

// TestCandidate_ExtractDimensions pins the dimensions that keep commercially
// different prices apart. Only the listed keys are checked; extra dimensions
// are allowed.
func TestCandidate_ExtractDimensions(t *testing.T) {
	_, err := extractDimensions(gcpSKU{})
	skipWhileNotImplemented(t, err)

	cases := []struct {
		name string
		sku  gcpSKU
		want map[string]string
	}{
		{
			name: "basic m2 capacity",
			sku:  testSKU(redisServiceID, "X", "Redis Capacity Basic M2 Iowa", "OnDemand", "GiBy.h", 27000000, "us-central1"),
			want: map[string]string{"engine": "redis", "service_tier": "basic", "capacity_tier": "M2", "billing_basis": "capacity"},
		},
		{
			name: "standard m4 node with read replicas",
			sku:  testSKU(redisServiceID, "X", "Redis Capacity Standard M4 Node with read replicas Iowa", "OnDemand", "h", 19000000, "us-central1"),
			want: map[string]string{"engine": "redis", "service_tier": "standard", "capacity_tier": "M4", "billing_basis": "node", "replicas": "enabled"},
		},
		{
			name: "three year commitment",
			sku:  testSKU(redisServiceID, "X", "Commitment v3: Redis Capacity Standard M2 Iowa", "Commit3Yr", "GiBy.h", 32400000, "us-central1"),
			want: map[string]string{"engine": "redis", "service_tier": "standard", "capacity_tier": "M2", "commitment_term": "3_year"},
		},
		{
			name: "valkey node type",
			sku:  testSKU(valkeyServiceID, "X", "Memorystore for Valkey: highmem-medium Iowa", "OnDemand", "h", 192300000, "us-central1"),
			want: map[string]string{"engine": "valkey", "node_type": "highmem-medium", "billing_basis": "node"},
		},
		{
			name: "memcached vcpu charge",
			sku:  testSKU(memcachedServiceID, "X", "Custom Core M1 Iowa", "OnDemand", "h", 50000000, "us-central1"),
			want: map[string]string{"engine": "memcached", "billing_basis": "vcpu"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := extractDimensions(tc.sku)
			if err != nil {
				t.Fatalf("extractDimensions: %v", err)
			}
			for key, want := range tc.want {
				if got[key] != want {
					t.Errorf("dimension %q = %q, want %q (all dimensions: %#v)", key, got[key], want, got)
				}
			}
		})
	}
}

// TestCandidate_ScopeFilter pins only the unambiguous scope cases. Whether the
// cluster, AOF storage, backup and network transfer SKUs belong in scope is
// your decision; see DESIGN.md.
func TestCandidate_ScopeFilter(t *testing.T) {
	_, err := isSupportedScope(gcpSKU{})
	skipWhileNotImplemented(t, err)

	cases := []struct {
		name string
		sku  gcpSKU
		want bool
	}{
		{
			name: "redis instance capacity is in scope",
			sku:  testSKU(redisServiceID, "X", "Redis Capacity Basic M1 Iowa", "OnDemand", "GiBy.h", 49000000, "us-central1"),
			want: true,
		},
		{
			name: "valkey node is in scope",
			sku:  testSKU(valkeyServiceID, "X", "Memorystore for Valkey: highmem-medium Iowa", "OnDemand", "h", 192300000, "us-central1"),
			want: true,
		},
		{
			name: "memcached core charge is in scope",
			sku:  testSKU(memcachedServiceID, "X", "Custom Core M1 Iowa", "OnDemand", "h", 50000000, "us-central1"),
			want: true,
		},
		{
			name: "a compute engine SKU is not in scope",
			sku: gcpSKU{
				Name:        "services/6F81-5844-456A/skus/0012-DF7B-477A",
				SKUID:       "0012-DF7B-477A",
				Description: "N1 Predefined Instance Core running in Americas",
				Category: gcpCategory{
					ServiceDisplayName: "Compute Engine",
					ResourceFamily:     "Compute",
					ResourceGroup:      "N1Standard",
					UsageType:          "OnDemand",
				},
				ServiceRegions: []string{"us-central1"},
			},
			want: false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := isSupportedScope(tc.sku)
			if err != nil {
				t.Fatalf("isSupportedScope: %v", err)
			}
			if got != tc.want {
				t.Fatalf("isSupportedScope(%q) = %v, want %v", tc.sku.Description, got, tc.want)
			}
		})
	}
}

// TestNormalizeRequiresSKUID and friends guard the plumbing that surrounds the
// stubs: these errors must survive any implementation.
func TestNormalizeRequiresSKUID(t *testing.T) {
	if _, err := normalizeSKU(gcpSKU{Description: "Redis Capacity Basic M1 Iowa"}); err == nil {
		t.Fatal("expected an error for a SKU without a skuId")
	}

	noPricing := gcpSKU{SKUID: "X", Description: "Redis Capacity Basic M1 Iowa"}
	if _, err := normalizeSKU(noPricing); err == nil {
		t.Fatal("expected an error for a SKU without pricingInfo")
	}
}

// TestNormalizeEmptyResult checks that a filter which drops everything is an
// error rather than an empty catalog.
func TestNormalizeEmptyResult(t *testing.T) {
	_, err := normalize(nil)
	if err == nil {
		t.Fatal("expected an error for an empty SKU stream")
	}
}

// TestScopeAOFAndNetworkTransfer pins the scope boundary for persistence and
// network transfer SKUs: AOF storage is in scope with charge="aof_storage",
// while inter-region network transfer is excluded.
func TestScopeAOFAndNetworkTransfer(t *testing.T) {
	valkeyAOF := testSKU(valkeyServiceID, "84C4-64DC-7AE8", "Memorystore for Valkey: AOF Storage Iowa", "OnDemand", "GBy.h", 547950, "us-central1")
	redisAOF := testSKU(redisServiceID, "A6C0-6426-E169", "Memorystore for Redis Cluster: AOF Storage Iowa", "OnDemand", "GiBy.h", 547950, "us-central1")
	transfer := testSKU(redisServiceID, "3270-7096-928F", "Memorystore for Redis Cluster: Network Data Transfer GCP Inter Region within North America", "OnDemand", "GiBy", 20000000, "us-central1")

	for _, sku := range []gcpSKU{valkeyAOF, redisAOF} {
		inScope, err := isSupportedScope(sku)
		if err != nil {
			t.Fatalf("isSupportedScope(%q): %v", sku.SKUID, err)
		}
		if !inScope {
			t.Fatalf("expected %q (%q) to be in scope", sku.SKUID, sku.Description)
		}
		dim, err := resolvePricingDimension(sku)
		if err != nil || dim != "aof_storage" {
			t.Fatalf("resolvePricingDimension(%q) = (%q, %v), want (\"aof_storage\", nil)", sku.SKUID, dim, err)
		}
		dims, err := extractDimensions(sku)
		if err != nil || dims["charge"] != "aof_storage" {
			t.Fatalf("extractDimensions(%q) = (%#v, %v), want charge=\"aof_storage\"", sku.SKUID, dims, err)
		}
	}

	inScope, err := isSupportedScope(transfer)
	if err != nil {
		t.Fatalf("isSupportedScope(%q): %v", transfer.SKUID, err)
	}
	if inScope {
		t.Fatalf("expected %q (%q) to be out of scope", transfer.SKUID, transfer.Description)
	}
}
