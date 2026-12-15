package azuremanagedredis

import (
	"strings"
	"testing"

	"pricing-catalog/pkg/catalog"
)

func TestInvalidOffer(t *testing.T) {
	page, err := decodePage(strings.NewReader(fixture(t, "first")))
	if err != nil {
		t.Fatal(err)
	}
	for name, mutate := range map[string]func(*retailPriceItem){
		"product":            func(x *retailPriceItem) { x.ProductName = "" },
		"product ID":         func(x *retailPriceItem) { x.ProductID = "" },
		"sku ID":             func(x *retailPriceItem) { x.SKUID = "" },
		"size":               func(x *retailPriceItem) { x.SKUName = "" },
		"meter":              func(x *retailPriceItem) { x.MeterID = " " },
		"category":           func(x *retailPriceItem) { x.MeterName = "Data Transfer" },
		"region":             func(x *retailPriceItem) { x.ARMRegionName = "" },
		"currency":           func(x *retailPriceItem) { x.CurrencyCode = "" },
		"unit":               func(x *retailPriceItem) { x.UnitOfMeasure = "1 Month" },
		"purchase":           func(x *retailPriceItem) { x.Type = "" },
		"missing term":       func(x *retailPriceItem) { x.Type = "Reservation" },
		"unsupported term":   func(x *retailPriceItem) { x.Type = "Reservation"; x.ReservationTerm = "2 Years" },
		"unexpected term":    func(x *retailPriceItem) { x.ReservationTerm = "1 Year" },
		"threshold":          func(x *retailPriceItem) { x.TierMinimumUnits = "0.1" },
		"missing threshold":  func(x *retailPriceItem) { x.TierMinimumUnits = "" },
		"negative":           func(x *retailPriceItem) { x.RetailPrice = "-1" },
		"missing price":      func(x *retailPriceItem) { x.RetailPrice = "" },
		"missing unit price": func(x *retailPriceItem) { x.UnitPrice = "" },
		"exponent":           func(x *retailPriceItem) { x.UnitPrice = "1e3" },
		"start":              func(x *retailPriceItem) { x.EffectiveStartDate = "" },
		"end":                func(x *retailPriceItem) { x.EffectiveEndDate = "invalid" },
		"range":              func(x *retailPriceItem) { x.EffectiveEndDate = x.EffectiveStartDate },
	} {
		t.Run(name, func(t *testing.T) {
			x := *page.Items[0]
			mutate(&x)
			if _, err := normalize(x, SourceURL); err == nil {
				t.Error("accepted invalid offer")
			}
		})
	}
}

func TestMetadataAndIdentity(t *testing.T) {
	p, err := decodePage(strings.NewReader(fixture(t, "first")))
	if err != nil {
		t.Fatal(err)
	}
	x := *p.Items[0]
	x.EffectiveEndDate = p.Items[1].EffectiveStartDate
	a, err := normalize(x, SourceURL)
	if err != nil {
		t.Fatal(err)
	}
	if a.EffectiveTo == nil || a.EffectiveFrom == nil || a.Attributes["is_primary_meter_region"] != "true" || a.Attributes["unit_price"] != "0.177" || a.Attributes["service_id"] != "DZH314LP4PZS" {
		t.Error(a)
	}
	last, err := decodePage(strings.NewReader(fixture(t, "last")))
	if err != nil {
		t.Fatal(err)
	}
	x.MeterID = last.Items[0].MeterID
	b, err := normalize(x, SourceURL)
	if err != nil {
		t.Fatal(err)
	}
	if catalog.RecordKey(a) == catalog.RecordKey(b) {
		t.Error("meter collision")
	}
}

// Synthetic divergence exercises field selection. Azure's captured values agree.
func TestRetailPriceIsAuthoritative(t *testing.T) {
	page, err := decodePage(strings.NewReader(fixture(t, "first")))
	if err != nil {
		t.Fatal(err)
	}
	item := *page.Items[0]
	item.UnitPrice = "0.177000000000000001"
	r, err := normalize(item, SourceURL)
	if err != nil {
		t.Fatal(err)
	}
	if r.Price.Amount != "0.177" || r.Attributes["unit_price"] != "0.177000000000000001" {
		t.Fatalf("retail amount %q, unit price %q", r.Price.Amount, r.Attributes["unit_price"])
	}
}
