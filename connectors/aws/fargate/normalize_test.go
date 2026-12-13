package fargate

import (
	"os"
	"testing"
)

func TestParseOfferRejectsMalformedJSON(t *testing.T) {
	if _, err := parseOffer([]byte(`{"products":`)); err == nil {
		t.Fatal("parseOffer() error = nil, want decode error")
	}
}

func TestFargatePricingDimensions(t *testing.T) {

	data, err := os.ReadFile("testdata/offer.json")

	if err != nil {
		t.Fatal(err)
	}

	records, err := parseOffer(data)

	if err != nil {
		t.Fatal(err)
	}

	tests := []struct {
		name         string
		sku          string
		dimension    string
		unit         string
		os           string
		architecture string
		amount       string
	}{
		{
			"Linux x86 CPU",
			"8CESGAFWKAJ98PME",
			"vcpu", "vCPU-hour",
			"linux", "x86", "0.0404800000",
		},
		{
			"Linux x86 Memory",
			"PBZNQUSEXZUC34C9",
			"memory", "GB-hour",
			"linux", "x86", "0.0044450000",
		},
		{
			"Linux ARM CPU",
			"XSZATS4VYMDC9CYN",
			"vcpu", "vCPU-hour",
			"linux", "arm", "0.0323800000",
		},
		{
			"Linux ARM Memory",
			"UNH9KPQP7W7C66C9",
			"memory", "GB-hour",
			"linux", "arm", "0.0035600000",
		},
		{
			"Windows CPU",
			"RF2BUTAD289DREDC",
			"vcpu", "vCPU-hour",
			"windows", "x86", "0.0465520000",
		},
		{
			"Windows Memory",
			"8QDMJPGQCM368Z6X",
			"memory", "GB-hour",
			"windows", "x86", "0.0051117500",
		},
		{
			"Windows License",
			"9D3ZWXRS2VXMZET6",
			"windows_license", "vCPU-hour",
			"windows", "x86", "0.0460000000",
		},
		{
			"Ephemeral Storage",
			"7KPDPTDSCT4J3Z64",
			"ephemeral_storage", "GB-hour",
			"", "", "0.0001110000",
		},
	}

	for _, want := range tests {

		t.Run(want.name, func(t *testing.T) {

			for _, got := range records {

				if got.SKU != want.sku {
					continue
				}

				if got.Provider != "aws" ||
					got.Product != "Fargate" ||
					got.ProviderSKUID != want.sku ||
					got.Region != "us-east-1" ||
					got.PurchaseModel != "on_demand" ||
					got.PricingDimension != want.dimension ||
					got.BillingUnit != want.unit ||
					got.Dimensions["operating_system"] != want.os ||
					got.Dimensions["architecture"] != want.architecture ||
					got.Price.Amount != want.amount ||
					got.Price.Currency != "USD" {

					t.Fatalf("unexpected pricing record: %+v", got)
				}

				return
			}

			t.Fatalf("missing SKU: %s", want.sku)
		})
	}
}

func TestParseOfferRejectsEmptyCatalog(t *testing.T) {

	data := []byte(`{
		"offerCode": "AmazonECS",
		"products": {},
		"terms": {
			"OnDemand": {}
		}
	}`)

	if _, err := parseOffer(data); err == nil {
		t.Fatal("expected error for empty Fargate catalog")
	}
}

func TestClassifyUnsupportedUsage(t *testing.T) {

	_, _, err := classifyUsage("Fargate-Unknown-Resource")

	if err == nil {
		t.Fatal("expected unsupported usage error")
	}
}
