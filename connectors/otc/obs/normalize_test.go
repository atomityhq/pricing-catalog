package obs

import "testing"

func findItem(t *testing.T, items []PriceItem, id string) PriceItem {
	t.Helper()
	for _, item := range items {
		if item.ID == id {
			return item
		}
	}
	t.Fatalf("item %s not found in test data", id)
	return PriceItem{}
}

func TestSplitPrice(t *testing.T) {
	amount, currency, err := splitPrice("0.012650 EUR")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if amount != "0.012650" || currency != "EUR" {
		t.Errorf("got %q %q, want 0.012650 EUR", amount, currency)
	}
}

func TestSplitPriceBad(t *testing.T) {
	for _, raw := range []string{"0.012650", "0.5EUR", "-1 EUR", "0.5 eur", ""} {
		if _, _, err := splitPrice(raw); err == nil {
			t.Errorf("splitPrice(%q): expected an error", raw)
		}
	}
}

func TestTierFor(t *testing.T) {
	items, err := parseResponse(loadFile(t, "woss.json"), "woss")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	tier, err := tierFor(findItem(t, items, "OTC_OBSWM_SP_1"))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if tier == nil || tier.StartQuantity != "0" || tier.EndQuantity != "5" {
		t.Errorf("SP_1 tier = %+v, want 0 to 5", tier)
	}

	tier, err = tierFor(findItem(t, items, "OTC_OBSWM_SP_5"))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if tier == nil || tier.StartQuantity != "500001" || tier.EndQuantity != "" {
		t.Errorf("SP_5 tier = %+v, want 500001 and open-ended", tier)
	}

	tier, err = tierFor(findItem(t, items, "OTC_OBSWM_REQ"))
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if tier != nil {
		t.Errorf("REQ tier = %+v, want nil", tier)
	}
}

func TestNormalizeItemWarmStorage(t *testing.T) {
	items, err := parseResponse(loadFile(t, "woss.json"), "woss")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	rec, err := normalizeItem(findItem(t, items, "OTC_OBSWM_SP_2"), "woss")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	if rec.Provider != "otc" || rec.SKU != "OTC_OBSWM_SP_2" || rec.Region != "eu-de" {
		t.Errorf("provider/SKU/region = %q/%q/%q", rec.Provider, rec.SKU, rec.Region)
	}
	if rec.Price.Amount != "0.012650" || rec.Price.Currency != "EUR" {
		t.Errorf("price = %+v", rec.Price)
	}
	if rec.PricingDimension != "storage" || rec.BillingUnit != "GB-month" {
		t.Errorf("dimension/unit = %q/%q", rec.PricingDimension, rec.BillingUnit)
	}
	if rec.Dimensions["storage_class"] != "warm" {
		t.Errorf("storage_class = %q", rec.Dimensions["storage_class"])
	}
	if rec.Tier == nil || rec.Tier.StartQuantity != "6" || rec.Tier.EndQuantity != "1000" {
		t.Errorf("tier = %+v, want 6 to 1000", rec.Tier)
	}
}

func TestNormalizeItemColdRestore(t *testing.T) {
	items, err := parseResponse(loadFile(t, "coss.json"), "coss")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	rec, err := normalizeItem(findItem(t, items, "OTC_OBSCD_RTSD"), "coss")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if rec.PricingDimension != "retrieval" || rec.BillingUnit != "1000-requests" {
		t.Errorf("dimension/unit = %q/%q", rec.PricingDimension, rec.BillingUnit)
	}
	if rec.Dimensions["restore_speed"] != "standard" || rec.Dimensions["storage_class"] != "cold" {
		t.Errorf("dimensions = %v", rec.Dimensions)
	}
	if rec.Tier != nil {
		t.Errorf("tier = %+v, want nil", rec.Tier)
	}
}

func TestNormalizeAll(t *testing.T) {
	for _, service := range []string{"obs", "woss", "coss"} {
		items, err := parseResponse(loadFile(t, service+".json"), service)
		if err != nil {
			t.Fatalf("%s: unexpected error: %v", service, err)
		}
		records, err := normalizeAll(items, service)
		if err != nil {
			t.Fatalf("%s: unexpected error: %v", service, err)
		}
		if len(records) != len(items) {
			t.Errorf("%s: got %d records, want %d", service, len(records), len(items))
		}
	}
}

func TestNormalizeItemUnknownGroup(t *testing.T) {
	items, err := parseResponse(loadFile(t, "woss.json"), "woss")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}

	item := findItem(t, items, "OTC_OBSWM_REQ")
	item.IDGroup = "OTC_UNKNOWN"
	if _, err := normalizeItem(item, "woss"); err == nil {
		t.Error("expected an error for an unknown price group, got nil")
	}
}

func TestMinimumStoragePeriod(t *testing.T) {
	cases := []struct {
		file    string
		service string
		id      string
		want    string // empty means the attribute must be absent
	}{
		{"woss.json", "woss", "OTC_OBSWM_SP_2", "30"},
		{"woss.json", "woss", "OTC_OBSWM_ELDEL", "30"},
		{"woss.json", "woss", "OTC_OBSWM_REQ", ""},
		{"coss.json", "coss", "OTC_OBSCD_SP_1", "90"},
		{"coss.json", "coss", "OTC_OBSCD_ELDEL", "90"},
		{"coss.json", "coss", "OTC_OBSCD_REQ", ""},
		{"obs.json", "obs", "OTC_OBST_SP_2", ""},
	}

	for _, tc := range cases {
		items, err := parseResponse(loadFile(t, tc.file), tc.service)
		if err != nil {
			t.Fatalf("%s: unexpected error: %v", tc.file, err)
		}
		rec, err := normalizeItem(findItem(t, items, tc.id), tc.service)
		if err != nil {
			t.Fatalf("%s: unexpected error: %v", tc.id, err)
		}

		got, present := rec.Attributes["minimum_storage_duration_days"]
		if tc.want == "" && present {
			t.Errorf("%s: unexpected minimum period %q", tc.id, got)
		}
		if tc.want != "" && got != tc.want {
			t.Errorf("%s: minimum period = %q, want %q", tc.id, got, tc.want)
		}
	}
}
