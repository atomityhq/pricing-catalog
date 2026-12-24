package azurevirtualmachines

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"

	"pricing-catalog/pkg/catalog"
	"pricing-catalog/pkg/connector"
)

func fixtureRecords(t *testing.T) []catalog.PricingRecord {
	t.Helper()
	data, err := os.ReadFile("testdata/retail_prices.json")
	if err != nil {
		t.Fatal(err)
	}
	records, err := New(bytes.NewReader(data)).Fetch(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if err := catalog.ValidateRecords(records); err != nil {
		t.Fatal(err)
	}
	return records
}

func find(t *testing.T, records []catalog.PricingRecord, providerSKUID, model string) catalog.PricingRecord {
	t.Helper()
	for _, r := range records {
		if r.ProviderSKUID == providerSKUID && r.PurchaseModel == model {
			return r
		}
	}
	t.Fatalf("no %s record for %s", model, providerSKUID)
	return catalog.PricingRecord{}
}

func TestNormalizeFixture(t *testing.T) {
	records := fixtureRecords(t)

	tests := []struct {
		providerSKUID, model, price, os, priority, deployment string
	}{
		{"DZH318Z08M9W/0092", modelOnDemand, "0.115", "linux", "regular", deploymentVM},
		{"DZH318Z08M9T/005G", modelOnDemand, "0.207", "windows", "regular", deploymentVM},
		{"DZH318Z08M9T/005G", modelDevTest, "0.115", "windows", "regular", deploymentVM},
		{"DZH318Z08M9T/005Z", modelSpot, "0.038254", "windows", "spot", deploymentVM},
		{"DZH318Z08M9T/005Z", modelDevTest, "0.021252", "windows", "spot", deploymentVM},
		{"DZH318Z08M9T/0061", modelLowPriority, "0.0828", "windows", "low_priority", deploymentVM},
		// Azure abbreviates this product to "... Srs Win".
		{"DZH318Z0FNJX/0011", modelOnDemand, "10.74", "windows", "regular", deploymentVM},
		{"DZH318Z09V9F/000B", modelOnDemand, "9.134", "", "regular", deploymentDedicatedHost},
		{"DZH318Z08W2Q/001T", modelOnDemand, "0.434", "", "regular", deploymentCloudServices},
	}
	for _, tt := range tests {
		r := find(t, records, tt.providerSKUID, tt.model)
		if r.Price != (catalog.Money{Amount: tt.price, Currency: "USD"}) {
			t.Errorf("%s %s: price = %v, want %s", tt.providerSKUID, tt.model, r.Price, tt.price)
		}
		if r.Dimensions["operating_system"] != tt.os || r.Dimensions["priority"] != tt.priority ||
			r.Dimensions["deployment"] != tt.deployment {
			t.Errorf("%s %s: dimensions = %v", tt.providerSKUID, tt.model, r.Dimensions)
		}
	}
}

func TestNormalizeMapsIdentity(t *testing.T) {
	r := find(t, fixtureRecords(t), "DZH318Z08M9W/0092", modelOnDemand)

	if r.Provider != "azure" || r.SKU != "Standard_D2s_v5" || r.Region != "westeurope" ||
		r.ProviderProductID != "DZH318Z08M9W" || r.BillingUnit != "hour" ||
		r.PricingDimension != "compute" || r.EffectiveFrom == nil {
		t.Fatalf("record = %#v", r)
	}
	if r.Attributes["meter_id"] == "" || r.Attributes["sku_name"] != "Standard_D2s_v5" {
		t.Fatalf("attributes = %v", r.Attributes)
	}
}

func TestNormalizeRejectsUnexpectedData(t *testing.T) {
	valid := priceItem{
		CurrencyCode: "USD", TierMinimumUnits: "0", RetailPrice: "1", ARMRegionName: "eastus",
		MeterID: "m", ProductID: "p", SKUID: "s", ProductName: "Virtual Machines X Series",
		SKUName: "X1", UnitOfMeasure: "1 Hour", Type: "Consumption", ARMSKUName: "Standard_X1",
	}
	if _, err := normalize([]priceItem{valid}); err != nil {
		t.Fatalf("base row must be valid: %v", err)
	}

	tests := map[string]func(*priceItem){
		"armSkuName":         func(i *priceItem) { i.ARMSKUName = "" },
		"armRegionName":      func(i *priceItem) { i.ARMRegionName = " " },
		"price type":         func(i *priceItem) { i.Type = "Mystery" },
		"unitOfMeasure":      func(i *priceItem) { i.UnitOfMeasure = "1 Month" },
		"tierMinimumUnits":   func(i *priceItem) { i.TierMinimumUnits = "100" },
		"effectiveStartDate": func(i *priceItem) { i.EffectiveStartDate = "yesterday" },
	}
	for want, breakRow := range tests {
		item := valid
		breakRow(&item)
		if _, err := normalize([]priceItem{item}); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("err = %v, want it to mention %q", err, want)
		}
	}
}

func TestLiveConnectorRejectsWrongCurrency(t *testing.T) {
	c, _ := testClient(t, func(w http.ResponseWriter, _ *http.Request) {
		io.WriteString(w, `{"Items":[{"currencyCode":"USD"}]}`)
	})
	c.currency = "EUR"

	_, err := (&Connector{client: c}).Fetch(context.Background())
	var sourceErr *connector.SourceError
	if !errors.As(err, &sourceErr) || !strings.Contains(err.Error(), "EUR") {
		t.Fatalf("err = %v", err)
	}
}
