package files

import (
	"encoding/json"
	"os"
	"testing"
)

func TestAzurePricingModels(t *testing.T) {
	data, err := os.ReadFile("testdata/azure_models.json")
	if err != nil {
		t.Fatal(err)
	}

	var page PricePage
	if err := json.Unmarshal(data, &page); err != nil {
		t.Fatal(err)
	}

	if len(page.Items) != 2 {
		t.Fatalf("expected 2 items, got %d", len(page.Items))
	}

	premium, err := Normalize(page.Items[0])
	if err != nil {
		t.Fatal(err)
	}

	if premium.Dimensions["billing_model"] != "provisioned_v1" {
		t.Error("incorrect Premium billing model")
	}

	v2, err := Normalize(page.Items[1])
	if err != nil {
		t.Fatal(err)
	}

	if v2.Dimensions["billing_model"] != "provisioned_v2" {
		t.Error("incorrect v2 billing model")
	}

	if v2.PricingDimension != "provisioned_throughput" {
		t.Error("incorrect pricing dimension")
	}

	if v2.Price.Amount != "0.000054" {
		t.Errorf("incorrect decimal price: %s", v2.Price.Amount)
	}
}
