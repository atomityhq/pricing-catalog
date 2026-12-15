package efs

import (
	"os"
	"testing"

	"pricing-catalog/pkg/catalog"
)

func TestParseOffer(t *testing.T) {
	const sourceURL = "https://pricing.us-east-1.amazonaws.com/offers/v1.0/aws/AmazonEFS/20261125150151/index.json"
	data, err := os.ReadFile("testdata/us-east-1.json")
	if err != nil {
		t.Fatal(err)
	}
	records, err := parseOffer(data)
	if err != nil {
		t.Fatal(err)
	}
	if err := catalog.ValidateRecords(records); err != nil {
		t.Fatal(err)
	}

	want := map[string]struct {
		storageClass, operation, usage, unit, amount string
	}{
		"YFV3RHAD3CDDP3VE": {"General Purpose", "", "USE1-TimedStorage-ByteHrs", "GB-Mo", "0.3000000000"},
		"7F9VB2J3A3KYG3NW": {"Infrequent Access", "Read", "USE1-IADataAccess-Bytes", "GB", "0.0100000000"},
		"2FM7X8KGJEVSVJNJ": {"Infrequent Access", "Write", "USE1-IADataAccess-Bytes", "GB", "0.0100000000"},
	}
	if len(records) != len(want) {
		t.Fatalf("got %d records, want %d", len(records), len(want))
	}
	for _, record := range records {
		w, ok := want[record.SKU]
		if !ok {
			t.Fatalf("unexpected or repeated SKU %q", record.SKU)
		}
		delete(want, record.SKU)
		if record.Provider != "aws" || record.Product != "Amazon Elastic File System" ||
			record.ProviderProductID != "AmazonEFS" || record.ProviderSKUID != record.SKU ||
			record.Region != "us-east-1" || record.PurchaseModel != "on_demand" {
			t.Errorf("unexpected product or terms for %s: %+v", record.SKU, record)
		}
		if record.PricingDimension != w.usage || record.Dimensions["storageClass"] != w.storageClass ||
			record.Dimensions["operation"] != w.operation || record.Dimensions["accessType"] != w.operation ||
			record.BillingUnit != w.unit || record.Price != (catalog.Money{Amount: w.amount, Currency: "USD"}) {
			t.Errorf("unexpected rate for %s: %+v", record.SKU, record)
		}
		if record.Tier == nil || *record.Tier != (catalog.Tier{StartQuantity: "0"}) ||
			record.Source != (catalog.Source{Type: "aws-price-list-json", URL: sourceURL}) ||
			record.Dimensions["rateCode"] != record.SKU+".JRTCKXETXF.6YS6EN2CT7" {
			t.Errorf("unexpected tier or source for %s: %+v", record.SKU, record)
		}
	}
}
