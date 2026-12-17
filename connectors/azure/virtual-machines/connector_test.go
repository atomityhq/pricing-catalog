package azurevirtualmachines

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"pricing-catalog/internal/pipeline"
	"pricing-catalog/pkg/catalog"
	"pricing-catalog/pkg/connector"
	"pricing-catalog/pkg/connector/testkit"
)

func loadFixture(t *testing.T) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", "prices.json"))
	if err != nil {
		t.Fatalf("read fixture: %v", err)
	}
	return data
}

func newFixtureConnector(t *testing.T) connector.Connector {
	t.Helper()
	return New(WithReader(bytes.NewReader(loadFixture(t))))
}

func fetchFixture(t *testing.T) []catalog.PricingRecord {
	t.Helper()
	records, err := newFixtureConnector(t).Fetch(context.Background())
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}
	return records
}

func findRecord(t *testing.T, records []catalog.PricingRecord, match func(catalog.PricingRecord) bool) catalog.PricingRecord {
	t.Helper()
	for _, record := range records {
		if match(record) {
			return record
		}
	}
	t.Fatal("matching record not found")
	return catalog.PricingRecord{}
}

func TestConnectorContract(t *testing.T) {
	records := testkit.AssertConnectorContract(t, func() connector.Connector {
		return newFixtureConnector(t)
	})

	if len(records) != 15 {
		t.Fatalf("expected 15 records from fixture, got %d", len(records))
	}
	if err := catalog.ValidateRecords(records); err != nil {
		t.Fatalf("ValidateRecords: %v", err)
	}
}

func TestPurchaseModelCoverage(t *testing.T) {
	counts := make(map[string]int)
	for _, record := range fetchFixture(t) {
		counts[record.PurchaseModel]++
	}

	want := map[string]int{
		"on_demand":    5,
		"spot":         3,
		"low_priority": 1,
		"dev_test":     1,
		"savings_plan": 2,
		"reserved":     3,
	}
	if len(counts) != len(want) {
		t.Fatalf("unexpected purchase models: got %#v, want %#v", counts, want)
	}
	for model, expected := range want {
		if counts[model] != expected {
			t.Errorf("%s: got %d, want %d", model, counts[model], expected)
		}
	}
}

func TestConsumptionNormalization(t *testing.T) {
	record := findRecord(t, fetchFixture(t), func(r catalog.PricingRecord) bool {
		return r.Product == "Virtual Machines DSv3 Series" &&
			r.SKU == "Standard_D2s_v3" &&
			r.PurchaseModel == "on_demand" &&
			r.Price.Amount == "0.096"
	})

	if record.Provider != "azure" {
		t.Errorf("Provider: got %q, want azure", record.Provider)
	}
	if record.Region != "eastus" {
		t.Errorf("Region: got %q, want eastus", record.Region)
	}
	if record.BillingUnit != "hour" || record.PricingDimension != "usage" {
		t.Errorf("units: billing=%q dimension=%q", record.BillingUnit, record.PricingDimension)
	}
	if record.Price.Currency != "USD" {
		t.Errorf("Currency: got %q, want USD", record.Price.Currency)
	}
	if record.ProviderProductID != "DZH318Z0BQ50" || record.ProviderSKUID == "" {
		t.Errorf("provider identifiers: product=%q sku=%q", record.ProviderProductID, record.ProviderSKUID)
	}
	if record.Attributes["meter_id"] != "ae331802-83a5-4b9e-b287-85675f794e3d" {
		t.Errorf("meter_id not preserved: %q", record.Attributes["meter_id"])
	}
	if record.Dimensions["arm_sku_name"] != "Standard_D2s_v3" {
		t.Errorf("armSkuName not preserved: %#v", record.Dimensions)
	}
	if record.Source.Type != defaultSourceType || record.Source.URL != sourceURL {
		t.Errorf("Source: got %#v", record.Source)
	}
	parsedSourceURL, err := url.Parse(record.Source.URL)
	if err != nil {
		t.Fatalf("parse Source.URL: %v", err)
	}
	if got := parsedSourceURL.Query().Get("$filter"); got != vmFilter {
		t.Errorf("Source.URL filter: got %q, want %q", got, vmFilter)
	}
	if record.Attributes["api_version"] != defaultAPIVersion {
		t.Errorf("api_version: got %q", record.Attributes["api_version"])
	}
	if record.Attributes["price_source_field"] != "retailPrice" {
		t.Errorf("price_source_field: got %q", record.Attributes["price_source_field"])
	}
}

func TestOperatingSystemMetadata(t *testing.T) {
	records := fetchFixture(t)

	windows := findRecord(t, records, func(r catalog.PricingRecord) bool {
		return r.Product == "Virtual Machines DSv3 Series Windows" && r.PurchaseModel == "on_demand"
	})
	if windows.Dimensions["operating_system"] != "windows" {
		t.Errorf("Windows product OS dimension: got %q", windows.Dimensions["operating_system"])
	}

	linuxSeries := findRecord(t, records, func(r catalog.PricingRecord) bool {
		return r.Product == "Virtual Machines DSv3 Series" && r.PurchaseModel == "on_demand" && r.Price.Amount == "0.096"
	})
	if _, ok := linuxSeries.Dimensions["operating_system"]; ok {
		t.Errorf("OS must not be inferred from productName without an explicit marker: %#v", linuxSeries.Dimensions)
	}
}

func TestSpotAndLowPriorityClassification(t *testing.T) {
	records := fetchFixture(t)

	spot := findRecord(t, records, func(r catalog.PricingRecord) bool {
		return r.SKU == "Standard_D2s_v3" && r.PurchaseModel == "spot" && r.Price.Amount == "0.01919"
	})
	if spot.Dimensions["meter_variant"] != "spot" || spot.Dimensions["sku_name"] != "D2s v3 Spot" {
		t.Errorf("Spot meter metadata not preserved: %#v", spot.Dimensions)
	}
	// Spot is a Consumption meter, not its own provider `type` value.
	if spot.Dimensions["source_type"] != "Consumption" {
		t.Errorf("source type: got %q", spot.Dimensions["source_type"])
	}
	if spot.EffectiveTo == nil || !spot.EffectiveTo.Equal(time.Date(2026, 11, 30, 23, 59, 0, 0, time.UTC)) {
		t.Errorf("effectiveEndDate not mapped: %v", spot.EffectiveTo)
	}

	lowPriority := findRecord(t, records, func(r catalog.PricingRecord) bool {
		return r.PurchaseModel == "low_priority"
	})
	if lowPrice := lowPriority.Price.Amount; lowPrice != "0.019" {
		t.Errorf("Low Priority price: got %q", lowPrice)
	}
	if lowPriority.Dimensions["meter_variant"] != "low_priority" {
		t.Errorf("Low Priority meter variant lost: %#v", lowPriority.Dimensions)
	}
}

func TestDevTestConsumptionMapping(t *testing.T) {
	record := findRecord(t, fetchFixture(t), func(r catalog.PricingRecord) bool {
		return r.PurchaseModel == "dev_test"
	})
	if record.Price.Amount != "4.032" {
		t.Errorf("price: got %q", record.Price.Amount)
	}
	if record.Dimensions["source_type"] != "DevTestConsumption" {
		t.Errorf("source_type: got %q", record.Dimensions["source_type"])
	}
}

func TestReservationNormalization(t *testing.T) {
	records := fetchFixture(t)

	oneYear := findRecord(t, records, func(r catalog.PricingRecord) bool {
		return r.PurchaseModel == "reserved" &&
			r.Product == "Virtual Machines Ev4 Series" &&
			r.Attributes["commitment_term"] == "1 Year"
	})
	threeYears := findRecord(t, records, func(r catalog.PricingRecord) bool {
		return r.PurchaseModel == "reserved" &&
			r.Product == "Virtual Machines Ev4 Series" &&
			r.Attributes["commitment_term"] == "3 Years"
	})

	if oneYear.Price.Amount != "20768.0" {
		t.Errorf("1-year reservation price: got %q", oneYear.Price.Amount)
	}
	if threeYears.Price.Amount != "39841.0" {
		t.Errorf("3-year reservation price: got %q", threeYears.Price.Amount)
	}
	if oneYear.BillingUnit != "hour" || oneYear.PricingDimension != "commitment" {
		t.Errorf("reservation units: billing=%q dimension=%q", oneYear.BillingUnit, oneYear.PricingDimension)
	}
	if oneYear.Dimensions["unit_of_measure"] != "1 Hour" {
		t.Errorf("raw unitOfMeasure not retained: %#v", oneYear.Dimensions)
	}
	if oneYear.Attributes["price_semantics"] != "upfront_total_for_commitment_term" {
		t.Errorf("price semantics: got %q", oneYear.Attributes["price_semantics"])
	}
	if oneYear.ProviderSKUID == threeYears.ProviderSKUID {
		t.Error("different reservation terms must have different provider SKU identifiers")
	}
	if oneYear.Tier != nil {
		t.Errorf("flat zero-minimum reservation should not have a tier: %#v", oneYear.Tier)
	}
}

func TestSavingsPlanNormalization(t *testing.T) {
	records := fetchFixture(t)

	base := findRecord(t, records, func(r catalog.PricingRecord) bool {
		return r.Product == "Virtual Machines Ev4 Series" &&
			r.PurchaseModel == "on_demand" && r.Price.Amount == "4.032"
	})
	oneYear := findRecord(t, records, func(r catalog.PricingRecord) bool {
		return r.PurchaseModel == "savings_plan" && r.Dimensions["commitment_term"] == "1 Year"
	})
	threeYears := findRecord(t, records, func(r catalog.PricingRecord) bool {
		return r.PurchaseModel == "savings_plan" && r.Dimensions["commitment_term"] == "3 Years"
	})

	if oneYear.Price.Amount != "2.7264384" || threeYears.Price.Amount != "1.9083456" {
		t.Errorf("savings plan prices: 1y=%q 3y=%q", oneYear.Price.Amount, threeYears.Price.Amount)
	}
	for _, record := range []catalog.PricingRecord{oneYear, threeYears} {
		if record.Product != base.Product || record.SKU != base.SKU || record.Region != base.Region {
			t.Errorf("savings plan lost parent product identity: %#v", record)
		}
		if record.BillingUnit != "hour" || record.PricingDimension != "usage" {
			t.Errorf("savings plan units: %q/%q", record.BillingUnit, record.PricingDimension)
		}
		if record.Attributes["savings_plan_parent_sku_id"] != base.Attributes["sku_id"] ||
			record.Attributes["savings_plan_parent_meter_id"] != base.Attributes["meter_id"] {
			t.Errorf("savings plan parent identifiers lost: %#v", record.Attributes)
		}
		if record.ProviderSKUID == base.ProviderSKUID {
			t.Error("savings plan must not reuse the consumption provider SKU identifier")
		}
		if record.Attributes["price_source_field"] != "savingsPlan.retailPrice" {
			t.Errorf("price source field: %q", record.Attributes["price_source_field"])
		}
	}
	if oneYear.ProviderSKUID == threeYears.ProviderSKUID {
		t.Error("savings plan terms must be distinguishable")
	}
}

func TestRegionCurrencyAndTier(t *testing.T) {
	records := fetchFixture(t)

	eur := findRecord(t, records, func(r catalog.PricingRecord) bool {
		return r.Price.Currency == "EUR"
	})
	if eur.Region != "westeurope" || eur.Dimensions["location"] != "EU West" {
		t.Errorf("region mapping: region=%q location=%q", eur.Region, eur.Dimensions["location"])
	}

	tiered := findRecord(t, records, func(r catalog.PricingRecord) bool {
		return r.Tier != nil
	})
	if tiered.Tier.StartQuantity != "100.0" || tiered.Tier.EndQuantity != "" {
		t.Errorf("tier: got %#v", tiered.Tier)
	}
	if tiered.Dimensions["tier_minimum_units"] != "100.0" {
		t.Errorf("tier_minimum_units: got %q", tiered.Dimensions["tier_minimum_units"])
	}
}

func TestSKUIdentifierFallback(t *testing.T) {
	record := findRecord(t, fetchFixture(t), func(r catalog.PricingRecord) bool {
		return r.SKU == "A1 v1"
	})
	if record.Attributes["sku_source_field"] != "skuName" {
		t.Errorf("sku source: got %q", record.Attributes["sku_source_field"])
	}
	if _, ok := record.Attributes["availability_id"]; ok {
		t.Error("null availabilityId must not be fabricated")
	}
}

func TestOutOfScopeItemsExcluded(t *testing.T) {
	for _, record := range fetchFixture(t) {
		if record.Product == "Premium SSD Managed Disks" {
			t.Fatal("out-of-scope service was normalized")
		}
	}
}

func TestDeterministicOutputAndNoCollisions(t *testing.T) {
	var first []byte
	for i := 0; i < 5; i++ {
		records := fetchFixture(t)
		encoded, err := json.Marshal(records)
		if err != nil {
			t.Fatalf("marshal run %d: %v", i, err)
		}
		if i == 0 {
			first = encoded
			continue
		}
		if string(encoded) != string(first) {
			t.Fatalf("run %d produced different output", i)
		}
	}

	seen := make(map[string]struct{})
	for _, record := range fetchFixture(t) {
		key := catalog.RecordKey(record)
		if _, exists := seen[key]; exists {
			t.Fatalf("RecordKey collision: %s", key)
		}
		seen[key] = struct{}{}
	}
}

func TestPipelineIntegration(t *testing.T) {
	options := pipeline.BuildOptions{
		Version:     "v1.0.0-azure-vm",
		GeneratedAt: time.Date(2026, 11, 26, 12, 0, 0, 0, time.UTC),
	}

	snapshot, err := pipeline.BuildSnapshot(context.Background(), newFixtureConnector(t), options)
	if err != nil {
		t.Fatalf("BuildSnapshot: %v", err)
	}
	if len(snapshot.Records) != 15 {
		t.Fatalf("snapshot records: got %d, want 15", len(snapshot.Records))
	}

	var buf bytes.Buffer
	if err := pipeline.BuildAndWriteJSON(context.Background(), newFixtureConnector(t), options, &buf); err != nil {
		t.Fatalf("BuildAndWriteJSON: %v", err)
	}
	loaded, err := catalog.LoadJSON(&buf)
	if err != nil {
		t.Fatalf("LoadJSON: %v", err)
	}
	if len(loaded.Records) != len(snapshot.Records) {
		t.Fatalf("round-trip record count: got %d, want %d", len(loaded.Records), len(snapshot.Records))
	}
}

func TestEmptyFixtureRejectedByPipeline(t *testing.T) {
	connector := New(WithReader(strings.NewReader(`{"Items":[],"NextPageLink":null}`)))
	_, err := pipeline.BuildSnapshot(context.Background(), connector, pipeline.BuildOptions{
		Version:     "test",
		GeneratedAt: time.Unix(0, 0).UTC(),
	})
	if !errors.Is(err, pipeline.ErrEmptyCatalog) {
		t.Fatalf("expected ErrEmptyCatalog, got %v", err)
	}
}
