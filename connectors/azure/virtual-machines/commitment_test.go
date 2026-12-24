package azurevirtualmachines

import (
	"strings"
	"testing"

	"pricing-catalog/pkg/catalog"
)

// findTerm returns the commitment record for a SKU id and term.
func findTerm(t *testing.T, records []catalog.PricingRecord, providerSKUID, model, term string) catalog.PricingRecord {
	t.Helper()
	for _, r := range records {
		if r.ProviderSKUID == providerSKUID && r.PurchaseModel == model && r.Dimensions["commitment_term"] == term {
			return r
		}
	}
	t.Fatalf("no %s %s record for %s", term, model, providerSKUID)
	return catalog.PricingRecord{}
}

func TestReservationPriceIsTheTermTotal(t *testing.T) {
	records := fixtureRecords(t)

	// The API labels these "1 Hour", but they are totals for the whole term.
	tests := []struct{ providerSKUID, term, price, unit string }{
		{"DZH318Z08M9W/02JT", "1_year", "622.0", "1-year"},
		{"DZH318Z08M9W/02JQ", "3_year", "1194.0", "3-year"},
	}
	for _, tt := range tests {
		r := findTerm(t, records, tt.providerSKUID, modelReserved, tt.term)
		if r.Price.Amount != tt.price || r.BillingUnit != tt.unit {
			t.Errorf("%s: %s per %s, want %s per %s", tt.term, r.Price.Amount, r.BillingUnit, tt.price, tt.unit)
		}
		if r.Attributes["price_basis"] != "total_for_term" || r.Attributes["unit_of_measure"] != "1 Hour" {
			t.Errorf("%s: attributes = %v", tt.term, r.Attributes)
		}
		if _, ok := r.Dimensions["operating_system"]; ok || r.Dimensions["software_license"] != "not_included" {
			t.Errorf("%s: a reservation covers compute only, dimensions = %v", tt.term, r.Dimensions)
		}
	}
}

func TestSavingsPlanRecords(t *testing.T) {
	records := fixtureRecords(t)

	r := findTerm(t, records, "DZH318Z08M9W/0092", modelCommitted, "1_year")
	if r.Price.Amount != "0.0874" || r.BillingUnit != "hour" ||
		r.Dimensions["commitment_type"] != "savings_plan" || r.Dimensions["operating_system"] != "linux" {
		t.Fatalf("record = %#v", r)
	}
	if got := findTerm(t, records, "DZH318Z08M9W/0092", modelCommitted, "3_year").Price.Amount; got != "0.06325" {
		t.Fatalf("3 year rate = %s", got)
	}

	// Adding plan records must not change the pay-as-you-go record.
	base := find(t, records, "DZH318Z08M9W/0092", modelOnDemand)
	if base.Price.Amount != "0.115" || base.Dimensions["commitment_term"] != "" {
		t.Fatalf("on-demand record was changed: %#v", base)
	}
}

func TestWindowsSavingsPlanRateIsPublishedAsIs(t *testing.T) {
	for _, r := range fixtureRecords(t) {
		if r.SKU == "Standard_DC4es_v6" && r.PurchaseModel == modelCommitted &&
			r.Dimensions["operating_system"] == "windows" && r.Dimensions["commitment_term"] == "1_year" {
			if r.Price.Amount != "0.3825" {
				t.Fatalf("price = %s", r.Price.Amount)
			}
			return
		}
	}
	t.Fatal("no Windows savings plan record")
}

func TestNormalizeRejectsBadCommitments(t *testing.T) {
	base := priceItem{
		CurrencyCode: "USD", TierMinimumUnits: "0", RetailPrice: "1", ARMRegionName: "eastus",
		MeterID: "m", ProductID: "p", SKUID: "s", ProductName: "Virtual Machines X Series",
		SKUName: "X1", UnitOfMeasure: "1 Hour", ARMSKUName: "Standard_X1",
	}
	plan := []savingsPlan{{RetailPrice: "1", Term: "1 Year"}}

	tests := map[string]priceItem{}
	add := func(want string, change func(*priceItem)) {
		item := base
		change(&item)
		tests[want] = item
	}
	add("reservationTerm", func(i *priceItem) { i.Type = "Reservation" })
	add("spot reservation", func(i *priceItem) {
		i.Type, i.ReservationTerm, i.SKUName = "Reservation", "1 Year", "X1 Spot"
	})
	add("unsupported term", func(i *priceItem) {
		i.Type, i.SavingsPlan = "Consumption", []savingsPlan{{RetailPrice: "1", Term: "6 Months"}}
	})
	add("Dev/Test", func(i *priceItem) { i.Type, i.SavingsPlan = "DevTestConsumption", plan })

	for want, item := range tests {
		if _, err := normalize([]priceItem{item}); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("err = %v, want it to mention %q", err, want)
		}
	}
}
