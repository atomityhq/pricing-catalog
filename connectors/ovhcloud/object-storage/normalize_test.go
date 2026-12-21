package ovhcloudobjectstorage

import (
	"encoding/json"
	"errors"
	"os"
	"reflect"
	"testing"

	"pricing-catalog/pkg/catalog"
)

const fixturePath = "testdata/catalog.json"

func readFixture(t *testing.T) []byte {
	t.Helper()

	data, err := os.ReadFile(fixturePath)
	if err != nil {
		t.Fatalf("read fixture: %v", err)
	}
	return data
}

func normalizeFixture(t *testing.T) []catalog.PricingRecord {
	t.Helper()

	records, err := normalize(readFixture(t), defaultSourceURL)
	if err != nil {
		t.Fatalf("normalize fixture: %v", err)
	}
	return records
}

func findRecord(t *testing.T, records []catalog.PricingRecord, sku, tierStart string) catalog.PricingRecord {
	t.Helper()

	for _, record := range records {
		if record.SKU != sku {
			continue
		}
		if tierStart == "" {
			if record.Tier == nil {
				return record
			}
			continue
		}
		if record.Tier != nil && record.Tier.StartQuantity == tierStart {
			return record
		}
	}

	t.Fatalf("record %q with tier start %q not found", sku, tierStart)
	return catalog.PricingRecord{}
}

func TestNormalizeStorageRecord(t *testing.T) {
	const expected = `{
	  "provider": "ovhcloud",
	  "product": "OVHcloud Object Storage",
	  "sku": "storage-standard-3AZ.consumption",
	  "provider_product_id": "publiccloud-storage",
	  "provider_sku_id": "storage-standard-3AZ.consumption",
	  "region": "global",
	  "purchase_model": "on_demand",
	  "billing_unit": "GiB-hour",
	  "pricing_dimension": "storage",
	  "dimensions": {
	    "storage_class": "standard",
	    "deployment_mode": "3az"
	  },
	  "price": {"amount": "0.00001917", "currency": "EUR"},
	  "tier": {"start_quantity": "1", "end_quantity": "37376000"},
	  "source": {
	    "type": "ovh-public-catalog-api",
	    "url": "https://eu.api.ovh.com/1.0/order/catalog/public/cloud?ovhSubsidiary=FR"
	  },
	  "attributes": {
	    "market": "FR",
	    "price_is_net_of_vat": "true",
	    "invoice_name": "storage-standard",
	    "commercial_name": "storage-standard-3AZ.consumption",
	    "brick_subtype": "Standard object storage - S3 API - 3AZ",
	    "price_unit_raw": "GiB*h",
	    "price_interval_raw": "PT1H",
	    "billing_strategy": "sum",
	    "prorata_unit": "hour",
	    "pricing_strategy": "tiered",
	    "pricing_mode": "default",
	    "available_regions": "eu-west-par,eu-south-mil"
	  }
	}`

	var want catalog.PricingRecord
	if err := json.Unmarshal([]byte(expected), &want); err != nil {
		t.Fatalf("decode expected record: %v", err)
	}

	got := findRecord(t, normalizeFixture(t), "storage-standard-3AZ.consumption", "1")
	if !reflect.DeepEqual(got, want) {
		gotJSON, _ := json.MarshalIndent(got, "", "  ")
		t.Fatalf("record mismatch:\n got: %s", gotJSON)
	}
}

func TestPriceAmount(t *testing.T) {
	tests := []struct {
		name string
		raw  int64
		want string
	}{
		{"zero", 0, "0"},
		{"one unit of least precision", 1, "0.00000001"},
		{"standard one az hour", 972, "0.00000972"},
		{"standard three az hour", 1917, "0.00001917"},
		{"high performance hour", 2500, "0.000025"},
		{"local zone eu hour", 2750, "0.0000275"},
		{"local zone af hour", 4932, "0.00004932"},
		{"retrieval per gib", 400_000, "0.004"},
		{"restore per gib", 900_000, "0.009"},
		{"active archive retrieval", 1_800_000, "0.018"},
		{"whole euro", 100_000_000, "1"},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got, err := priceAmount(test.raw)
			if err != nil {
				t.Fatalf("priceAmount(%d): %v", test.raw, err)
			}
			if got != test.want {
				t.Fatalf("priceAmount(%d) = %q, want %q", test.raw, got, test.want)
			}
		})
	}

	if _, err := priceAmount(-1); !errors.Is(err, errNegativePrice) {
		t.Fatalf("priceAmount(-1) error = %v, want %v", err, errNegativePrice)
	}
}

func TestRecordCounts(t *testing.T) {
	records := normalizeFixture(t)

	if len(records) != 29 {
		t.Fatalf("len(records) = %d, want 29", len(records))
	}

	dimensions := map[string]int{}
	skus := map[string]struct{}{}
	for _, record := range records {
		dimensions[record.PricingDimension]++
		skus[record.SKU] = struct{}{}
	}

	wantDimensions := map[string]int{
		dimensionStorage:       12,
		dimensionRetrieval:     4,
		dimensionEarlyDeletion: 4,
		dimensionDataTransfer:  9,
	}
	if !reflect.DeepEqual(dimensions, wantDimensions) {
		t.Fatalf("dimensions = %v, want %v", dimensions, wantDimensions)
	}
	if len(skus) != 27 {
		t.Fatalf("distinct SKUs = %d, want 27", len(skus))
	}
}

func TestExcludedAddonsAreAbsent(t *testing.T) {
	excluded := []string{
		"storage-standard.monthly.postpaid",
		"storage.consumption",
		"coldarchive.archive.hour.consumption",
		"restored-storage_storage-standard.consumption",
		"storage-api-call.consumption",
		"storage-glacier-ir.consumption",
		"image.consumption",
		"bandwidth_storage-standard_in.consumption",
		"bandwidth_storage-glacier-ir_out.consumption",
	}

	present := map[string]struct{}{}
	for _, record := range normalizeFixture(t) {
		present[record.SKU] = struct{}{}
	}

	for _, sku := range excluded {
		if _, ok := present[sku]; ok {
			t.Fatalf("excluded addon %q was normalized", sku)
		}
	}
}

func TestTiersForStandardThreeAZ(t *testing.T) {
	records := normalizeFixture(t)

	var tiers []*catalog.Tier
	var amounts []string
	for _, record := range records {
		if record.SKU != "storage-standard-3AZ.consumption" {
			if record.Tier != nil {
				t.Fatalf("single-rate record %q has tier %+v", record.SKU, record.Tier)
			}
			continue
		}
		tiers = append(tiers, record.Tier)
		amounts = append(amounts, record.Price.Amount)
	}

	wantTiers := []*catalog.Tier{
		{StartQuantity: "1", EndQuantity: "37376000"},
		{StartQuantity: "37376001", EndQuantity: "373760000"},
		{StartQuantity: "373760001"},
	}
	if !reflect.DeepEqual(tiers, wantTiers) {
		t.Fatalf("tiers = %+v, want %+v", tiers, wantTiers)
	}

	wantAmounts := []string{"0.00001917", "0.00001712", "0.00001506"}
	if !reflect.DeepEqual(amounts, wantAmounts) {
		t.Fatalf("amounts = %v, want %v", amounts, wantAmounts)
	}
}

func TestLocalZoneScopes(t *testing.T) {
	records := normalizeFixture(t)

	tests := []struct {
		sku   string
		scope string
		price string
	}{
		{"storage-standard.consumption.LZ", "LZ", "0.00000972"},
		{"storage-standard.consumption.LZ.EU", "LZ.EU", "0.0000275"},
		{"storage-standard.consumption.LZ.AF", "LZ.AF", "0.00004932"},
	}

	for _, test := range tests {
		t.Run(test.scope, func(t *testing.T) {
			record := findRecord(t, records, test.sku, "")
			if record.Dimensions["deployment_mode"] != deploymentLocalZone {
				t.Fatalf("deployment_mode = %q", record.Dimensions["deployment_mode"])
			}
			if record.Dimensions["local_zone_scope"] != test.scope {
				t.Fatalf("local_zone_scope = %q, want %q", record.Dimensions["local_zone_scope"], test.scope)
			}
			if record.Price.Amount != test.price {
				t.Fatalf("amount = %q, want %q", record.Price.Amount, test.price)
			}
			if _, ok := record.Attributes["available_regions"]; ok {
				t.Fatal("local zone record must not claim an S3 region list")
			}
		})
	}
}

func TestRetrievalRecords(t *testing.T) {
	records := normalizeFixture(t)

	tests := []struct {
		sku      string
		kind     string
		price    string
		duration string
	}{
		{"retrieval_storage-standard-ia.consumption", retrievalGetObject, "0.004", "730"},
		{"retrieval_storage-standard-ia-3AZ.consumption", retrievalGetObject, "0.004", "730"},
		{"retrieval_storage-glacier-ir-3AZ.consumption", retrievalGetObject, "0.018", "2190"},
		{"deep-archive-restore-3AZ.consumption", retrievalRestore, "0.009", "4380"},
	}

	for _, test := range tests {
		t.Run(test.sku, func(t *testing.T) {
			record := findRecord(t, records, test.sku, "")
			if record.PricingDimension != dimensionRetrieval {
				t.Fatalf("dimension = %q", record.PricingDimension)
			}
			if record.Dimensions["retrieval_type"] != test.kind {
				t.Fatalf("retrieval_type = %q, want %q", record.Dimensions["retrieval_type"], test.kind)
			}
			if record.BillingUnit != unitGiB {
				t.Fatalf("billing_unit = %q, want %q", record.BillingUnit, unitGiB)
			}
			if record.Price.Amount != test.price {
				t.Fatalf("amount = %q, want %q", record.Price.Amount, test.price)
			}
			if record.Attributes["minimum_storage_duration_hours"] != test.duration {
				t.Fatalf("minimum_storage_duration_hours = %q, want %q", record.Attributes["minimum_storage_duration_hours"], test.duration)
			}
		})
	}
}

func TestEarlyDeletionRecords(t *testing.T) {
	records := normalizeFixture(t)

	record := findRecord(t, records, "earlydelete_storage-standard-ia.consumption", "")
	if record.PricingDimension != dimensionEarlyDeletion {
		t.Fatalf("dimension = %q", record.PricingDimension)
	}
	if record.BillingUnit != unitGiBHour {
		t.Fatalf("billing_unit = %q, want %q", record.BillingUnit, unitGiBHour)
	}
	if record.Price.Amount != "0.00000548" {
		t.Fatalf("amount = %q", record.Price.Amount)
	}

	wantAttributes := map[string]string{
		"minimum_storage_duration_hours": "730",
		"minimum_storage_duration_days":  "30",
		"source_storage_sku":             "storage-standard-ia.consumption",
		"early_deletion_formula":         earlyDeletionFormula,
	}
	for key, want := range wantAttributes {
		if got := record.Attributes[key]; got != want {
			t.Fatalf("attribute %q = %q, want %q", key, got, want)
		}
	}
	if _, ok := record.Attributes["price_unit_raw"]; ok {
		t.Fatal("early deletion has no raw unit, so price_unit_raw must be omitted")
	}

	coldArchive := findRecord(t, records, "earlydelete_storage-deep-archive-3AZ.consumption", "")
	if coldArchive.Attributes["minimum_storage_duration_days"] != "180" {
		t.Fatalf("cold archive minimum days = %q, want 180", coldArchive.Attributes["minimum_storage_duration_days"])
	}
}

func TestEgressRecords(t *testing.T) {
	records := normalizeFixture(t)

	count := 0
	for _, record := range records {
		if record.PricingDimension != dimensionDataTransfer {
			continue
		}
		count++

		if record.BillingUnit != unitGiB {
			t.Fatalf("%s billing_unit = %q", record.SKU, record.BillingUnit)
		}
		if record.Price.Amount != "0" {
			t.Fatalf("%s amount = %q, want 0", record.SKU, record.Price.Amount)
		}
		if record.Dimensions["direction"] != directionOut {
			t.Fatalf("%s direction = %q", record.SKU, record.Dimensions["direction"])
		}
		if record.Tier != nil {
			t.Fatalf("%s must not carry a tier", record.SKU)
		}
	}

	if count != 9 {
		t.Fatalf("egress records = %d, want 9", count)
	}
}

func TestNormalizeRejectsUnexpectedMarket(t *testing.T) {
	data := mutateCatalog(t, func(payload *catalogFile) {
		payload.Locale.Subsidiary = "US"
	})

	if _, err := normalize(data, defaultSourceURL); !errors.Is(err, errUnexpectedMarket) {
		t.Fatalf("error = %v, want %v", err, errUnexpectedMarket)
	}
}

func TestNormalizeRejectsUnknownUnit(t *testing.T) {
	data := mutateCatalog(t, func(payload *catalogFile) {
		item := findAddon(t, payload, "storage-high-perf.consumption")
		item.Blobs.Commercial.Price.Unit = "GiB*minute"
	})

	if _, err := normalize(data, defaultSourceURL); !errors.Is(err, errUnknownUnit) {
		t.Fatalf("error = %v, want %v", err, errUnknownUnit)
	}
}

func TestNormalizeAcceptsPartialCatalog(t *testing.T) {
	data := mutateCatalog(t, func(payload *catalogFile) {
		kept := payload.Addons[:0]
		for _, item := range payload.Addons {
			if item.PlanCode == "deep-archive-restore-3AZ.consumption" {
				continue
			}
			kept = append(kept, item)
		}
		payload.Addons = kept
	})

	records, err := normalize(data, defaultSourceURL)
	if err != nil {
		t.Fatalf("normalize partial catalog: %v", err)
	}
	if len(records) != 28 {
		t.Fatalf("len(records) = %d, want 28", len(records))
	}
}

func TestNormalizeRejectsCatalogWithoutScope(t *testing.T) {
	data := mutateCatalog(t, func(payload *catalogFile) {
		kept := payload.Addons[:0]
		for _, item := range payload.Addons {
			if _, ok := scope[item.PlanCode]; ok {
				continue
			}
			kept = append(kept, item)
		}
		payload.Addons = kept
	})

	if _, err := normalize(data, defaultSourceURL); !errors.Is(err, errNoScopeAddons) {
		t.Fatalf("error = %v, want %v", err, errNoScopeAddons)
	}
}

func TestNormalizeIsDeterministic(t *testing.T) {
	first := normalizeFixture(t)
	second := normalizeFixture(t)

	if !reflect.DeepEqual(first, second) {
		t.Fatal("normalize output differs between runs")
	}
}

func TestRecordsPassCanonicalValidation(t *testing.T) {
	if err := catalog.ValidateRecords(normalizeFixture(t)); err != nil {
		t.Fatalf("canonical validation: %v", err)
	}
}

func mutateCatalog(t *testing.T, mutate func(*catalogFile)) []byte {
	t.Helper()

	var payload catalogFile
	if err := json.Unmarshal(readFixture(t), &payload); err != nil {
		t.Fatalf("decode fixture: %v", err)
	}

	mutate(&payload)

	data, err := json.Marshal(payload)
	if err != nil {
		t.Fatalf("encode mutated catalog: %v", err)
	}
	return data
}

func findAddon(t *testing.T, payload *catalogFile, planCode string) *addon {
	t.Helper()

	for i := range payload.Addons {
		if payload.Addons[i].PlanCode == planCode {
			return &payload.Addons[i]
		}
	}

	t.Fatalf("addon %q not present in fixture", planCode)
	return nil
}
