package cloudrun

import (
	"encoding/json"
	"maps"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"pricing-catalog/pkg/catalog"
)

func TestNormalizeCatalog(t *testing.T) {
	items := loadCatalogSKUs(t)
	records, err := normalize(items)
	if err != nil {
		t.Fatal(err)
	}
	if len(records) != 1147 {
		t.Fatalf("got %d records, want 1147", len(records))
	}
	if err := catalog.ValidateRecords(records); err != nil {
		t.Fatal(err)
	}

	counts := make(map[string]int)
	for _, r := range records {
		if r.Provider != "gcp" || r.Product != "Cloud Run" || r.ProviderProductID != "152E-C115-5142" || r.ProviderSKUID != r.SKU {
			t.Fatalf("unexpected identifiers for %q: %+v", r.SKU, r)
		}
		counts[r.SKU]++
	}
	if len(counts) != 738 {
		t.Fatalf("got %d distinct SKUs, want 738", len(counts))
	}
	for _, item := range items {
		want := len(item.ServiceRegions) * len(item.PricingInfo[0].PricingExpression.TieredRates)
		if got := counts[item.SKUID]; got != want {
			t.Fatalf("SKU %s: got %d records, want %d", item.SKUID, got, want)
		}
	}
	again, err := normalize(items)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(records, again) {
		t.Fatal("normalizing the same catalog twice produced different records")
	}
}

func fixtureSKU(t *testing.T, id string) sku {
	t.Helper()
	for _, item := range loadCatalogSKUs(t) {
		if item.SKUID == id {
			return item
		}
	}
	t.Fatalf("missing fixture SKU %s", id)
	return sku{}
}

func TestNormalizeMissingEffectiveTime(t *testing.T) {
	item := fixtureSKU(t, "2DA5-55D3-E679")
	item.PricingInfo[0].EffectiveTime = time.Time{}
	records, err := normalizeSKU(item)
	if err != nil {
		t.Fatal(err)
	}
	if len(records) != 2 {
		t.Fatalf("got %d records, want 2", len(records))
	}
	for _, r := range records {
		if r.EffectiveFrom != nil {
			t.Errorf("got EffectiveFrom %v, want nil for missing effectiveTime", r.EffectiveFrom)
		}
	}
}

func TestNormalizeRequests(t *testing.T) {
	item := fixtureSKU(t, "2DA5-55D3-E679")
	records, err := normalizeSKU(item)
	if err != nil {
		t.Fatal(err)
	}
	if len(records) != 2 {
		t.Fatalf("got %d records, want 2", len(records))
	}
	wantDims := map[string]string{"workload": "service", "billing_model": "request_based"}
	wantAttrs := map[string]string{
		"description": "Requests", "resource_family": "ApplicationServices",
		"resource_group": "Compute", "usage_type": "OnDemand", "display_quantity": "1000000",
		"aggregation_level": "ACCOUNT", "aggregation_interval": "MONTHLY", "aggregation_count": "1",
	}
	wantSource := catalog.Source{
		Type: "gcp_cloud_billing_catalog",
		URL:  "https://cloudbilling.googleapis.com/v1/services/152E-C115-5142/skus",
	}
	for _, r := range records {
		if r.Region != "global" || r.BillingUnit != "count" || r.PricingDimension != "requests" || r.PurchaseModel != "on_demand" {
			t.Fatalf("unexpected request mapping: %+v", r)
		}
		if !maps.Equal(r.Dimensions, wantDims) || !maps.Equal(r.Attributes, wantAttrs) {
			t.Fatalf("dimensions %v, attributes %v", r.Dimensions, r.Attributes)
		}
		if r.Source != wantSource || r.EffectiveFrom == nil || !r.EffectiveFrom.Equal(item.PricingInfo[0].EffectiveTime) || r.EffectiveTo != nil {
			t.Fatalf("unexpected source or validity window: %+v", r)
		}
	}
	assertRate(t, records[0], "0", "2000000", "0")
	assertRate(t, records[1], "2000000", "", "0.0000004")

	records[0].Dimensions["workload"] = "changed"
	records[0].Attributes["description"] = "changed"
	if records[1].Dimensions["workload"] != "service" || records[1].Attributes["description"] != "Requests" {
		t.Fatal("records share mutable maps")
	}
}

func assertRate(t *testing.T, r catalog.PricingRecord, start, end, amount string) {
	t.Helper()
	wantTier := catalog.Tier{StartQuantity: start, EndQuantity: end}
	wantPrice := catalog.Money{Amount: amount, Currency: "USD"}
	if r.Tier == nil || *r.Tier != wantTier || r.Price != wantPrice {
		t.Fatalf("%s/%s: got tier %+v, price %+v, want %+v, %+v", r.SKU, r.Region, r.Tier, r.Price, wantTier, wantPrice)
	}
}

func TestNormalizeNetworkRegions(t *testing.T) {
	item := fixtureSKU(t, "0C22-3157-F0C9")
	records, err := normalizeSKU(item)
	if err != nil {
		t.Fatal(err)
	}
	if len(records) != 39 {
		t.Fatalf("got %d records, want 13 regions x 3 tiers", len(records))
	}
	byRegion := make(map[string][]catalog.PricingRecord)
	for _, r := range records {
		if r.BillingUnit != "GiBy" || r.PricingDimension != "network" || r.Dimensions["network_route"] != "Europe to Europe" {
			t.Fatalf("unexpected network mapping: %+v", r)
		}
		byRegion[r.Region] = append(byRegion[r.Region], r)
	}
	for _, region := range item.ServiceRegions {
		rates := byRegion[region]
		if len(rates) != 3 {
			t.Fatalf("%s: got %d tiers, want 3", region, len(rates))
		}
		assertRate(t, rates[0], "0", "10240", "0.105")
		assertRate(t, rates[1], "10240", "153600", "0.08")
		assertRate(t, rates[2], "153600", "", "0.06")
	}
}

func TestNormalizeSingleRate(t *testing.T) {
	for _, tc := range []struct {
		id, model, resource, amount string
		dimensions                  map[string]string
	}{
		{"0011-69F5-3E19", "on_demand", "memory", "0.000002", map[string]string{"workload": "job", "billing_model": "instance_based"}},
		{"02B2-B3FA-95FF", "committed", "commitment", "1", map[string]string{"commitment_type": "committed_use_discount", "commitment_term": "1_year"}},
		{"0208-4868-BB79", "committed", "commitment", "0.0083", map[string]string{"commitment_type": "dollar_based_v1", "commitment_term": "3_years"}},
	} {
		t.Run(tc.id, func(t *testing.T) {
			records, err := normalizeSKU(fixtureSKU(t, tc.id))
			if err != nil {
				t.Fatal(err)
			}
			if len(records) != 1 {
				t.Fatalf("got %d records, want 1", len(records))
			}
			r := records[0]
			if r.PurchaseModel != tc.model || r.PricingDimension != tc.resource || !maps.Equal(r.Dimensions, tc.dimensions) {
				t.Fatalf("unexpected mapping: %+v", r)
			}
			for key := range r.Attributes {
				if strings.HasPrefix(key, "aggregation_") {
					t.Fatalf("unexpected attribute %q without aggregation info", key)
				}
			}
			assertRate(t, r, "0", "", tc.amount)
		})
	}
}

func TestNormalizeInvalidSKU(t *testing.T) {
	valid := fixtureSKU(t, "0011-69F5-3E19")
	requests := fixtureSKU(t, "2DA5-55D3-E679")
	for _, tc := range []struct {
		name   string
		change func(*sku)
	}{
		{"missing ID", func(s *sku) { s.SKUID = "" }},
		{"no regions", func(s *sku) { s.ServiceRegions = nil }},
		{"no pricing", func(s *sku) { s.PricingInfo = nil }},
		{"multiple prices", func(s *sku) { s.PricingInfo = append(s.PricingInfo, s.PricingInfo[0]) }},
		{"unknown family", func(s *sku) { s.Category.ResourceFamily = "unknown" }},
		{"unknown usage", func(s *sku) { s.Category.UsageType = "unknown" }},
		{"no rates", func(s *sku) { s.PricingInfo[0].PricingExpression.TieredRates = nil }},
		{"bad nanos", func(s *sku) { s.PricingInfo[0].PricingExpression.TieredRates[1].UnitPrice.Nanos = -1 }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			bad := requests
			bad.PricingInfo = slices.Clone(requests.PricingInfo)
			expr := &bad.PricingInfo[0].PricingExpression
			expr.TieredRates = slices.Clone(expr.TieredRates)
			tc.change(&bad)
			got, err := normalize([]sku{valid, bad})
			if err == nil || len(got) != 0 {
				t.Fatalf("got %d records, err %v, want error without partial results", len(got), err)
			}
			if bad.SKUID != "" && !strings.Contains(err.Error(), "SKU "+bad.SKUID) {
				t.Errorf("missing SKU ID in error context: %v", err)
			}
		})
	}
}

func TestBuildTierInvalidBounds(t *testing.T) {
	for _, tc := range []struct {
		name        string
		start, next json.Number
	}{
		{"missing start", "", "1"},
		{"negative start", "-1", "1"},
		{"missing next boundary", "0", ""},
		{"negative next boundary", "0", "-1"},
		{"exponent", "0", "1e3"},
		{"leading zero", "01", "2"},
		{"fraction notation", "1/2", "1"},
		{"duplicate", "10", "10"},
		{"equal decimals", "10.0", "10.00"},
		{"decreasing", "10", "2"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rates := []tieredRate{{StartUsageAmount: tc.start}, {StartUsageAmount: tc.next}}
			if tier, err := buildTier(rates, 0); err == nil || tier != nil {
				t.Fatalf("got tier %+v, err %v, want nil tier and error", tier, err)
			}
		})
	}
}

func TestBuildTierExactDecimals(t *testing.T) {
	// These distinct boundaries round to the same float64.
	rates := []tieredRate{
		{StartUsageAmount: "1.00000000000000001"},
		{StartUsageAmount: "1.000000000000000020"},
	}
	for i, want := range []catalog.Tier{
		{StartQuantity: "1.00000000000000001", EndQuantity: "1.000000000000000020"},
		{StartQuantity: "1.000000000000000020"},
	} {
		got, err := buildTier(rates, i)
		if err != nil || got == nil || *got != want {
			t.Fatalf("tier %d: got %+v, err %v, want %+v", i, got, err, want)
		}
	}
}

func TestBuildTierInvalidIndex(t *testing.T) {
	for _, index := range []int{-1, 1} {
		if _, err := buildTier([]tieredRate{{StartUsageAmount: "0"}}, index); err == nil {
			t.Errorf("expected error for index %d", index)
		}
	}
}
