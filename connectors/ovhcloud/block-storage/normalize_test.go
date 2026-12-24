package ovhcloudblockstorage

import (
	"encoding/json"
	"strings"
	"testing"
)

const testSourceURL = "https://example.invalid/catalog"

func TestScaledDecimal(t *testing.T) {
	valid := map[string]string{
		"0":         "0",
		"1":         "0.00000001",
		"4200":      "0.000042",
		"9960":      "0.0000996",
		"3000000":   "0.03",
		"6000000":   "0.06",
		"100000000": "1",
		"123456789": "1.23456789",
		"00042":     "0.00000042",
	}
	for in, want := range valid {
		got, err := scaledDecimal(json.Number(in))
		if err != nil || got != want {
			t.Errorf("scaledDecimal(%q) = %q, %v; want %q", in, got, err, want)
		}
	}

	for _, in := range []string{"", "-5", "4.5", "1e3", "abc", " 7"} {
		if got, err := scaledDecimal(json.Number(in)); err == nil {
			t.Errorf("scaledDecimal(%q) = %q; want error", in, got)
		}
	}
}

func TestParsePlanCode(t *testing.T) {
	valid := []struct {
		planCode, deployment, billing string
	}{
		{"volume.classic.consumption", "standard", "hourly"},
		{"volume.classic.consumption.3AZ", "3az", "hourly"},
		{"volume.classic.consumption.LZ", "lz", "hourly"},
		{"volume.classic.consumption.LZ.EU", "lz-eu", "hourly"},
		{"volume.classic.consumption.LZ.AF", "lz-af", "hourly"},
		{"volume-backup.storage.hour.consumption.3AZ", "3az", "hourly"},
		{"volume.classic.monthly.postpaid", "standard", "monthly"},
	}
	for _, tt := range valid {
		deployment, billing, err := parsePlanCode(tt.planCode)
		if err != nil || deployment != tt.deployment || billing != tt.billing {
			t.Errorf("parsePlanCode(%q) = %q, %q, %v; want %q, %q",
				tt.planCode, deployment, billing, err, tt.deployment, tt.billing)
		}
	}

	for _, planCode := range []string{
		"volume.classic",
		"volume.classic.weird",
		"volume.classic.consumption.LZ.XX",
		"volume.classic.consumption.EU",
		"",
	} {
		if _, _, err := parsePlanCode(planCode); err == nil {
			t.Errorf("parsePlanCode(%q): expected error", planCode)
		}
	}
}

func hourlyAddon(planCode, product, price string) addon {
	return addon{
		PlanCode:    planCode,
		Product:     product,
		InvoiceName: planCode,
		Pricings: []pricing{{
			Capacities:   []string{"consumption"},
			IntervalUnit: "none",
			Quantity:     quantity{Min: "1"},
			Price:        json.Number(price),
			Tax:          "0",
			Mode:         "default",
			Type:         "consumption",
		}},
	}
}

func catalogOf(addons ...addon) catalogResponse {
	return catalogResponse{Addons: addons}
}

func TestNormalizeAcceptsMinimalAddon(t *testing.T) {
	resp := catalogOf(hourlyAddon("volume.classic.consumption", "publiccloud-volume-classic", "4200"))

	records, err := normalize(resp, "GBP", testSourceURL)
	if err != nil {
		t.Fatalf("normalize: %v", err)
	}
	if len(records) != 1 || records[0].Price.Amount != "0.000042" || records[0].Price.Currency != "GBP" {
		t.Fatalf("unexpected records: %+v", records)
	}
}

func TestNormalizeRejectsUnderstoodBadData(t *testing.T) {
	base := func() addon {
		return hourlyAddon("volume.classic.consumption", "publiccloud-volume-classic", "4200")
	}

	tests := []struct {
		name   string
		mutate func(*addon)
		want   string
	}{
		{"unknown deployment suffix", func(a *addon) { a.PlanCode = "volume.classic.consumption.LZ.XX" }, "deployment suffix"},
		{"unrecognized plan code", func(a *addon) { a.PlanCode = "volume.classic.weird" }, "plan code"},
		{"unknown volume product", func(a *addon) { a.Product = "publiccloud-volume-ultra" }, "unsupported block storage product"},
		{"encrypted snapshot", func(a *addon) { a.Product = "publiccloud-volume-snapshot-luks" }, "only apply to volumes"},
		{"commitment", func(a *addon) { a.Pricings[0].Commitment = 12 }, "unsupported price entry"},
		{"promotional mode", func(a *addon) { a.Pricings[0].Mode = "promo" }, "unsupported price entry"},
		{"later phase", func(a *addon) { a.Pricings[0].Phase = 1 }, "unsupported price entry"},
		{"no price entries", func(a *addon) { a.Pricings = nil }, "exactly one price entry"},
		{"two price entries", func(a *addon) { a.Pricings = append(a.Pricings, a.Pricings[0]) }, "exactly one price entry"},
		{"not consumption", func(a *addon) { a.Pricings[0].Capacities = []string{"installation"} }, "unsupported price entry type"},
		{"hourly plan with monthly interval", func(a *addon) { a.Pricings[0].IntervalUnit = "month" }, "hourly plan"},
		{"negative price", func(a *addon) { a.Pricings[0].Price = "-1" }, "price"},
		{"fractional price", func(a *addon) { a.Pricings[0].Price = "4.5" }, "price"},
		{"missing price", func(a *addon) { a.Pricings[0].Price = "" }, "price"},
		{"bad tax", func(a *addon) { a.Pricings[0].Tax = "x" }, "tax"},
		{"bad quantity", func(a *addon) { a.Pricings[0].Quantity.Min = "" }, "quantity.min"},
	}
	for _, tt := range tests {
		a := base()
		tt.mutate(&a)

		_, err := normalize(catalogOf(a), "GBP", testSourceURL)
		if err == nil || !strings.Contains(err.Error(), tt.want) {
			t.Errorf("%s: error = %v, want it to contain %q", tt.name, err, tt.want)
		}
	}
}

func TestNormalizeMonthlyPlanNeedsMonthInterval(t *testing.T) {
	a := hourlyAddon("volume.classic.monthly.postpaid", "publiccloud-volume-classic", "3000000")

	if _, err := normalize(catalogOf(a), "GBP", testSourceURL); err == nil ||
		!strings.Contains(err.Error(), "monthly plan") {
		t.Fatalf("interval \"none\" on a monthly plan should fail, got %v", err)
	}

	a.Pricings[0].IntervalUnit = "month"
	a.Pricings[0].Interval = 1
	records, err := normalize(catalogOf(a), "GBP", testSourceURL)
	if err != nil {
		t.Fatalf("normalize: %v", err)
	}
	if records[0].BillingUnit != "GiB-month" || records[0].Price.Amount != "0.03" {
		t.Fatalf("unexpected monthly record: %+v", records[0])
	}
}

func TestNormalizeErrorsWhenNothingInScope(t *testing.T) {
	resp := catalogOf(
		hourlyAddon("snapshot.consumption", "publiccloud-snapshot", "1100"),
		hourlyAddon("databases.x.hour.consumption", "publiccloud-databases-x", "5"),
	)
	if _, err := normalize(resp, "GBP", testSourceURL); err == nil {
		t.Fatal("expected an error when no block storage add-on is present")
	}
}

func TestNormalizeCurrencyResolution(t *testing.T) {
	addons := []addon{hourlyAddon("volume.classic.consumption", "publiccloud-volume-classic", "4200")}

	tests := []struct {
		name    string
		locale  *catalogLocale
		option  string
		want    string
		wantErr bool
	}{
		{"neither", nil, "", "", true},
		{"locale only", &catalogLocale{CurrencyCode: "EUR"}, "", "EUR", false},
		{"option only", nil, "GBP", "GBP", false},
		{"agree", &catalogLocale{CurrencyCode: "USD"}, "USD", "USD", false},
		{"conflict", &catalogLocale{CurrencyCode: "EUR"}, "GBP", "", true},
		{"empty locale", &catalogLocale{}, "", "", true},
	}
	for _, tt := range tests {
		records, err := normalize(catalogResponse{Locale: tt.locale, Addons: addons}, tt.option, testSourceURL)
		if tt.wantErr {
			if err == nil {
				t.Errorf("%s: expected error", tt.name)
			}
			continue
		}
		if err != nil || records[0].Price.Currency != tt.want {
			t.Errorf("%s: got %v, %v; want currency %s", tt.name, records, err, tt.want)
		}
	}
}

// The current catalog contains no real tiers, but a future bounded range must
// not be flattened into an untiered price.
func TestNormalizePreservesRealTiers(t *testing.T) {
	maxHundred := json.Number("100")

	tests := []struct {
		name      string
		q         quantity
		wantTier  bool
		wantStart string
		wantEnd   string
	}{
		{"open-ended from 1 is not a tier", quantity{Min: "1"}, false, "", ""},
		{"bounded range", quantity{Min: "1", Max: &maxHundred}, true, "1", "100"},
		{"open-ended from 101", quantity{Min: "101"}, true, "101", ""},
	}
	for _, tt := range tests {
		a := hourlyAddon("volume.classic.consumption", "publiccloud-volume-classic", "4200")
		a.Pricings[0].Quantity = tt.q

		records, err := normalize(catalogOf(a), "GBP", testSourceURL)
		if err != nil {
			t.Fatalf("%s: %v", tt.name, err)
		}
		tier := records[0].Tier
		if (tier != nil) != tt.wantTier {
			t.Errorf("%s: tier = %+v, want present=%v", tt.name, tier, tt.wantTier)
			continue
		}
		if tier != nil && (tier.StartQuantity != tt.wantStart || tier.EndQuantity != tt.wantEnd) {
			t.Errorf("%s: tier = %+v, want %s-%s", tt.name, tier, tt.wantStart, tt.wantEnd)
		}
	}
}

func TestListedRegionsAreSortedAndOptional(t *testing.T) {
	a := hourlyAddon("volume.classic.consumption", "publiccloud-volume-classic", "4200")
	a.Configurations = []configuration{
		{Name: "other", Values: []string{"x"}},
		{Name: "region", Values: []string{"SBG1", "BHS1", "GRA1"}},
	}

	records, err := normalize(catalogOf(a), "GBP", testSourceURL)
	if err != nil {
		t.Fatal(err)
	}
	if got := records[0].Attributes["listed_regions"]; got != "BHS1,GRA1,SBG1" {
		t.Fatalf("listed_regions = %q", got)
	}

	a.Configurations = nil
	records, err = normalize(catalogOf(a), "GBP", testSourceURL)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := records[0].Attributes["listed_regions"]; ok {
		t.Fatal("listed_regions must be absent when the add-on lists no regions")
	}
}
