package files

import (
	"encoding/json"
	"testing"
)

func TestMultiplePricingTiers(t *testing.T) {
	base := PriceItem{
		ProductName: "Files v2",
		ProductID:   "test-product",
		SKUName:     "Hot LRS",
		SKUID:       "test-sku",
		MeterName:   "Hot LRS Data Stored",
		MeterID:     "test-meter",
		Region:      "eastus",
		Currency:    "USD",
		Unit:        "1 GB/Month",
		Type:        "Consumption",
	}

	first := base
	first.Price = json.Number("0.03")
	first.TierMinimum = json.Number("0")

	second := base
	second.Price = json.Number("0.02")
	second.TierMinimum = json.Number("100")

	records, err := NormalizeItems([]PriceItem{second, first})
	if err != nil {
		t.Fatal(err)
	}

	if len(records) != 2 {
		t.Fatalf("expected 2 records, got %d", len(records))
	}

	tiers := make(map[string]string)
	for _, record := range records {
		if record.Tier == nil {
			t.Fatal("missing tier")
		}
		tiers[record.Tier.StartQuantity] = record.Tier.EndQuantity
	}

	if end, ok := tiers["0"]; !ok || end != "100" {
		t.Errorf("expected first tier to end at 100")
	}

	if end, ok := tiers["100"]; !ok || end != "" {
		t.Errorf("expected final tier to have no upper limit")
	}
}

func TestReservation(t *testing.T) {
	item := PriceItem{
		ProductName:     "Files v2",
		SKUName:         "Hot LRS",
		Region:          "eastus",
		Currency:        "USD",
		Price:           json.Number("100"),
		Unit:            "1 Year",
		Type:            "Reservation",
		ReservationTerm: "1 Year",
	}

	record, err := Normalize(item)
	if err != nil {
		t.Fatal(err)
	}

	if record.PurchaseModel != "reserved" {
		t.Errorf("unexpected purchase model: %s", record.PurchaseModel)
	}

	if record.Dimensions["reservation_term"] != "1 Year" {
		t.Error("reservation term was not preserved")
	}
}

func TestMissingReservationTerm(t *testing.T) {
	_, err := Normalize(PriceItem{
		Type: "Reservation",
	})

	if err == nil {
		t.Fatal("expected an error for missing reservation term")
	}
}
