package fargate

import (
	"os"
	"testing"
)

func TestParseSpotOffer(t *testing.T) {
	data, err := os.ReadFile("testdata/spot.json")
	if err != nil {
		t.Fatal(err)
	}

	records, err := parseSpotOffer(data)
	if err != nil {
		t.Fatal(err)
	}

	if len(records) == 0 {
		t.Fatal("no Spot records found")
	}

	tests := []struct {
		region       string
		architecture string
		dimension    string
		unit         string
		amount       string
	}{
		{"us-east-1", "x86", "vcpu", "vCPU-hour", "0.01288614"},
		{"us-east-1", "x86", "memory", "GB-hour", "0.00141499"},
		{"us-east-1", "arm", "vcpu", "vCPU-hour", "0.01030764"},
		{"us-east-1", "arm", "memory", "GB-hour", "0.00113327"},
		{"ap-south-1", "arm", "memory", "GB-hour", "0.00080957"},
	}

	for _, want := range tests {
		t.Run(want.region+"/"+want.architecture+"/"+want.dimension,
			func(t *testing.T) {

				for _, got := range records {
					if got.Region != want.region ||
						got.Dimensions["architecture"] != want.architecture ||
						got.PricingDimension != want.dimension {
						continue
					}

					if got.Provider != "aws" ||
						got.Product != "Fargate" ||
						got.PurchaseModel != "spot" ||
						got.Dimensions["operating_system"] != "linux" ||
						got.BillingUnit != want.unit ||
						got.Price.Amount != want.amount ||
						got.Price.Currency != "USD" ||
						got.Source.URL != spotSourceURL {

						t.Fatalf("unexpected Spot record: %+v", got)
					}

					return
				}

				t.Fatal("expected Spot record not found")
			})
	}
}

func TestNormalizeSpotDecimal(t *testing.T) {
	tests := []struct {
		input string
		want  string
	}{
		{"8.0957E-4", "0.00080957"},
		{"7.83E-4", "0.000783"},
		{"0.01288614", "0.01288614"},
		{"1.25E2", "125"},
		{"1E-3", "0.001"},
	}

	for _, test := range tests {
		t.Run(test.input, func(t *testing.T) {
			got, err := normalizeSpotDecimal(test.input)

			if err != nil || got != test.want {
				t.Fatalf("got %q, error %v, want %q",
					got, err, test.want)
			}
		})
	}
}

func TestSpotRejectsMalformedJSON(t *testing.T) {
	if _, err := parseSpotOffer([]byte(`{"prices":`)); err == nil {
		t.Fatal("expected malformed JSON error")
	}
}

func TestSpotRejectsEmptyCatalog(t *testing.T) {
	if _, err := parseSpotOffer([]byte(`{"prices":[]}`)); err == nil {
		t.Fatal("expected empty catalog error")
	}
}

func TestSpotRejectsUnsupportedUnit(t *testing.T) {
	data := []byte(`{
		"prices": [{
			"id": "test-id",
			"unit": "Unknown",
			"price": {"USD": "0.01"},
			"attributes": {"aws:region": "us-east-1"}
		}]
	}`)

	if _, err := parseSpotOffer(data); err == nil {
		t.Fatal("expected unsupported unit error")
	}
}
