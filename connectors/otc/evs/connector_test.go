package evs

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"pricing-catalog/pkg/connector"
	"pricing-catalog/pkg/connector/testkit"
)

func fixture(t *testing.T) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", "source.json"))
	if err != nil {
		t.Fatalf("read source fixture: %v", err)
	}
	return data
}

func TestConnectorContract(t *testing.T) {
	newConnector := func() connector.Connector {
		return New(bytes.NewReader(fixture(t)))
	}
	records := testkit.AssertConnectorContract(t, newConnector)
	if len(records) != 15 {
		t.Fatalf("expected 15 EVS price records, got %d", len(records))
	}

	seenRegions := map[string]bool{}
	seenSKUs := map[string]bool{}
	for _, record := range records {
		seenRegions[record.Region] = true
		seenSKUs[record.SKU] = true
		if record.Provider != "otc" || record.PurchaseModel != "on_demand" {
			t.Errorf("unexpected provider or purchase model: %#v", record)
		}
		if record.Source.Type != "provider_price_list" || !strings.Contains(record.Source.URL, "t-cloud-public.com") {
			t.Errorf("source provenance was not retained: %#v", record.Source)
		}
	}
	if !seenRegions["eu-de"] || !seenRegions["eu-nl"] {
		t.Fatalf("expected both EU regions, got %#v", seenRegions)
	}
	for _, sku := range []string{
		"evs-common-io", "evs-high-io", "evs-gp-ssd",
		"evs-gp-ssd-v2-space", "evs-gp-ssd-v2-iops",
		"evs-gp-ssd-v2-mbps", "evs-ultra-high-io", "evs-extreme-ssd",
	} {
		if !seenSKUs[sku] {
			t.Errorf("missing SKU %q", sku)
		}
	}
}

func TestGPSSDv2PreservesIndependentPerformanceMeters(t *testing.T) {
	records, err := New(bytes.NewReader(fixture(t))).Fetch(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	var capacity, iops, throughput bool
	for _, record := range records {
		switch record.SKU {
		case "evs-gp-ssd-v2-space":
			capacity = record.BillingUnit == "gib-month" && record.PricingDimension == "allocated_capacity"
		case "evs-gp-ssd-v2-iops":
			iops = record.BillingUnit == "iops-month" &&
				record.Dimensions["included_iops"] == "3000" &&
				record.Tier != nil && record.Tier.StartQuantity == "3000"
		case "evs-gp-ssd-v2-mbps":
			throughput = record.BillingUnit == "mbps-month" &&
				record.Dimensions["included_throughput_mbps"] == "125" &&
				record.Tier != nil && record.Tier.StartQuantity == "125"
		}
	}
	if !capacity || !iops || !throughput {
		t.Fatalf("GP SSD v2 meters were collapsed: capacity=%v iops=%v throughput=%v", capacity, iops, throughput)
	}
}

func TestFetchRejectsInvalidSource(t *testing.T) {
	tests := []struct {
		name string
		data string
	}{
		{name: "invalid JSON", data: "{"},
		{name: "missing source metadata", data: `{"provider":"otc","prices":[{}]}`},
		{name: "empty prices", data: `{"provider":"otc","source_url":"https://example.com/prices","source_type":"provider_price_list","prices":[]}`},
		{name: "multiple JSON values", data: `{"provider":"otc","source_url":"https://example.com/prices","source_type":"provider_price_list","prices":[{}]} {}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := New(strings.NewReader(tt.data)).Fetch(context.Background())
			if err == nil {
				t.Fatal("expected source error")
			}
		})
	}
}

func TestFetchHonorsCancelledContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := New(bytes.NewReader(fixture(t))).Fetch(ctx)
	if err == nil {
		t.Fatal("expected context cancellation")
	}
}

func TestFetchRejectsNilReader(t *testing.T) {
	_, err := New(nil).Fetch(context.Background())
	if err == nil {
		t.Fatal("expected nil reader error")
	}
}
