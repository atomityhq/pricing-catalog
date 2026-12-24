package ovhcloudcompute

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

func findRecord(t *testing.T, records []catalog.PricingRecord, sku string) catalog.PricingRecord {
	t.Helper()

	for _, record := range records {
		if record.SKU == sku {
			return record
		}
	}

	t.Fatalf("record %q not found", sku)
	return catalog.PricingRecord{}
}

func assertRecordJSON(t *testing.T, got catalog.PricingRecord, expected string) {
	t.Helper()

	var want catalog.PricingRecord
	if err := json.Unmarshal([]byte(expected), &want); err != nil {
		t.Fatalf("decode expected record: %v", err)
	}
	if !reflect.DeepEqual(got, want) {
		gotJSON, _ := json.MarshalIndent(got, "", "  ")
		wantJSON, _ := json.MarshalIndent(want, "", "  ")
		t.Fatalf("record mismatch:\n got: %s\nwant: %s", gotJSON, wantJSON)
	}
}

func TestNormalizeInstanceRecord(t *testing.T) {
	const expected = `{
	  "provider": "ovhcloud",
	  "product": "OVHcloud Public Cloud Instances",
	  "sku": "c2-7.consumption",
	  "provider_product_id": "publiccloud-instance",
	  "provider_sku_id": "c2-7.consumption",
	  "region": "BHS1",
	  "purchase_model": "on_demand",
	  "billing_unit": "hour",
	  "pricing_dimension": "instance",
	  "dimensions": {
	    "billing_mode": "hourly",
	    "flavor": "c2-7",
	    "flavor_series": "c2",
	    "instance_family": "compute",
	    "deployment_mode": "1az",
	    "operating_system": "linux"
	  },
	  "price": {"amount": "0.1018", "currency": "EUR"},
	  "source": {
	    "type": "ovh-public-catalog-api",
	    "url": "https://eu.api.ovh.com/1.0/order/catalog/public/cloud?ovhSubsidiary=FR"
	  },
	  "attributes": {
	    "market": "FR",
	    "price_is_net_of_vat": "true",
	    "invoice_name": "c2-7",
	    "pricing_type": "consumption",
	    "pricing_strategy": "tiered",
	    "pricing_mode": "default",
	    "interval_unit_raw": "hour",
	    "addon_tags": "active",
	    "optional_addon_skus": "instance.local-storage-free-gb.hour.consumption",
	    "billing_strategy": "ping",
	    "prorata_unit": "second",
	    "ping_end_policy": "prorata",
	    "available_regions": "BHS1,BHS3,BHS5,DE1,GRA1,GRA3,GRA5,GRA7,SBG1,SBG3,SBG5,SGP1,SYD1,UK1,WAW1",
	    "commercial_name": "c2-7",
	    "commercial_brick": "guaranteed-resources",
	    "commercial_brick_subtype": "cpu",
	    "price_unit_raw": "h",
	    "price_interval_raw": "PT1H",
	    "technical_name": "c2-7",
	    "technical_os_family": "linux",
	    "technical_cpu_cores": "2",
	    "technical_cpu_model": "vCore",
	    "technical_cpu_type": "vCore",
	    "technical_cpu_frequency_ghz": "3",
	    "technical_memory_size": "7",
	    "technical_bandwidth_level_mbps": "250",
	    "technical_bandwidth_unlimited": "false",
	    "technical_bandwidth_guaranteed": "true",
	    "technical_vrack_level_mbps": "300",
	    "technical_vrack_unlimited": "false",
	    "technical_vrack_guaranteed": "false",
	    "technical_storage_raid": "local",
	    "technical_storage_disks": "1x50GB SSD 2000iops"
	  }
	}`

	assertRecordJSON(t, findRecord(t, normalizeFixture(t), "c2-7.consumption"), expected)
}

func TestNormalizeMonthlyWindowsRecord(t *testing.T) {
	record := findRecord(t, normalizeFixture(t), "win-c2-7.monthly.postpaid")

	if record.Price.Amount != "81.22" {
		t.Fatalf("amount = %q, want 81.22", record.Price.Amount)
	}
	if record.BillingUnit != unitMonth {
		t.Fatalf("billing unit = %q, want %q", record.BillingUnit, unitMonth)
	}
	if record.Dimensions["billing_mode"] != billingModeMonthly {
		t.Fatalf("billing_mode = %q, want %q", record.Dimensions["billing_mode"], billingModeMonthly)
	}
	if record.Dimensions["operating_system"] != "windows" {
		t.Fatalf("operating_system = %q, want windows", record.Dimensions["operating_system"])
	}
	if record.Dimensions["deployment_mode"] != deployment1AZ {
		t.Fatalf("deployment_mode = %q, want %q", record.Dimensions["deployment_mode"], deployment1AZ)
	}
	if record.Tier != nil {
		t.Fatalf("single-row addon has tier %+v", record.Tier)
	}
	if record.Attributes["price_interval_raw"] != "P1M" {
		t.Fatalf("price_interval_raw = %q, want P1M", record.Attributes["price_interval_raw"])
	}
}

func TestNormalizeLicenseRecord(t *testing.T) {
	const expected = `{
	  "provider": "ovhcloud",
	  "product": "OVHcloud Public Cloud Instances",
	  "sku": "instance.windows-vcore-license.hour.consumption",
	  "provider_product_id": "publiccloud-windows-vcore-license",
	  "provider_sku_id": "instance.windows-vcore-license.hour.consumption",
	  "region": "global",
	  "purchase_model": "on_demand",
	  "billing_unit": "vCore-hour",
	  "pricing_dimension": "license",
	  "dimensions": {
	    "billing_mode": "hourly",
	    "operating_system": "windows",
	    "license_model": "vcore"
	  },
	  "price": {"amount": "0.0347", "currency": "EUR"},
	  "source": {
	    "type": "ovh-public-catalog-api",
	    "url": "https://eu.api.ovh.com/1.0/order/catalog/public/cloud?ovhSubsidiary=FR"
	  },
	  "attributes": {
	    "market": "FR",
	    "price_is_net_of_vat": "true",
	    "invoice_name": "windows-vcore-license",
	    "pricing_type": "consumption",
	    "pricing_strategy": "tiered",
	    "pricing_mode": "default",
	    "interval_unit_raw": "hour",
	    "addon_tags": "active,addon-licence-windows",
	    "billing_strategy": "ping",
	    "prorata_unit": "hour",
	    "ping_end_policy": "prorata",
	    "price_unit_raw": "vCore*h",
	    "price_interval_raw": "PT1H"
	  }
	}`

	assertRecordJSON(t, findRecord(t, normalizeFixture(t), "instance.windows-vcore-license.hour.consumption"), expected)
}

func TestNormalizeLocalStorageRecord(t *testing.T) {
	const expected = `{
	  "provider": "ovhcloud",
	  "product": "OVHcloud Public Cloud Instances",
	  "sku": "instance.local-storage-gen3-gb.hour.consumption",
	  "provider_product_id": "publiccloud-local-storage-gen3-gb",
	  "provider_sku_id": "instance.local-storage-gen3-gb.hour.consumption",
	  "region": "global",
	  "purchase_model": "on_demand",
	  "billing_unit": "GiB-hour",
	  "pricing_dimension": "local_storage",
	  "dimensions": {
	    "billing_mode": "hourly",
	    "storage_type": "local_storage",
	    "storage_generation": "gen3"
	  },
	  "price": {"amount": "0.0001458", "currency": "EUR"},
	  "source": {
	    "type": "ovh-public-catalog-api",
	    "url": "https://eu.api.ovh.com/1.0/order/catalog/public/cloud?ovhSubsidiary=FR"
	  },
	  "attributes": {
	    "market": "FR",
	    "price_is_net_of_vat": "true",
	    "invoice_name": "local-storage-gen3-gb",
	    "pricing_type": "consumption",
	    "pricing_strategy": "tiered",
	    "pricing_mode": "default",
	    "interval_unit_raw": "hour",
	    "billing_strategy": "ping",
	    "prorata_unit": "second",
	    "ping_end_policy": "prorata"
	  }
	}`

	assertRecordJSON(t, findRecord(t, normalizeFixture(t), "instance.local-storage-gen3-gb.hour.consumption"), expected)
}

func TestNormalizeFreeLocalStorageRecord(t *testing.T) {
	const expected = `{
	  "provider": "ovhcloud",
	  "product": "OVHcloud Public Cloud Instances",
	  "sku": "instance.local-storage-free-gb.hour.consumption",
	  "provider_product_id": "publiccloud-local-storage-free-gb",
	  "provider_sku_id": "instance.local-storage-free-gb.hour.consumption",
	  "region": "global",
	  "purchase_model": "on_demand",
	  "billing_unit": "GiB-hour",
	  "pricing_dimension": "local_storage",
	  "dimensions": {
	    "billing_mode": "hourly",
	    "storage_type": "local_storage",
	    "storage_generation": "free"
	  },
	  "price": {"amount": "0", "currency": "EUR"},
	  "source": {
	    "type": "ovh-public-catalog-api",
	    "url": "https://eu.api.ovh.com/1.0/order/catalog/public/cloud?ovhSubsidiary=FR"
	  },
	  "attributes": {
	    "market": "FR",
	    "price_is_net_of_vat": "true",
	    "invoice_name": "local-storage-free-gb",
	    "pricing_type": "consumption",
	    "pricing_strategy": "tiered",
	    "pricing_mode": "default",
	    "interval_unit_raw": "hour",
	    "billing_strategy": "ping",
	    "prorata_unit": "second",
	    "ping_end_policy": "prorata"
	  }
	}`

	assertRecordJSON(t, findRecord(t, normalizeFixture(t), "instance.local-storage-free-gb.hour.consumption"), expected)
}

func TestPriceAmount(t *testing.T) {
	tests := []struct {
		name string
		raw  int64
		want string
	}{
		{"zero", 0, "0"},
		{"one unit of least precision", 1, "0.00000001"},
		{"c2-7 hourly", 10_180_000, "0.1018"},
		{"c2-7 monthly", 3_661_000_000, "36.61"},
		{"windows hourly", 22_570_000, "0.2257"},
		{"license per vcore hour", 3_470_000, "0.0347"},
		{"local storage per gib hour", 14_580, "0.0001458"},
		{"t2-45 hourly", 80_000_000, "0.8"},
		{"t2-45 monthly whole euros", 57_600_000_000, "576"},
		{"a100-180 monthly", 110_000_000_000, "1100"},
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

func TestRecordCountsAndDimensions(t *testing.T) {
	records := normalizeFixture(t)

	if len(records) != 105 {
		t.Fatalf("len(records) = %d, want 105", len(records))
	}

	dimensions := map[string]int{}
	billingModes := map[string]int{}
	deploymentModes := map[string]int{}
	families := map[string]int{}
	skus := map[string]struct{}{}
	for _, record := range records {
		dimensions[record.PricingDimension]++
		billingModes[record.Dimensions["billing_mode"]]++
		skus[record.SKU] = struct{}{}
		if record.PricingDimension != dimensionInstance {
			continue
		}
		deploymentModes[record.Dimensions["deployment_mode"]]++
		families[record.Dimensions["instance_family"]]++
	}

	wantDimensions := map[string]int{
		dimensionInstance:     102,
		dimensionLicense:      1,
		dimensionLocalStorage: 2,
	}
	if !reflect.DeepEqual(dimensions, wantDimensions) {
		t.Fatalf("dimensions = %v, want %v", dimensions, wantDimensions)
	}
	if len(skus) != 23 {
		t.Fatalf("distinct SKUs = %d, want 23", len(skus))
	}

	wantBillingModes := map[string]int{billingModeHourly: 51, billingModeMonthly: 54}
	if !reflect.DeepEqual(billingModes, wantBillingModes) {
		t.Fatalf("billing modes = %v, want %v", billingModes, wantBillingModes)
	}

	wantDeployments := map[string]int{deployment1AZ: 98, deployment3AZ: 1, deploymentLocalZone: 3}
	if !reflect.DeepEqual(deploymentModes, wantDeployments) {
		t.Fatalf("deployment modes = %v, want %v", deploymentModes, wantDeployments)
	}

	wantFamilies := map[string]int{
		"general_purpose":   5,
		"compute":           60,
		"gpu":               17,
		"memory":            1,
		"discovery":         1,
		"storage_optimized": 14,
		"metal":             1,
		"":                  3,
	}
	if !reflect.DeepEqual(families, wantFamilies) {
		t.Fatalf("instance families = %v, want %v", families, wantFamilies)
	}
}

func TestDeploymentModesAndLocalZoneScopes(t *testing.T) {
	tests := []struct {
		sku            string
		deploymentMode string
		localZoneScope string
		price          string
	}{
		{"b3-16.consumption", deployment1AZ, "", "0.1023"},
		{"b3-16.consumption.3AZ", deployment3AZ, "", "0.1023"},
		{"b3-16.consumption.LZ.EU", deploymentLocalZone, "LZ.EU", "0.1023"},
		{"b3-16.consumption.LZ.EUROZONE", deploymentLocalZone, "LZ.EUROZONE", "0.1023"},
		{"b3-16.consumption.LZ.AF", deploymentLocalZone, "LZ.AF", "0.186"},
	}

	records := normalizeFixture(t)
	for _, test := range tests {
		t.Run(test.sku, func(t *testing.T) {
			record := findRecord(t, records, test.sku)
			if record.Dimensions["deployment_mode"] != test.deploymentMode {
				t.Fatalf("deployment_mode = %q, want %q", record.Dimensions["deployment_mode"], test.deploymentMode)
			}
			if got := record.Dimensions["local_zone_scope"]; got != test.localZoneScope {
				t.Fatalf("local_zone_scope = %q, want %q", got, test.localZoneScope)
			}
			if record.Price.Amount != test.price {
				t.Fatalf("amount = %q, want %q", record.Price.Amount, test.price)
			}
		})
	}
}

func TestAvailableRegionsAndOptionalAddons(t *testing.T) {
	records := normalizeFixture(t)
	record := findRecord(t, records, "r3-16.consumption")

	if got := record.Dimensions["instance_family"]; got != "memory" {
		t.Fatalf("instance_family = %q, want memory", got)
	}
	if got := record.Attributes["available_regions"]; got != "" {
		t.Fatalf("available_regions = %q, want omitted", got)
	}
	if got := record.Attributes["optional_addon_skus"]; got != "instance.local-storage-gen3-gb.hour.consumption,instance.windows-vcore-license.hour.consumption" {
		t.Fatalf("optional_addon_skus = %q", got)
	}

	legacy := findRecord(t, records, "eg-7.consumption")
	if _, ok := legacy.Dimensions["instance_family"]; ok {
		t.Fatalf("legacy flavor guessed instance_family %q", legacy.Dimensions["instance_family"])
	}
	if got := legacy.Attributes["addon_tags"]; got != "legacy" {
		t.Fatalf("legacy addon_tags = %q, want legacy", got)
	}

	metal := findRecord(t, records, "bm-m1.consumption")
	if got := metal.Dimensions["instance_family"]; got != "metal" {
		t.Fatalf("metal instance_family = %q, want metal", got)
	}
	if got := metal.Dimensions["operating_system"]; got != "linux" {
		t.Fatalf("metal operating_system = %q, want linux", got)
	}
}

func TestRegionsAreUnrolled(t *testing.T) {
	records := normalizeFixture(t)
	allRegions := "BHS1,BHS3,BHS5,DE1,GRA1,GRA3,GRA5,GRA7,SBG1,SBG3,SBG5,SGP1,SYD1,UK1,WAW1"
	tests := []struct {
		sku             string
		wantRegions     []string
		wantAvailable   string
		wantRecordCount int
	}{
		{
			sku:             "c2-7.consumption",
			wantRegions:     []string{"BHS1", "BHS3", "BHS5", "DE1", "GRA1", "GRA3", "GRA5", "GRA7", "SBG1", "SBG3", "SBG5", "SGP1", "SYD1", "UK1", "WAW1"},
			wantAvailable:   allRegions,
			wantRecordCount: 15,
		},
		{
			sku:             "c2-7.monthly.postpaid",
			wantRegions:     []string{"BHS1", "BHS3", "BHS5", "DE1", "GRA1", "GRA3", "GRA5", "GRA7", "SBG1", "SBG3", "SBG5", "SGP1", "SYD1", "UK1", "WAW1"},
			wantAvailable:   allRegions,
			wantRecordCount: 15,
		},
		{
			sku:             "i1-45.consumption",
			wantRegions:     []string{"BHS5", "DE1", "GRA5", "GRA7", "SBG5", "UK1", "WAW1"},
			wantAvailable:   "BHS5,DE1,GRA5,GRA7,SBG5,UK1,WAW1",
			wantRecordCount: 7,
		},
		{
			sku:             "r3-16.consumption",
			wantRegions:     []string{"global"},
			wantAvailable:   "",
			wantRecordCount: 1,
		},
	}

	for _, test := range tests {
		t.Run(test.sku, func(t *testing.T) {
			var gotRegions []string
			for _, record := range records {
				if record.SKU != test.sku {
					continue
				}
				gotRegions = append(gotRegions, record.Region)
				if got := record.Attributes["available_regions"]; got != test.wantAvailable {
					t.Fatalf("%s region %s available_regions = %q, want %q", test.sku, record.Region, got, test.wantAvailable)
				}
			}
			if len(gotRegions) != test.wantRecordCount {
				t.Fatalf("%s produced %d records, want %d", test.sku, len(gotRegions), test.wantRecordCount)
			}
			if !reflect.DeepEqual(gotRegions, test.wantRegions) {
				t.Fatalf("%s regions = %v, want %v", test.sku, gotRegions, test.wantRegions)
			}
		})
	}
}

func TestInstanceFamilyFallsBackToTechnicalGPU(t *testing.T) {
	payload := `{
	  "locale": {"currencyCode": "EUR", "subsidiary": "FR"},
	  "addons": [{
	    "planCode": "b300-1920.consumption",
	    "invoiceName": "b300-1920",
	    "product": "publiccloud-instance",
	    "pricingType": "consumption",
	    "pricings": [{"phase": 0, "price": 8560000000, "intervalUnit": "hour", "quantity": {"min": 1, "max": null}}],
	    "blobs": {
	      "technical": {
	        "name": "b300-1920",
	        "gpu": {"model": "B300", "number": 1, "memory": {"size": 288, "interface": "HBM3e"}},
	        "os": {"family": "linux"}
	      },
	      "tags": ["active"]
	    }
	  }]
	}`

	records, err := normalize([]byte(payload), defaultSourceURL)
	if err != nil {
		t.Fatalf("normalize GPU flavor: %v", err)
	}
	if len(records) != 1 {
		t.Fatalf("len(records) = %d, want 1", len(records))
	}
	record := records[0]
	if got := record.Dimensions["instance_family"]; got != "gpu" {
		t.Fatalf("instance_family = %q, want gpu", got)
	}
	if got := record.Dimensions["flavor_series"]; got != "b300" {
		t.Fatalf("flavor_series = %q, want b300", got)
	}
	if got := record.Attributes["technical_gpu_model"]; got != "B300" {
		t.Fatalf("technical_gpu_model = %q, want B300", got)
	}
}

func TestGPUTechnicalAttributes(t *testing.T) {
	record := findRecord(t, normalizeFixture(t), "a100-180.consumption")

	want := map[string]string{
		"technical_gpu_model":            "A100",
		"technical_gpu_count":            "1",
		"technical_gpu_memory_size":      "80",
		"technical_gpu_memory_interface": "HBM2e",
	}
	for key, wantValue := range want {
		if got := record.Attributes[key]; got != wantValue {
			t.Fatalf("%s = %q, want %q", key, got, wantValue)
		}
	}
	if got := record.Attributes["technical_cpu_cores"]; got != "15" {
		t.Fatalf("technical_cpu_cores = %q, want 15", got)
	}
	if got := record.Attributes["technical_storage_disks"]; got != "1x300GB NVMe" {
		t.Fatalf("technical_storage_disks = %q, want 1x300GB NVMe", got)
	}
}

func TestExcludedAddonsAreAbsent(t *testing.T) {
	excluded := []string{
		// Zero-priced placeholders/unreferenced aliases, not published billable
		// rates. The referenced free local-storage tier is emitted explicitly.
		"b4-8.consumption",
		"b4-8.consumption.3AZ",
		"Mi-XXL-256.consumption",
		"instance.local-storage-gen4-gb.hour.consumption",
		// Other Public Cloud products, not compute instance pricing.
		"b2-7.option.dc-adp.consumption",
		"storage-standard.consumption",
		"snapshot.consumption",
		"bandwidth_instance_out.consumption",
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

func TestNormalizeTieredAddon(t *testing.T) {
	payload := `{
	  "locale": {"currencyCode": "EUR", "subsidiary": "FR"},
	  "addons": [{
	    "planCode": "c2-7.consumption",
	    "invoiceName": "c2-7",
	    "product": "publiccloud-instance",
	    "pricingType": "consumption",
	    "pricings": [
	      {"phase": 0, "price": 10000000, "intervalUnit": "hour", "quantity": {"min": 1, "max": 10}},
	      {"phase": 0, "price": 9000000, "intervalUnit": "hour", "quantity": {"min": 11, "max": null}}
	    ]
	  }]
	}`

	records, err := normalize([]byte(payload), defaultSourceURL)
	if err != nil {
		t.Fatalf("normalize tiered addon: %v", err)
	}
	if len(records) != 2 {
		t.Fatalf("len(records) = %d, want 2", len(records))
	}

	wantTiers := map[string]*catalog.Tier{
		"0.1":  {StartQuantity: "1", EndQuantity: "10"},
		"0.09": {StartQuantity: "11"},
	}
	for _, record := range records {
		want, ok := wantTiers[record.Price.Amount]
		if !ok {
			t.Fatalf("unexpected price record: %+v", record)
		}
		if !reflect.DeepEqual(record.Tier, want) {
			t.Fatalf("tier for %s = %+v, want %+v", record.Price.Amount, record.Tier, want)
		}
	}
}

func TestNormalizeErrors(t *testing.T) {
	market := `"locale":{"currencyCode":"EUR","subsidiary":"FR"}`
	instance := func(planCode, intervalUnit string, price int64, quantity string) string {
		return `{
		  "locale":{"currencyCode":"EUR","subsidiary":"FR"},
		  "addons":[{
		    "planCode":"` + planCode + `",
		    "invoiceName":"test",
		    "product":"publiccloud-instance",
		    "pricingType":"consumption",
		    "pricings":[{"phase":0,"price":` + jsonInt(price) + `,"intervalUnit":"` + intervalUnit + `","quantity":` + quantity + `}]
		  }]
		}`
	}

	tests := []struct {
		name    string
		payload string
		want    error
	}{
		{
			name:    "malformed json",
			payload: `{"locale":`,
		},
		{
			name:    "wrong subsidiary",
			payload: `{"locale":{"currencyCode":"EUR","subsidiary":"DE"},"addons":[]}`,
			want:    errUnexpectedMarket,
		},
		{
			name:    "wrong currency",
			payload: `{"locale":{"currencyCode":"USD","subsidiary":"FR"},"addons":[]}`,
			want:    errUnexpectedMarket,
		},
		{
			name:    "no addons",
			payload: `{` + market + `,"addons":[]}`,
		},
		{
			name: "no in-scope addons",
			payload: `{` + market + `,"addons":[{
			  "planCode":"storage-standard.consumption","product":"publiccloud-storage",
			  "pricings":[{"phase":0,"price":972,"intervalUnit":"hour"}]
			}]}`,
			want: errNoScopeAddons,
		},
		{
			name: "only zero-priced in-scope addons",
			payload: `{` + market + `,"addons":[{
			  "planCode":"b4-8.consumption","product":"publiccloud-instance",
			  "pricings":[{"phase":0,"price":0,"intervalUnit":"hour"}]
			}]}`,
		},
		{
			name: "missing pricing rows",
			payload: `{` + market + `,"addons":[{
			  "planCode":"c2-7.consumption","product":"publiccloud-instance","pricings":[]
			}]}`,
			want: errNoPricing,
		},
		{
			name:    "negative price",
			payload: instance("c2-7.consumption", "hour", -1, `{"min":1,"max":null}`),
			want:    errNegativePrice,
		},
		{
			name: "committed pricing",
			payload: `{` + market + `,"addons":[{
			  "planCode":"c2-7.consumption","invoiceName":"test","product":"publiccloud-instance",
			  "pricings":[{"phase":0,"price":10000000,"intervalUnit":"hour","commitment":12,"quantity":{"min":1,"max":null}}]
			}]}`,
			want: errCommittedPrice,
		},
		{
			name: "promotional pricing",
			payload: `{` + market + `,"addons":[{
			  "planCode":"c2-7.consumption","invoiceName":"test","product":"publiccloud-instance",
			  "pricings":[{"phase":0,"price":10000000,"intervalUnit":"hour","promotions":[{"description":"launch discount"}],"quantity":{"min":1,"max":null}}]
			}]}`,
			want: errPromotion,
		},
		{
			name:    "unknown interval unit",
			payload: instance("c2-7.consumption", "minute", 10_000_000, `{"min":1,"max":null}`),
			want:    errUnknownUnit,
		},
		{
			name:    "unsupported suffix",
			payload: instance("c2-7.consumption.unknown", "hour", 10_000_000, `{"min":1,"max":null}`),
			want:    errInvalidPlanCode,
		},
		{
			name:    "billing mode mismatch",
			payload: instance("c2-7.consumption", "month", 10_000_000, `{"min":1,"max":null}`),
			want:    errBillingMismatch,
		},
		{
			name: "missing plan code",
			payload: `{` + market + `,"addons":[{
			  "planCode":"","invoiceName":"test","product":"publiccloud-instance",
			  "pricings":[{"phase":0,"price":10000000,"intervalUnit":"hour"}]
			}]}`,
			want: errMissingField,
		},
		{
			name: "tier phase mismatch",
			payload: `{` + market + `,"addons":[{
			  "planCode":"c2-7.consumption","invoiceName":"test","product":"publiccloud-instance",
			  "pricings":[
			    {"phase":0,"price":10000000,"intervalUnit":"hour","quantity":{"min":1,"max":10}},
			    {"phase":1,"price":9000000,"intervalUnit":"hour","quantity":{"min":11,"max":null}}
			  ]
			}]}`,
			want: errTimePhases,
		},
		{
			name: "tier gap",
			payload: `{` + market + `,"addons":[{
			  "planCode":"c2-7.consumption","invoiceName":"test","product":"publiccloud-instance",
			  "pricings":[
			    {"phase":0,"price":10000000,"intervalUnit":"hour","quantity":{"min":1,"max":10}},
			    {"phase":0,"price":9000000,"intervalUnit":"hour","quantity":{"min":12,"max":null}}
			  ]
			}]}`,
			want: errInvalidTier,
		},
		{
			name: "negative tier minimum",
			payload: `{` + market + `,"addons":[{
			  "planCode":"c2-7.consumption","invoiceName":"test","product":"publiccloud-instance",
			  "pricings":[
			    {"phase":0,"price":10000000,"intervalUnit":"hour","quantity":{"min":-1,"max":10}},
			    {"phase":0,"price":9000000,"intervalUnit":"hour","quantity":{"min":11,"max":null}}
			  ]
			}]}`,
			want: errInvalidTier,
		},
		{
			name: "tier maximum below minimum",
			payload: `{` + market + `,"addons":[{
			  "planCode":"c2-7.consumption","invoiceName":"test","product":"publiccloud-instance",
			  "pricings":[
			    {"phase":0,"price":10000000,"intervalUnit":"hour","quantity":{"min":5,"max":4}},
			    {"phase":0,"price":9000000,"intervalUnit":"hour","quantity":{"min":5,"max":null}}
			  ]
			}]}`,
			want: errInvalidTier,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			_, err := normalize([]byte(test.payload), defaultSourceURL)
			if err == nil {
				t.Fatal("normalize succeeded, want error")
			}
			if test.want != nil && !errors.Is(err, test.want) {
				t.Fatalf("error = %v, want %v", err, test.want)
			}
		})
	}
}

func jsonInt(value int64) string {
	data, _ := json.Marshal(value)
	return string(data)
}
