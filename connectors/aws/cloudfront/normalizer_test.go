package cloudfront

import (
	"context"
	"encoding/json"
	"math/big"
	"os"
	"reflect"
	"sort"
	"strings"
	"testing"

	"pricing-catalog/pkg/catalog"
)

func loadFixture(t *testing.T) []byte {
	t.Helper()
	data, err := os.ReadFile("testdata/source.json")
	if err != nil {
		t.Fatalf("read fixture: %v", err)
	}
	return data
}

func fixtureRecords(t *testing.T) []catalog.PricingRecord {
	t.Helper()
	records, err := parseOffer(loadFixture(t))
	if err != nil {
		t.Fatalf("parseOffer: %v", err)
	}
	return records
}

// forSKU returns one SKU's records in tier order, so these tests do not depend
// on how catalog.SortRecords orders them.
func forSKU(records []catalog.PricingRecord, sku string) []catalog.PricingRecord {
	var out []catalog.PricingRecord
	for _, r := range records {
		if r.SKU == sku {
			out = append(out, r)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return tierStart(out[i]).Cmp(tierStart(out[j])) < 0 })
	return out
}

func tierStart(r catalog.PricingRecord) *big.Rat {
	if r.Tier == nil {
		return new(big.Rat)
	}
	v, _ := new(big.Rat).SetString(r.Tier.StartQuantity)
	return v
}

func tierString(r catalog.PricingRecord) string {
	if r.Tier == nil {
		return "<none>"
	}
	return r.Tier.StartQuantity + "-" + r.Tier.EndQuantity
}

// Tiered data transfer out keeps every tier as its own record, and the
// open-ended last tier has an empty end.
func TestTieredDataTransferOut(t *testing.T) {
	recs := forSKU(fixtureRecords(t), "GV2WFGX37Q9PDSHF")
	want := []struct{ tier, price string }{
		{"0-10240", "0.0850000000"},
		{"10240-51200", "0.0800000000"},
		{"51200-153600", "0.0600000000"},
		{"153600-512000", "0.0400000000"},
		{"512000-1048576", "0.0300000000"},
		{"1048576-5242880", "0.0250000000"},
		{"5242880-", "0.0200000000"},
	}
	if len(recs) != len(want) {
		t.Fatalf("got %d records, want %d", len(recs), len(want))
	}
	for i, w := range want {
		r := recs[i]
		if tierString(r) != w.tier || r.Price.Amount != w.price {
			t.Errorf("tier %d: got %s @ %s, want %s @ %s", i, tierString(r), r.Price.Amount, w.tier, w.price)
		}
		if r.BillingUnit != "GB" || r.PricingDimension != "data_transfer_out" || r.Region != "united-states" || r.PurchaseModel != "on_demand" {
			t.Errorf("tier %d: unexpected identity fields: %+v", i, r)
		}
		if r.Dimensions["location_type"] != "AWS Edge Location" || r.Dimensions["usage_type"] != "US-DataTransfer-Out-Bytes" {
			t.Errorf("tier %d: unexpected dimensions: %v", i, r.Dimensions)
		}
	}
}

// A SKU with one 0..Inf price is not tiered, so it carries no Tier.
func TestNonTieredPriceHasNoTier(t *testing.T) {
	r := forSKU(fixtureRecords(t), "U8P37H38743VG7RS")
	if len(r) != 1 || r[0].Tier != nil || r[0].Price.Amount != "0.0600000000" {
		t.Fatalf("unexpected records: %+v", r)
	}
	if r[0].Region != "asia-pacific" || r[0].PricingDimension != "data_transfer_to_origin" {
		t.Errorf("unexpected region/dimension: %+v", r[0])
	}
}

// Free allowances are separate zero-price SKUs that say which SKUs they apply to.
func TestFreeAllowancesArePreserved(t *testing.T) {
	all := fixtureRecords(t)

	dt := forSKU(all, "J8CRHQCUHGEX3EFR")
	if len(dt) != 1 {
		t.Fatalf("want 1 free-tier transfer record, got %d", len(dt))
	}
	if dt[0].Price.Amount != "0.0000000000" || tierString(dt[0]) != "0-1024" || dt[0].BillingUnit != "GB" {
		t.Errorf("unexpected free transfer record: %+v", dt[0])
	}
	if dt[0].Region != "global" || dt[0].Attributes["restriction"] != "Limited SKU Usage" {
		t.Errorf("free tier lost region or restriction: %+v", dt[0])
	}
	applies := strings.Split(dt[0].Attributes["applies_to_skus"], ",")
	if len(applies) != 10 || !sort.StringsAreSorted(applies) {
		t.Errorf("applies_to_skus should be 10 sorted SKUs, got %v", applies)
	}
	if !contains(applies, "GV2WFGX37Q9PDSHF") {
		t.Errorf("applies_to_skus should include the US data-transfer SKU")
	}

	req := forSKU(all, "8TR9SADHNBYGFMTW")
	if len(req) != 1 || tierString(req[0]) != "0-10000000" || req[0].BillingUnit != "Requests" {
		t.Fatalf("unexpected free request record: %+v", req)
	}
	if n := len(strings.Split(req[0].Attributes["applies_to_skus"], ",")); n != 40 {
		t.Errorf("want 40 applies_to SKUs, got %d", n)
	}
}

// Edge-location prices get a slug of the geographic group; Origin Shield prices
// use the AWS region code, and for Data Transfer the billed side depends on
// direction.
func TestRegionAndLocationType(t *testing.T) {
	all := fixtureRecords(t)
	cases := []struct{ sku, region, locType, name string }{
		{"NPFD6SEH9MXS8M4J", "united-states", "AWS Edge Location", "United States"},
		{"SVZFZ38G2S8MZT2D", "south-africa", "AWS Edge Location", "South Africa"},
		{"F24VFUTRVY389U5R", "eu-central-1", "AWS Region", "EU (Frankfurt)"},
		{"S89KGB9FHD5TVGSR", "ap-northeast-2", "AWS Region", "Asia Pacific (Seoul)"}, // Origin Shield -> origin: "from" side
		{"84SMKMDG5YWAPT3T", "eu-central-1", "AWS Region", "EU (Frankfurt)"},         // origin -> Origin Shield: "to" side
		{"U3HVZF9WJEM7TE55", "global", "Other", "Any"},
	}
	for _, c := range cases {
		r := forSKU(all, c.sku)
		if len(r) == 0 {
			t.Errorf("%s: no records", c.sku)
			continue
		}
		if r[0].Region != c.region || r[0].Dimensions["location_type"] != c.locType || r[0].Attributes["location_name"] != c.name {
			t.Errorf("%s: got region %q / %q / %q, want %q / %q / %q", c.sku,
				r[0].Region, r[0].Dimensions["location_type"], r[0].Attributes["location_name"], c.region, c.locType, c.name)
		}
	}
}

func TestPricingDimensionLabels(t *testing.T) {
	all := fixtureRecords(t)
	cases := map[string]string{
		"NPFD6SEH9MXS8M4J": "https_get_head_requests",
		"8TR9SADHNBYGFMTW": "http_get_head_requests",
		"SVZFZ38G2S8MZT2D": "https_proxy_requests_field_level_encryption",
		"F24VFUTRVY389U5R": "origin_shield_requests",
		"QAZUUEJG8GARJCET": "function_executions",
		"U3HVZF9WJEM7TE55": "invalidations",
		"S89KGB9FHD5TVGSR": "origin_shield_to_origin_transfer",
		"84SMKMDG5YWAPT3T": "origin_to_origin_shield_transfer",
	}
	for sku, want := range cases {
		r := forSKU(all, sku)
		if len(r) == 0 || r[0].PricingDimension != want {
			t.Errorf("%s: got %v, want %s", sku, r, want)
		}
	}
}

// Request prices are per single request (AWS describes them per 10,000).
func TestRequestPriceIsPerRequest(t *testing.T) {
	r := forSKU(fixtureRecords(t), "NPFD6SEH9MXS8M4J")
	if len(r) != 1 || r[0].Price.Amount != "0.0000010000" || r[0].BillingUnit != "Requests" {
		t.Fatalf("unexpected: %+v", r)
	}
	if !strings.Contains(r[0].Attributes["description"], "per 10,000") {
		t.Errorf("description should be kept as the human-readable hint: %q", r[0].Attributes["description"])
	}
}

func TestInvalidationAndFunctionTiers(t *testing.T) {
	all := fixtureRecords(t)

	inv := forSKU(all, "U3HVZF9WJEM7TE55")
	if len(inv) != 2 || tierString(inv[0]) != "0-1000" || inv[0].Price.Amount != "0.0000000000" ||
		tierString(inv[1]) != "1000-" || inv[1].Price.Amount != "0.0050000000" || inv[0].BillingUnit != "URL" {
		t.Errorf("unexpected invalidation records: %+v", inv)
	}

	fn := forSKU(all, "QAZUUEJG8GARJCET")
	if len(fn) != 2 || tierString(fn[0]) != "0-2000000" || tierString(fn[1]) != "2000000-" || fn[1].Price.Amount != "0.0000001000" {
		t.Errorf("unexpected function records: %+v", fn)
	}
}

// Out-of-scope products are skipped: Lambda@Edge, custom SSL, and a product
// with no productFamily at all.
func TestOutOfScopeProductsAreSkipped(t *testing.T) {
	all := fixtureRecords(t)
	for _, sku := range []string{"RN2BPS8XT2GYJ4UF", "QUEZ7XDZJJXURBU7", "K8332CMWJ3TWD222"} {
		if r := forSKU(all, sku); len(r) != 0 {
			t.Errorf("%s should be out of scope, got %d records", sku, len(r))
		}
	}
}

func TestEveryRecordHasRequiredFields(t *testing.T) {
	seen := map[string]bool{}
	for _, r := range fixtureRecords(t) {
		if r.Provider != "aws" || r.Product != "CloudFront" || r.SKU == "" || r.ProviderSKUID != r.SKU ||
			r.ProviderProductID != "AmazonCloudFront" || r.Region == "" || r.BillingUnit == "" ||
			r.Price.Currency != "USD" || r.Dimensions["currency"] != "USD" || r.Price.Amount == "" ||
			r.EffectiveFrom == nil || r.Source.URL == "" || r.Source.Type != "aws_price_list" {
			t.Errorf("incomplete record: %+v", r)
		}
		// rate_code is what keeps every tier of every SKU distinct.
		rc := r.Dimensions["rate_code"]
		if rc == "" || seen[rc+r.Price.Currency] {
			t.Errorf("missing or duplicate rate_code %q", rc)
		}
		seen[rc+r.Price.Currency] = true
	}
}

// Running repeatedly, and re-serialising, must give identical output.
func TestDeterministic(t *testing.T) {
	data := loadFixture(t)
	first, err := parseOffer(data)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 20; i++ {
		again, err := parseOffer(data)
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(first, again) {
			t.Fatalf("run %d differs from the first run", i)
		}
	}
	a, _ := json.Marshal(first)
	b, _ := json.Marshal(fixtureRecords(t))
	if string(a) != string(b) {
		t.Error("serialised output differs between runs")
	}
}

// One price in two currencies becomes two records, like the DynamoDB connector.
func TestMultipleCurrenciesBecomeSeparateRecords(t *testing.T) {
	o := baseOffer()
	editDim(&o, func(d *priceDimension) { d.PricePerUnit = map[string]string{"USD": "0.085", "CNY": "0.6"} })
	recs, err := normalize(o)
	if err != nil || len(recs) != 2 {
		t.Fatalf("want 2 records, got %d (%v)", len(recs), err)
	}
	got := map[string]string{}
	for _, r := range recs {
		got[r.Price.Currency] = r.Price.Amount
		if r.Dimensions["currency"] != r.Price.Currency {
			t.Errorf("currency dimension %q does not match price currency %q", r.Dimensions["currency"], r.Price.Currency)
		}
	}
	if got["USD"] != "0.085" || got["CNY"] != "0.6" {
		t.Errorf("unexpected prices: %v", got)
	}
}

// Bad or surprising input must fail loudly instead of producing wrong data.
func TestInvalidInputIsRejected(t *testing.T) {
	cases := map[string]func(o *offer){
		"unknown transferType":       func(o *offer) { o.Products["S1"].Attributes["transferType"] = "Teleport" },
		"no price":                   func(o *offer) { editDim(o, func(d *priceDimension) { d.PricePerUnit = map[string]string{} }) },
		"bad currency code":          func(o *offer) { editDim(o, func(d *priceDimension) { d.PricePerUnit = map[string]string{"usd": "1"} }) },
		"non-decimal price":          func(o *offer) { editDim(o, func(d *priceDimension) { d.PricePerUnit["USD"] = "6.0E-7" }) },
		"negative price":             func(o *offer) { editDim(o, func(d *priceDimension) { d.PricePerUnit["USD"] = "-1" }) },
		"missing unit":               func(o *offer) { editDim(o, func(d *priceDimension) { d.Unit = "" }) },
		"missing rateCode":           func(o *offer) { editDim(o, func(d *priceDimension) { d.RateCode = "" }) },
		"missing beginRange":         func(o *offer) { editDim(o, func(d *priceDimension) { d.BeginRange = "" }) },
		"bad endRange":               func(o *offer) { editDim(o, func(d *priceDimension) { d.EndRange = "forever" }) },
		"bad effective date":         func(o *offer) { editTerm(o, func(tm *term) { tm.EffectiveDate = "yesterday" }) },
		"term for unknown SKU":       func(o *offer) { o.Terms["OnDemand"]["GHOST"] = o.Terms["OnDemand"]["S1"] },
		"unsupported term type":      func(o *offer) { o.Terms["Reserved"] = o.Terms["OnDemand"] },
		"in-scope product, no price": func(o *offer) { o.Products["S2"] = o.Products["S1"] },
		"no location":                func(o *offer) { o.Products["S1"].Attributes["fromLocation"] = "" },
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			o := baseOffer()
			mutate(&o)
			if _, err := normalize(o); err == nil {
				t.Fatal("expected an error, got none")
			}
		})
	}
}

func TestBaseOfferIsValid(t *testing.T) {
	recs, err := normalize(baseOffer())
	if err != nil || len(recs) != 1 || recs[0].Tier != nil {
		t.Fatalf("base offer should normalise cleanly: %v %+v", err, recs)
	}
}

func TestFetchUsesInjectedReaderAndHonoursContext(t *testing.T) {
	c := New(strings.NewReader(string(loadFixture(t))))
	recs, err := c.Fetch(context.Background())
	if err != nil || len(recs) == 0 {
		t.Fatalf("Fetch: %v (%d records)", err, len(recs))
	}
	if c.Name() != "aws-cloudfront" {
		t.Errorf("unexpected name %q", c.Name())
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := New(strings.NewReader("{}")).Fetch(ctx); err == nil {
		t.Error("a cancelled context should return an error")
	}
}

func baseOffer() offer {
	return offer{
		OfferCode: "AmazonCloudFront",
		Products: map[string]product{"S1": {SKU: "S1", ProductFamily: "Data Transfer", Attributes: map[string]string{
			"servicecode": "AmazonCloudFront", "transferType": "CloudFront Outbound",
			"fromLocation": "United States", "fromLocationType": "AWS Edge Location",
			"usagetype": "US-DataTransfer-Out-Bytes",
		}}},
		Terms: map[string]map[string]map[string]term{"OnDemand": {"S1": {"S1.T": {
			OfferTermCode: "T", EffectiveDate: "2026-10-01T00:00:00Z",
			PriceDimensions: map[string]priceDimension{"S1.T.R": {
				RateCode: "S1.T.R", BeginRange: "0", EndRange: "Inf", Unit: "GB",
				PricePerUnit: map[string]string{"USD": "0.0850000000"},
			}},
		}}}},
	}
}

func editDim(o *offer, f func(d *priceDimension)) {
	tm := o.Terms["OnDemand"]["S1"]["S1.T"]
	d := tm.PriceDimensions["S1.T.R"]
	f(&d)
	tm.PriceDimensions["S1.T.R"] = d
	o.Terms["OnDemand"]["S1"]["S1.T"] = tm
}

func editTerm(o *offer, f func(tm *term)) {
	tm := o.Terms["OnDemand"]["S1"]["S1.T"]
	f(&tm)
	o.Terms["OnDemand"]["S1"]["S1.T"] = tm
}

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}