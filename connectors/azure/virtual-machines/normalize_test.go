package azurevirtualmachines

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

func TestDecimalDecodingPreservesPrecision(t *testing.T) {
	cases := []struct {
		input string
		want  string
	}{
		{`0.1234567890123456789`, "0.1234567890123456789"},
		{`2.305`, "2.305"},
		{`25007.0`, "25007.0"},
		{`"0.096"`, "0.096"},
		{`1e-5`, "0.00001"},
		{`1e3`, "1000"},
		{`null`, ""},
	}

	for _, tc := range cases {
		var value decimal
		if err := json.Unmarshal([]byte(tc.input), &value); err != nil {
			t.Errorf("unmarshal %s: %v", tc.input, err)
			continue
		}
		if string(value) != tc.want {
			t.Errorf("decimal %s: got %q, want %q", tc.input, value, tc.want)
		}
	}

	for _, input := range []string{`"not-a-number"`, `"1e1001"`, `true`, `{}`, `NaN`} {
		var value decimal
		if err := json.Unmarshal([]byte(input), &value); err == nil {
			t.Errorf("decimal %s: expected error", input)
		}
	}
}

func TestIsZeroDecimal(t *testing.T) {
	for _, value := range []string{"0", "0.0", "0.000", "-0.0"} {
		if !isZeroDecimal(value) {
			t.Errorf("%q should be zero", value)
		}
	}
	for _, value := range []string{"0.1", "100.0", "1"} {
		if isZeroDecimal(value) {
			t.Errorf("%q should not be zero", value)
		}
	}
}

func TestPurchaseModelClassification(t *testing.T) {
	cases := []struct {
		name string
		item sourceItem
		want string
	}{
		{"consumption", sourceItem{Type: "Consumption"}, "on_demand"},
		{"dev/test", sourceItem{Type: "DevTestConsumption"}, "dev_test"},
		{"reservation", sourceItem{Type: "Reservation", ReservationTerm: "1 Year"}, "reserved"},
		{"spot meter", sourceItem{Type: "Consumption", MeterName: "D2s v3 Spot"}, "spot"},
		{"spot sku", sourceItem{Type: "Consumption", SKUName: "F16s Spot"}, "spot"},
		{"low priority", sourceItem{Type: "Consumption", MeterName: "D2s v3 Low Priority"}, "low_priority"},
		{"dev/test spot", sourceItem{Type: "DevTestConsumption", MeterName: "E64 v4 Spot"}, "dev_test_spot"},
		{"unknown type is retained", sourceItem{Type: "FutureMeterType"}, "other"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := classifyPurchaseModel(tc.item)
			if err != nil {
				t.Fatalf("classifyPurchaseModel: %v", err)
			}
			if got != tc.want {
				t.Errorf("got %q, want %q", got, tc.want)
			}
		})
	}

	if _, err := classifyPurchaseModel(sourceItem{}); err == nil {
		t.Error("missing type should be an error")
	}
}

func TestUnitNormalization(t *testing.T) {
	cases := map[string]string{
		"1 Hour":  "hour",
		"hour":    "hour",
		"1 Day":   "day",
		"1 Month": "month",
		"Custom":  "custom",
	}
	for input, want := range cases {
		got, err := normalizeBillingUnit(input)
		if err != nil {
			t.Errorf("%q: %v", input, err)
			continue
		}
		if got != want {
			t.Errorf("%q: got %q, want %q", input, got, want)
		}
	}
	if _, err := normalizeBillingUnit("  "); err == nil {
		t.Error("empty unit should be an error")
	}
}

func TestTierConstruction(t *testing.T) {
	if tier := buildTier(""); tier != nil {
		t.Errorf("missing minimum should not create a tier: %#v", tier)
	}
	if tier := buildTier("0.0"); tier != nil {
		t.Errorf("zero minimum should not create a tier: %#v", tier)
	}
	tier := buildTier("100.0")
	if tier == nil || tier.StartQuantity != "100.0" || tier.EndQuantity != "" {
		t.Errorf("unexpected tier: %#v", tier)
	}
}

func TestEffectiveDateParsing(t *testing.T) {
	value, err := parseEffectiveDate("2026-11-01T00:00:00Z")
	if err != nil || value == nil {
		t.Fatalf("parse: value=%v err=%v", value, err)
	}
	if got := value.Format("2006-01-02T15:04:05Z"); got != "2026-11-01T00:00:00Z" {
		t.Errorf("formatted date: %q", got)
	}
	if value, err := parseEffectiveDate(" "); err != nil || value != nil {
		t.Errorf("blank date: value=%v err=%v", value, err)
	}
	if _, err := parseEffectiveDate("not-a-date"); err == nil {
		t.Error("invalid date should be an error")
	}
}

func TestDetectOperatingSystem(t *testing.T) {
	cases := []struct {
		product string
		want    string
	}{
		{"Virtual Machines Ev4 Series Windows", "windows"},
		{"Virtual Machines DSv3 Series", ""},
		{"Virtual Machines Linux Series", "linux"},
	}
	for _, tc := range cases {
		got := detectOperatingSystem(sourceItem{ProductName: tc.product})
		if got != tc.want {
			t.Errorf("%q: got %q, want %q", tc.product, got, tc.want)
		}
	}
}

func validItem() sourceItem {
	return sourceItem{
		CurrencyCode:       "USD",
		TierMinimumUnits:   "0.0",
		RetailPrice:        "0.096",
		UnitPrice:          "0.096",
		ArmRegionName:      "eastus",
		Location:           "US East",
		EffectiveStartDate: "2024-01-01T00:00:00Z",
		MeterID:            "meter-1",
		MeterName:          "D2s v3",
		ProductID:          "product-1",
		SKUID:              "sku-1",
		ProductName:        "Virtual Machines DSv3 Series",
		SKUName:            "D2s v3",
		ServiceName:        "Virtual Machines",
		ServiceID:          "service-1",
		ServiceFamily:      "Compute",
		UnitOfMeasure:      "1 Hour",
		Type:               "Consumption",
		ArmSkuName:         "Standard_D2s_v3",
	}
}

func TestNormalizeItemValidationErrors(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(*sourceItem)
		want   string
	}{
		{"missing product", func(i *sourceItem) { i.ProductName = "" }, "productName"},
		{"missing sku identifiers", func(i *sourceItem) { i.ArmSkuName, i.SKUName, i.MeterName = "", "", "" }, "missing armSkuName"},
		{"missing type", func(i *sourceItem) { i.Type = "" }, "missing type"},
		{"missing region", func(i *sourceItem) { i.ArmRegionName = "" }, "region is required"},
		{"missing currency", func(i *sourceItem) { i.CurrencyCode = "" }, "price.currency is required"},
		{"missing unit", func(i *sourceItem) { i.UnitOfMeasure = "" }, "unitOfMeasure"},
		{"missing price", func(i *sourceItem) { i.RetailPrice = "" }, "retailPrice"},
		{"negative price", func(i *sourceItem) { i.RetailPrice = "-0.1" }, "price.amount"},
		{"invalid date", func(i *sourceItem) { i.EffectiveStartDate = "bad" }, "effectiveStartDate"},
		{"inverted validity window", func(i *sourceItem) { i.EffectiveEndDate = "2023-01-01T00:00:00Z" }, "after"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			item := validItem()
			tc.mutate(&item)
			_, err := normalizeItem(item)
			if err == nil {
				t.Fatal("expected error")
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Errorf("error %q should mention %q", err, tc.want)
			}
		})
	}
}

func TestReservationAndSavingsPlanIncompleteData(t *testing.T) {
	reservation := validItem()
	reservation.Type = "Reservation"
	_, err := normalizeItem(reservation)
	if err == nil || !strings.Contains(err.Error(), "reservationTerm") {
		t.Fatalf("expected reservationTerm error, got %v", err)
	}

	item := validItem()
	item.SavingsPlan = []sourceSavingsPlan{{RetailPrice: "0.05"}}
	_, err = normalizeItem(item)
	if err == nil || !strings.Contains(err.Error(), "missing term") {
		t.Fatalf("expected savings plan term error, got %v", err)
	}

	item.SavingsPlan = []sourceSavingsPlan{{Term: "1 Year"}}
	_, err = normalizeItem(item)
	if err == nil || !strings.Contains(err.Error(), "missing retailPrice") {
		t.Fatalf("expected savings plan price error, got %v", err)
	}
}

func TestDuplicateHandling(t *testing.T) {
	item := validItem()
	records, err := normalizeItems(context.Background(), []sourceItem{item, item})
	if err != nil {
		t.Fatalf("identical duplicates should be deduplicated: %v", err)
	}
	if len(records) != 1 {
		t.Fatalf("expected 1 record, got %d", len(records))
	}

	changed := validItem()
	changed.RetailPrice = "0.2"
	_, err = normalizeItems(context.Background(), []sourceItem{item, changed})
	if err == nil || !strings.Contains(err.Error(), "conflicting duplicate") {
		t.Fatalf("expected conflicting duplicate error, got %v", err)
	}
}

func TestContextCancellationDuringNormalization(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := normalizeItems(ctx, []sourceItem{validItem()})
	if err != context.Canceled {
		t.Fatalf("expected context.Canceled, got %v", err)
	}
}

func TestProviderSKUComponentsAreEscaped(t *testing.T) {
	item := validItem()
	item.SKUID = "sku|with|pipes"
	id := providerSKU(item, "on_demand", "USD", "", nil, "true")
	if strings.Count(id, "|") != 7 {
		t.Errorf("unexpected provider SKU identifier %q", id)
	}
	if !strings.Contains(id, "sku%7Cwith%7Cpipes") {
		t.Errorf("pipe escaping failed: %q", id)
	}
}
