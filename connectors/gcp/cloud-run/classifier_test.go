package cloudrun

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestClassifyServiceSKUs(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("testdata", "source.json"))
	if err != nil {
		t.Fatalf("read fixture: %v", err)
	}
	var response apiResponse
	if err := json.Unmarshal(data, &response); err != nil {
		t.Fatalf("decode fixture: %v", err)
	}

	// Each request-based SKU covers multiple regions in this fixture.
	// Use its ID to check the result independently of the description parser.
	requests := map[string]classification{
		"4856-B847-F1EB": {Workload: "service", Resource: "cpu", BillingModel: "request_based", State: "active", RegionTier: "tier_1"},
		"085C-A237-027A": {Workload: "service", Resource: "cpu", BillingModel: "request_based", State: "active", RegionTier: "tier_2"},
		"7EBB-8579-2C98": {Workload: "service", Resource: "cpu", BillingModel: "request_based", State: "idle", RegionTier: "tier_1"},
		"4350-71E4-3051": {Workload: "service", Resource: "cpu", BillingModel: "request_based", State: "idle", RegionTier: "tier_2"},
		"02A2-9231-36A6": {Workload: "service", Resource: "memory", BillingModel: "request_based", State: "active", RegionTier: "tier_1"},
		"600C-3782-6708": {Workload: "service", Resource: "memory", BillingModel: "request_based", State: "active", RegionTier: "tier_2"},
		"740D-08F2-7A11": {Workload: "service", Resource: "memory", BillingModel: "request_based", State: "idle", RegionTier: "tier_1"},
		"5AF1-E483-6197": {Workload: "service", Resource: "memory", BillingModel: "request_based", State: "idle", RegionTier: "tier_2"},
	}

	seen := make(map[string]bool)
	var cpu, memory, requestBased int
	for _, item := range response.SKUs {
		if !strings.HasPrefix(item.Description, "Services ") {
			continue
		}
		if item.SKUID == "" || seen[item.SKUID] {
			t.Fatalf("empty or duplicate service SKU ID %q", item.SKUID)
		}
		seen[item.SKUID] = true

		want, ok := requests[item.SKUID]
		if ok {
			requestBased++
		} else {
			// Instance-based SKUs have one region and identify the resource by unit.
			if len(item.ServiceRegions) != 1 || len(item.PricingInfo) != 1 {
				t.Fatalf("unexpected regional service SKU %s: %s", item.SKUID, item.Description)
			}
			want = classification{Workload: "service", BillingModel: "instance_based"}
			switch unit := item.PricingInfo[0].PricingExpression.UsageUnit; unit {
			case "s":
				want.Resource = "cpu"
				cpu++
			case "GiBy.s":
				want.Resource = "memory"
				memory++
			default:
				t.Fatalf("unexpected usage unit %q for %s", unit, item.SKUID)
			}
		}

		t.Run(item.SKUID, func(t *testing.T) {
			got, err := classifySKU(item)
			if err != nil {
				t.Fatalf("%s: %v", item.Description, err)
			}
			if got != want {
				t.Errorf("%s\n got: %+v\nwant: %+v", item.Description, got, want)
			}
		})
	}

	if cpu != 46 || memory != 46 || requestBased != 8 {
		t.Errorf("fixture: got %d CPU, %d memory, %d request-based SKUs, want 46, 46, 8", cpu, memory, requestBased)
	}
}

func TestClassifyJobSKUs(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("testdata", "source.json"))
	if err != nil {
		t.Fatalf("read fixture: %v", err)
	}
	var response apiResponse
	if err := json.Unmarshal(data, &response); err != nil {
		t.Fatalf("decode fixture: %v", err)
	}

	wantByName := map[string]classification{
		"Jobs CPU":            {Workload: "job", Resource: "cpu", BillingModel: "instance_based"},
		"Jobs Memory":         {Workload: "job", Resource: "memory", BillingModel: "instance_based"},
		"Delayed Jobs CPU":    {Workload: "delayed_job", Resource: "cpu", BillingModel: "instance_based"},
		"Delayed Jobs Memory": {Workload: "delayed_job", Resource: "memory", BillingModel: "instance_based"},
	}
	seen := make(map[string]bool)
	regions := make(map[string]map[string]bool)
	for _, item := range response.SKUs {
		name, region, _ := strings.Cut(item.Description, " in ")
		want, ok := wantByName[name]
		if !ok {
			continue
		}
		if item.SKUID == "" || seen[item.SKUID] {
			t.Fatalf("empty or duplicate job SKU ID %q", item.SKUID)
		}
		seen[item.SKUID] = true
		if region == "" || len(item.ServiceRegions) != 1 || item.ServiceRegions[0] != region {
			t.Fatalf("unexpected regions for %s: %v", item.Description, item.ServiceRegions)
		}
		if regions[name] == nil {
			regions[name] = make(map[string]bool)
		}
		regions[name][region] = true

		t.Run(item.SKUID, func(t *testing.T) {
			got, err := classifySKU(item)
			if err != nil {
				t.Fatalf("%s: %v", item.Description, err)
			}
			if got != want {
				t.Errorf("%s\n got: %+v\nwant: %+v", item.Description, got, want)
			}
		})
	}

	if len(seen) != 184 {
		t.Errorf("fixture: got %d job SKUs, want 184", len(seen))
	}
	for name := range wantByName {
		if got := len(regions[name]); got != 46 {
			t.Errorf("fixture: %s covers %d regions, want 46", name, got)
		}
	}
}

func TestClassifyInstanceSKUs(t *testing.T) {
	checkRegionalComputeSKUs(t, "Instances", "instance", 46, classifyInstance)
}

func TestClassifyWorkerPoolSKUs(t *testing.T) {
	checkRegionalComputeSKUs(t, "Worker Pools", "worker_pool", 45, classifyWorkerPool)
}

func checkRegionalComputeSKUs(t *testing.T, prefix, workload string, wantRegions int, classify func(string) (classification, error)) {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", "source.json"))
	if err != nil {
		t.Fatalf("read fixture: %v", err)
	}
	var response apiResponse
	if err := json.Unmarshal(data, &response); err != nil {
		t.Fatalf("decode fixture: %v", err)
	}

	seen := make(map[string]bool)
	regions := map[string]map[string]bool{"cpu": {}, "memory": {}}
	for _, item := range response.SKUs {
		if !strings.HasPrefix(item.Description, prefix+" ") {
			continue
		}
		if item.SKUID == "" || seen[item.SKUID] {
			t.Fatalf("empty or duplicate SKU ID %q", item.SKUID)
		}
		seen[item.SKUID] = true
		if len(item.ServiceRegions) != 1 || item.ServiceRegions[0] == "" || len(item.PricingInfo) != 1 {
			t.Fatalf("unexpected regional SKU: %s", item.SKUID)
		}

		// Check the description parser against the independent billing unit.
		want := classification{Workload: workload, BillingModel: "instance_based"}
		switch unit := item.PricingInfo[0].PricingExpression.UsageUnit; unit {
		case "s":
			want.Resource = "cpu"
		case "GiBy.s":
			want.Resource = "memory"
		default:
			t.Fatalf("unexpected unit %q for %s", unit, item.SKUID)
		}
		regions[want.Resource][item.ServiceRegions[0]] = true

		t.Run("direct/"+item.SKUID, func(t *testing.T) {
			got, err := classify(item.Description)
			if err != nil || got != want {
				t.Errorf("%s: got %+v, err %v, want %+v", item.Description, got, err, want)
			}
		})
		t.Run("viaSKU/"+item.SKUID, func(t *testing.T) {
			got, err := classifySKU(item)
			if err != nil || got != want {
				t.Errorf("%s: got %+v, err %v, want %+v", item.Description, got, err, want)
			}
		})
	}

	if len(seen) != 2*wantRegions {
		t.Errorf("fixture: got %d %s SKUs, want %d", len(seen), prefix, 2*wantRegions)
	}
	for resource, covered := range regions {
		if len(covered) != wantRegions {
			t.Errorf("fixture: %s %s covers %d regions, want %d", prefix, resource, len(covered), wantRegions)
		}
	}
}

func loadCatalogSKUs(t *testing.T) []sku {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", "source.json"))
	if err != nil {
		t.Fatalf("read fixture: %v", err)
	}
	var response apiResponse
	if err := json.Unmarshal(data, &response); err != nil {
		t.Fatalf("decode fixture: %v", err)
	}
	return response.SKUs
}

func TestClassifyCloudRunCatalog(t *testing.T) {
	items := loadCatalogSKUs(t)

	// Counts belong to this particular capture, not to the live catalog.
	wantCounts := map[string]int{
		"cpu": 233, "memory": 233, "requests": 1, "storage": 43,
		"network": 26, "gpu": 20, "commitment": 182,
	}
	counts := make(map[string]int)
	seen := make(map[string]bool)
	for _, item := range items {
		if item.SKUID == "" || seen[item.SKUID] {
			t.Fatalf("empty or duplicate SKU ID %q", item.SKUID)
		}
		seen[item.SKUID] = true
		got, err := classifySKU(item)
		if err != nil {
			t.Errorf("%s: %v", item.Description, err)
			continue
		}
		counts[got.Resource]++
	}
	if len(seen) != 738 {
		t.Errorf("got %d distinct SKUs, want 738", len(seen))
	}
	for resource, want := range wantCounts {
		if counts[resource] != want {
			t.Errorf("%s: got %d SKUs, want %d", resource, counts[resource], want)
		}
	}
}

func TestClassifyAdditionalSKUs(t *testing.T) {
	items := loadCatalogSKUs(t)

	// Replace only the regional suffix or infix with a placeholder in the test data.
	cases := map[string]struct {
		count int
		want  classification
	}{
		"Requests": {
			1, classification{Workload: "service", Resource: "requests", BillingModel: "request_based"},
		},
		"Ephemeral Storage in REGION": {
			43, classification{Resource: "storage", StorageType: "ephemeral"},
		},
		"NVIDIA L4 GPU with zonal redundancy in REGION": {
			6, classification{Resource: "gpu", BillingModel: "instance_based", GPUModel: "nvidia_l4", Redundancy: "zonal"},
		},
		"NVIDIA L4 GPU with no zonal redundancy in REGION": {
			6, classification{Resource: "gpu", BillingModel: "instance_based", GPUModel: "nvidia_l4", Redundancy: "non_zonal"},
		},
		"NVIDIA RTX Pro 6000 GPU with zonal redundancy in REGION": {
			4, classification{Resource: "gpu", BillingModel: "instance_based", GPUModel: "nvidia_rtx_pro_6000", Redundancy: "zonal"},
		},
		"NVIDIA RTX Pro 6000 GPU with no zonal redundancy in REGION": {
			4, classification{Resource: "gpu", BillingModel: "instance_based", GPUModel: "nvidia_rtx_pro_6000", Redundancy: "non_zonal"},
		},
		"Cloud Run Committed Use Discounts - REGION - 1 Year": {
			46, classification{Resource: "commitment", CommitmentType: "committed_use_discount", CommitmentTerm: "1_year"},
		},
		"Cloud Run Committed Use Discounts - REGION - 3 Year": {
			46, classification{Resource: "commitment", CommitmentType: "committed_use_discount", CommitmentTerm: "3_years"},
		},
		"Commitment - dollar based v1: Cloud Run REGION for 1 year": {
			45, classification{Resource: "commitment", CommitmentType: "dollar_based_v1", CommitmentTerm: "1_year"},
		},
		"Commitment - dollar based v1: Cloud Run REGION for 3 years": {
			45, classification{Resource: "commitment", CommitmentType: "dollar_based_v1", CommitmentTerm: "3_years"},
		},
	}
	counts := make(map[string]int)
	for _, item := range items {
		name := item.Description
		if len(item.ServiceRegions) == 1 {
			name = strings.Replace(name, item.ServiceRegions[0], "REGION", 1)
		}
		tc, ok := cases[name]
		if !ok {
			continue
		}
		counts[name]++
		t.Run(item.SKUID, func(t *testing.T) {
			got, err := classifySKU(item)
			if err != nil || got != tc.want {
				t.Errorf("%s: got %+v, err %v, want %+v", item.Description, got, err, tc.want)
			}
		})
	}
	for name, tc := range cases {
		if counts[name] != tc.count {
			t.Errorf("%s: got %d SKUs, want %d", name, counts[name], tc.count)
		}
	}
}

func TestClassifyNetworkSKUs(t *testing.T) {
	// Two SKUs can have the same route but a different kind of transfer.
	want := map[string]struct{ kind, route string }{
		"00FE-0278-6D63": {"inter_region", "Intercontinental to/from MiddleEast (Excl Oceania)"},
		"0C22-3157-F0C9": {"internet", "Europe to Europe"},
		"0CCB-7057-48DE": {"google_api", ""},
		"12C5-F119-5204": {"inter_region", "AsiaPacific to AsiaPacific"},
		"1EA7-1C33-8290": {"carrier_peering", "Europe Based"},
		"3C96-B34E-58BC": {"internet", "South America to South America"},
		"4E0A-CD0E-191D": {"inter_region", "Intercontinental to/from Oceania"},
		"7349-BBC4-99AF": {"inter_region", "MiddleEast to MiddleEast"},
		"8316-5A0F-2AE7": {"inter_region", "Intercontinental to/from Africa (Excl Oceania)"},
		"8FA3-68EC-A5A2": {"carrier_peering", "Asia Pacific Based"},
		"9575-C2F3-9A2A": {"internet", "Intercontinental from/to Africa (Excl Oceania)"},
		"9841-EABE-71F3": {"load_balancing", ""},
		"9B46-8DDB-2AC8": {"inter_region", "Intercontinental (Excl Oceania)"},
		"9E93-0D03-D5F8": {"internet", "Africa to Africa"},
		"9EA6-AE6D-E34E": {"internet", "AsiaPacific to AsiaPacific"},
		"C844-70B6-FA87": {"inter_region", "Europe to Europe"},
		"D07D-BCC8-6DC0": {"internet", "Intercontinental from/to MiddleEast (Excl Oceania)"},
		"D63C-EDCA-4726": {"carrier_peering", "North America Based"},
		"DBAA-7594-B9FA": {"internet", "Intercontinental (Excl Oceania, Africa and China)"},
		"DDFD-AE42-E219": {"internet", "North America to North America"},
		"DF75-E5D2-F9DB": {"internet", "Intercontinental from/to Oceania"},
		"E14F-53F1-D9A8": {"internet", "Intercontinental to China"},
		"E262-332F-1474": {"inter_region", "North America to North America"},
		"E502-9382-97C5": {"internet", "MiddleEast to MiddleEast"},
		"EE0C-4E53-DD01": {"internet", "Oceania to Oceania"},
		"EF10-B23A-2545": {"intra_region", ""},
	}
	for _, item := range loadCatalogSKUs(t) {
		if item.Category.ResourceFamily != "Network" {
			continue
		}
		tc, ok := want[item.SKUID]
		if !ok {
			t.Errorf("unexpected network SKU %s", item.SKUID)
			continue
		}
		delete(want, item.SKUID)
		t.Run(item.SKUID, func(t *testing.T) {
			expected := classification{Resource: "network", NetworkType: tc.kind, NetworkRoute: tc.route}
			got, err := classifySKU(item)
			if err != nil || got != expected {
				t.Errorf("%s: got %+v, err %v, want %+v", item.Description, got, err, expected)
			}
		})
	}
	for id := range want {
		t.Errorf("missing network SKU %s", id)
	}
}

func TestClassifyUnknownSKU(t *testing.T) {
	tests := []struct{ family, group, desc string }{
		{"ApplicationServices", "Compute", "NVIDIA X1 GPU with zonal redundancy in us-central1"},
		{"ApplicationServices", "Compute", "NVIDIA L4 GPU with unknown redundancy in us-central1"},
		{"ApplicationServices", "Compute", "Cloud Run Committed Use Discounts - us-central1 - 5 Year"},
		{"ApplicationServices", "Compute", "Commitment - dollar based v1: Cloud Run us-central1 for 11 years"},
		{"ApplicationServices", "Compute", "Services CPU Tier 3 (Request-based billing)"},
		{"ApplicationServices", "Compute", "Jobs Unknown in us-central1"},
		{"ApplicationServices", "EphemeralDisk", "Unknown disk in us-central1"},
		{"Network", "Unknown", "Unknown transfer"},
		{"Network", "InterregionEgress", "Missing route"},
		{"Unknown", "Compute", "Requests"},
	}
	for _, tt := range tests {
		t.Run(tt.desc, func(t *testing.T) {
			item := sku{SKUID: "test-id", Description: tt.desc,
				Category: category{ResourceFamily: tt.family, ResourceGroup: tt.group}}
			got, err := classifySKU(item)
			if err == nil || !strings.Contains(err.Error(), item.SKUID) || got != (classification{}) {
				t.Errorf("want empty result and error with SKU ID, got %+v, %v", got, err)
			}
		})
	}
}
