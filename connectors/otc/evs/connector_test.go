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
		if record.Attributes["source_revision"] != "2026-10-09" {
			t.Errorf("source revision was not retained: %#v", record.Attributes)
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
				record.Tier != nil && record.Tier.StartQuantity == "3001"
		case "evs-gp-ssd-v2-mbps":
			throughput = record.BillingUnit == "mibps-month" &&
				record.Dimensions["included_throughput_mibps"] == "125" &&
				record.Tier != nil && record.Tier.StartQuantity == "126"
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

func TestFetchRejectsTrailingJSON(t *testing.T) {
	data := append(fixture(t), []byte("\n{}")...)
	_, err := New(bytes.NewReader(data)).Fetch(context.Background())
	if err == nil || !strings.Contains(err.Error(), "multiple JSON values") {
		t.Fatalf("expected multiple JSON values error, got %v", err)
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

func TestPublishedRegionalPrices(t *testing.T) {
	records, err := New(bytes.NewReader(fixture(t))).Fetch(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{
		"eu-de|evs-common-io":       "0.050600",
		"eu-de|evs-high-io":         "0.066000",
		"eu-nl|evs-high-io":         "0.059400",
		"eu-de|evs-gp-ssd":          "0.104000",
		"eu-nl|evs-gp-ssd":          "0.093600",
		"eu-de|evs-gp-ssd-v2-space": "0.082000",
		"eu-nl|evs-gp-ssd-v2-space": "0.073800",
		"eu-de|evs-gp-ssd-v2-iops":  "0.005000",
		"eu-nl|evs-gp-ssd-v2-iops":  "0.004500",
		"eu-de|evs-gp-ssd-v2-mbps":  "0.040000",
		"eu-nl|evs-gp-ssd-v2-mbps":  "0.036000",
		"eu-de|evs-ultra-high-io":   "0.110000",
		"eu-nl|evs-ultra-high-io":   "0.099000",
		"eu-de|evs-extreme-ssd":     "0.308000",
		"eu-nl|evs-extreme-ssd":     "0.277200",
	}
	for _, record := range records {
		key := record.Region + "|" + record.SKU
		if got, ok := want[key]; !ok || got != record.Price.Amount {
			t.Errorf("unexpected or duplicate price %s=%s", key, record.Price.Amount)
		}
		delete(want, key)
	}
	if len(want) != 0 {
		t.Errorf("missing expected regional prices: %#v", want)
	}
}

func TestUnavailableRegionPriceIsOmittedNotZero(t *testing.T) {
	records, err := New(bytes.NewReader(fixture(t))).Fetch(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, record := range records {
		if record.Region == "eu-nl" && record.SKU == "evs-common-io" {
			t.Fatal("EU-NL Common I/O is n.a. in the source and must not become a price record")
		}
	}
}
