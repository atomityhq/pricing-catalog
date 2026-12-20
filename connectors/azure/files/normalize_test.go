// tests whether Azure pricing data converts correctly into Atomity’s format

package files

import (
	"encoding/json"
	"os"
	"testing"
)

func TestNormalize(t *testing.T) {
	data, err := os.ReadFile("testdata/retail_prices.json")
	if err != nil {
		t.Fatal(err)
	}

	var page PricePage

	if err := json.Unmarshal(data, &page); err != nil {
		t.Fatal(err)
	}

	if len(page.Items) == 0 {
		t.Fatal("expected at least one pricing item")
	}

	record, err := Normalize(page.Items[0])
	if err != nil {
		t.Fatal(err)
	}

	if record.Provider != "azure" {
		t.Errorf("unexpected provider: %s", record.Provider)
	}

	if record.Region != "eastus" {
		t.Errorf("unexpected region: %s", record.Region)
	}

	if record.Price.Amount != "0.0287" {
		t.Errorf("unexpected price: %s", record.Price.Amount)
	}
}
