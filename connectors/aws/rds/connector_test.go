package rds

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"pricing-catalog/pkg/catalog"
	"pricing-catalog/pkg/connector"
	"pricing-catalog/pkg/connector/testkit"
)

const fixtureVersion = "20261214210433"

func fixture(t *testing.T, region string) []byte {
	t.Helper()
	data, err := os.ReadFile("testdata/" + region + ".json")
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestOfferMapping(t *testing.T) {
	data := fixture(t, "us-east-1")
	records := testkit.AssertConnectorContract(t, func() connector.Connector {
		return New(WithReader(bytes.NewReader(data)))
	})
	if len(records) != 20 {
		t.Fatalf("got %d regional rates, want 20", len(records))
	}

	tests := []struct {
		sku, model, amount, unit, field, value string
	}{
		{"D2WAMKE3KNN367FD", "on_demand", "12.0000000000", "Hrs", "deployment_option", "Multi-AZ"},
		{"N9BQ545U6WMFTX72", "on_demand", "6.0000000000", "Hrs", "deployment_option", "Single-AZ"},
		{"TYAUEGUCCZJVV7J5", "on_demand", "0.2300000000", "GB-Mo", "volume_name", "gp3"},
		{"HZNNAFUGB668T2AB", "on_demand", "0.1000000000", "IOPS-Mo", "volume_name", "io1"},
		{"KG668U3YXJQ6YH9Y", "on_demand", "0.1600000000", "ACU-Hr", "product_family", "ServerlessV2"},
		{"RMEDM9YAEZ5RRW4J", "on_demand", "0.2000000000", "vCPU-hour", "extended_support_pricing_year", "Year 3"},
		{"28EM8T4K9KUZ2KK8", "on_demand", "7.4560000000", "Hrs", "license_model", "Bring your own license"},
		{"22A8WK2BGZJKWNY6", "on_demand", "1.0000000000", "Hrs", "license_model", "License included"},
	}
	for _, want := range tests {
		r := findRate(t, records, want.sku, want.model, want.amount)
		if r.BillingUnit != want.unit || r.Dimensions[want.field] != want.value {
			t.Errorf("SKU %s: unit=%q, %s=%q", want.sku, r.BillingUnit, want.field, r.Dimensions[want.field])
		}
		if r.Region != "us-east-1" || r.ProviderSKUID != want.sku || r.Price.Currency != "USD" ||
			r.Source.URL != pricingOrigin+regionalPath(fixtureVersion, "us-east-1") {
			t.Errorf("SKU %s: unexpected provenance or identifiers: %+v", want.sku, r)
		}
	}

	upfront := findRate(t, records, "D2WAMKE3KNN367FD", "reserved", "34164")
	hourly := findRate(t, records, "D2WAMKE3KNN367FD", "reserved", "3.9000000000")
	if upfront.PricingDimension != "upfront_fee" || upfront.BillingUnit != "Quantity" || upfront.Tier != nil ||
		hourly.BillingUnit != "Hrs" || upfront.Dimensions["offer_term_code"] != "HU7G6KETJZ" ||
		upfront.Dimensions["offer_term_code"] != hourly.Dimensions["offer_term_code"] ||
		upfront.Dimensions["term.LeaseContractLength"] != "1yr" ||
		upfront.Dimensions["term.PurchaseOption"] != "Partial Upfront" ||
		upfront.Dimensions["rate_code"] == hourly.Dimensions["rate_code"] {
		t.Fatalf("partial-upfront components lost their distinctions: %+v / %+v", upfront, hourly)
	}
	if got := upfront.EffectiveFrom.Format("2006-01-02T15:04:05Z07:00"); got != "2026-12-14T21:06:03Z" {
		t.Errorf("reservation effective date = %s", got)
	}

	low := findRate(t, records, "T7A8KW368UAWRBRS", "on_demand", "0.0000003500")
	high := findRate(t, records, "T7A8KW368UAWRBRS", "on_demand", "0.0000002000")
	if low.Tier == nil || *low.Tier != (catalog.Tier{StartQuantity: "0", EndQuantity: "1000000000"}) ||
		high.Tier == nil || *high.Tier != (catalog.Tier{StartQuantity: "1000000000"}) {
		t.Errorf("Data API tiers = %+v and %+v", low.Tier, high.Tier)
	}
	for _, r := range records {
		if r.SKU == "KHU4T9422573SNX2" {
			t.Error("global allowance was assigned to a region")
		}
	}
}

func findRate(t *testing.T, records []catalog.PricingRecord, sku, model, amount string) catalog.PricingRecord {
	t.Helper()
	for _, r := range records {
		if r.SKU == sku && r.PurchaseModel == model && r.Price.Amount == amount {
			return r
		}
	}
	t.Fatalf("missing %s %s rate %s", sku, model, amount)
	return catalog.PricingRecord{}
}

func TestFetchRegionalOffers(t *testing.T) {
	eu := fixture(t, "eu-west-1")
	us := fixture(t, "us-east-1")
	for _, tc := range []struct {
		name, usVersion, wantError string
		status                     int
		body                       []byte
	}{
		{name: "both regions", usVersion: fixtureVersion, status: http.StatusOK, body: us},
		{name: "second region unavailable", usVersion: fixtureVersion, status: http.StatusServiceUnavailable, wantError: "region us-east-1: unexpected HTTP status 503"},
		{name: "second offer has wrong version", usVersion: fixtureVersion, status: http.StatusOK, body: bytes.ReplaceAll(us, []byte(fixtureVersion), []byte("20261215000000")), wantError: "does not match index version"},
		{name: "mixed index versions", usVersion: "20261215000000", wantError: "points to offer version"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			serve := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch r.URL.Path {
				case "/index":
					fmt.Fprintf(w, `{"formatVersion":"v1.0","regions":{"us-east-1":{"regionCode":"us-east-1","currentVersionUrl":%q},"eu-west-1":{"regionCode":"eu-west-1","currentVersionUrl":%q}}}`, regionalPath(tc.usVersion, "us-east-1"), regionalPath(fixtureVersion, "eu-west-1"))
				case regionalPath(fixtureVersion, "eu-west-1"):
					if tc.status == 0 {
						t.Error("offer requested despite inconsistent index")
					}
					w.Write(eu)
				case regionalPath(fixtureVersion, "us-east-1"):
					w.WriteHeader(tc.status)
					w.Write(tc.body)
				default:
					t.Errorf("unexpected request for %s", r.URL.Path)
					w.WriteHeader(http.StatusNotFound)
				}
			}))
			defer serve.Close()

			c := New(WithRegionIndexURL(serve.URL+"/index"), WithHTTPClient(serve.Client()))
			records, err := c.Fetch(context.Background())
			if tc.wantError != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantError) || records != nil {
					t.Fatalf("Fetch returned %d records, %v; want no records and %q", len(records), err, tc.wantError)
				}
				return
			}
			if err != nil || len(records) != 26 {
				t.Fatalf("Fetch returned %d records, %v; want 26 records", len(records), err)
			}
			europe := findRate(t, records, "XYQD28ZW9F55XZT8", "on_demand", "6.7200000000")
			if europe.Region != "eu-west-1" || europe.Source.URL != pricingOrigin+regionalPath(fixtureVersion, "eu-west-1") {
				t.Errorf("unexpected Europe record: %+v", europe)
			}
		})
	}
}

func TestFetchRejectsInvalidOffer(t *testing.T) {
	data := fixture(t, "us-east-1")
	for _, tc := range []struct {
		name, from, to, want string
	}{
		{"wrong service", `"offerCode": "AmazonRDS"`, `"offerCode": "AmazonEC2"`, "invalid RDS offer header"},
		{"invalid price", `"USD": "12.0000000000"`, `"USD": "-12.0000000000"`, "price.amount"},
		{"missing regional code", `"regionCode": "us-east-1"`, `"regionCode": ""`, "unexpected region"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			bad := bytes.Replace(data, []byte(tc.from), []byte(tc.to), 1)
			if bytes.Equal(bad, data) {
				t.Fatal("fixture no longer matches test edit")
			}
			records, err := New(WithReader(bytes.NewReader(bad))).Fetch(context.Background())
			if err == nil || !strings.Contains(err.Error(), tc.want) || records != nil {
				t.Fatalf("Fetch returned %d records, %v; want no records and %q", len(records), err, tc.want)
			}
		})
	}
}

func TestFetchCanceled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	records, err := New().Fetch(ctx)
	if !errors.Is(err, context.Canceled) || records != nil {
		t.Fatalf("Fetch returned %d records, %v; want context.Canceled", len(records), err)
	}
}
