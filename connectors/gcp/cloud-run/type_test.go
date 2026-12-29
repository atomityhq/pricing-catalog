package cloudrun

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestDecodeAPIResponse(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("testdata", "source.json"))
	if err != nil {
		t.Fatalf("read fixture: %v", err)
	}
	var response apiResponse
	if err = json.Unmarshal(data, &response); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if len(response.SKUs) != 738 {
		t.Fatalf("wrong SKU number: %d", len(response.SKUs))
	}
	if response.SKUs[0].SKUID != "0011-69F5-3E19" {
		t.Fatalf("wrong sku: %s", response.SKUs[0].SKUID)
	}
	counter := 0
	for _, sku := range response.SKUs {
		for _, info := range sku.PricingInfo {
			if info.AggregationInfo != nil {
				counter++
			}
		}
	}
	if counter != 27 {
		t.Fatalf("expected 27 aggregation entries, got: %d", counter)
	}
}
