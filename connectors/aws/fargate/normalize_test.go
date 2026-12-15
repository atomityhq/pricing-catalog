package fargate

import (
	"context"
	"strings"
	"testing"
)

func TestNormalizeDecimal(t *testing.T) {
	valid := []struct {
		in   string
		want string
	}{
		{"0", "0"},
		{"0.00", "0.00"},
		{"0.0404800000", "0.0404800000"},
		{".5", "0.5"},
		{"00.5", "0.5"},
		{"1.", "1"},
		{"7.83E-4", "0.000783"},
		{"8.0398E-4", "0.00080398"},
		{"1e-5", "0.00001"},
		{"1.5E+2", "150"},
		{"1.20E+1", "12.0"},
		{"0.0012E+2", "0.12"},
		{"0.0012E+4", "12"},
		{"0E-5", "0"},
		{"1.20E+0", "1.20"},
	}

	for _, tc := range valid {
		got, err := normalizeDecimal(tc.in)
		if err != nil {
			t.Errorf("normalizeDecimal(%q) unexpected error: %v", tc.in, err)
			continue
		}
		if got != tc.want {
			t.Errorf("normalizeDecimal(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}

	invalid := []string{
		"",
		"   ",
		"-0.01",
		"+0.01",
		".",
		"1.2.3",
		"NaN",
		"1e",
		"1e9999999",
		"1.2abc",
	}

	for _, raw := range invalid {
		if got, err := normalizeDecimal(raw); err == nil {
			t.Errorf("normalizeDecimal(%q) = %q, want error", raw, got)
		}
	}
}

func TestTieredAndMultiCurrencyOffer(t *testing.T) {
	offer := `{
		"offerCode": "AmazonECS",
		"products": {
			"TIEREDSKU": {
				"sku": "TIEREDSKU",
				"productFamily": "Compute",
				"attributes": {
					"servicecode": "AmazonECS",
					"regionCode": "eu-central-1",
					"usagetype": "EUC1-Fargate-vCPU-Hours:perCPU",
					"cputype": "perCPU"
				}
			}
		},
		"terms": {
			"OnDemand": {
				"TIEREDSKU": {
					"TIEREDSKU.TERM1": {
						"offerTermCode": "TERM1",
						"sku": "TIEREDSKU",
						"effectiveDate": "2026-11-01T00:00:00Z",
						"priceDimensions": {
							"TIEREDSKU.TERM1.R1": {
								"rateCode": "TIEREDSKU.TERM1.R1",
								"description": "First 100 vCPU hours",
								"beginRange": "0",
								"endRange": "100",
								"unit": "hours",
								"pricePerUnit": {
									"USD": "0.04656",
									"EUR": "0.04300"
								}
							},
							"TIEREDSKU.TERM1.R2": {
								"rateCode": "TIEREDSKU.TERM1.R2",
								"description": "Over 100 vCPU hours",
								"beginRange": "100",
								"endRange": "Inf",
								"unit": "hours",
								"pricePerUnit": {
									"USD": "0.04000"
								}
							}
						}
					}
				}
			}
		}
	}`

	records, err := New(strings.NewReader(offer)).Fetch(context.Background())
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}

	if len(records) != 3 {
		t.Fatalf("got %d records, want 3 (2 tiers + 2 currencies on tier 1)", len(records))
	}

	var sawUSD1, sawEUR1, sawUSD2 bool
	for _, r := range records {
		if r.Tier == nil {
			t.Fatalf("expected non-nil Tier for %+v", r)
		}
		if r.Tier.StartQuantity == "0" && r.Tier.EndQuantity == "100" && r.Price.Currency == "USD" {
			sawUSD1 = true
		}
		if r.Tier.StartQuantity == "0" && r.Tier.EndQuantity == "100" && r.Price.Currency == "EUR" {
			sawEUR1 = true
		}
		if r.Tier.StartQuantity == "100" && r.Tier.EndQuantity == "" && r.Price.Currency == "USD" {
			sawUSD2 = true
		}
	}

	if !sawUSD1 || !sawEUR1 || !sawUSD2 {
		t.Errorf("missing expected tiered/currency records: usd1=%v eur1=%v usd2=%v", sawUSD1, sawEUR1, sawUSD2)
	}
}

func TestDecodeAndNormalizationErrors(t *testing.T) {
	cases := []struct {
		name  string
		input string
	}{
		{name: "malformed JSON", input: `{not json`},
		{name: "empty object", input: `{}`},
		{name: "missing products", input: `{"offerCode": "AmazonECS"}`},
		{name: "terms before products", input: `{"terms": {}, "products": {}}`},
		{name: "mismatched term sku", input: `{"products": {"S1": {"sku":"S1","productFamily":"Compute","attributes":{"servicecode":"AmazonECS","regionCode":"us-east-1","usagetype":"USE1-Fargate-GB-Hours"}}}, "terms":{"OnDemand":{"S1":{"S1.T1":{"offerTermCode":"T1","sku":"OTHER","priceDimensions":{"R1":{"rateCode":"R1","unit":"hours","pricePerUnit":{"USD":"0.01"}}}}}}}}`},
		{name: "invalid effectiveDate", input: `{"products": {"S1": {"sku":"S1","productFamily":"Compute","attributes":{"servicecode":"AmazonECS","regionCode":"us-east-1","usagetype":"USE1-Fargate-GB-Hours"}}}, "terms":{"OnDemand":{"S1":{"S1.T1":{"offerTermCode":"T1","sku":"S1","effectiveDate":"not-a-date","priceDimensions":{"R1":{"rateCode":"R1","unit":"hours","pricePerUnit":{"USD":"0.01"}}}}}}}}`},
		{name: "missing rateCode", input: `{"products": {"S1": {"sku":"S1","productFamily":"Compute","attributes":{"servicecode":"AmazonECS","regionCode":"us-east-1","usagetype":"USE1-Fargate-GB-Hours"}}}, "terms":{"OnDemand":{"S1":{"S1.T1":{"offerTermCode":"T1","sku":"S1","priceDimensions":{"R1":{"unit":"hours","pricePerUnit":{"USD":"0.01"}}}}}}}}`},
		{name: "invalid price amount", input: `{"products": {"S1": {"sku":"S1","productFamily":"Compute","attributes":{"servicecode":"AmazonECS","regionCode":"us-east-1","usagetype":"USE1-Fargate-GB-Hours"}}}, "terms":{"OnDemand":{"S1":{"S1.T1":{"offerTermCode":"T1","sku":"S1","priceDimensions":{"R1":{"rateCode":"R1","unit":"hours","pricePerUnit":{"USD":"-1.0"}}}}}}}}`},
		{name: "empty spot prices", input: `{"metadata":{},"prices":[]}`},
		{name: "spot missing region", input: `{"metadata":{},"prices":[{"id":"id1","unit":"vCPU-Hours","price":{"USD":"0.01"},"attributes":{}}]}`},
		{name: "spot unsupported unit", input: `{"metadata":{},"prices":[{"id":"id1","unit":"GPU-Hours","price":{"USD":"0.01"},"attributes":{"aws:region":"us-east-1"}}]}`},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := New(strings.NewReader(tc.input)).Fetch(context.Background()); err == nil {
				t.Errorf("%s: expected error, got nil", tc.name)
			}
		})
	}
}
