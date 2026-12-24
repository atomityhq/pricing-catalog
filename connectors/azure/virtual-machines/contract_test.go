package azurevirtualmachines

import (
	"bytes"
	"os"
	"strings"
	"testing"

	"pricing-catalog/pkg/connector"
	"pricing-catalog/pkg/connector/testkit"
)

func TestConnectorContract(t *testing.T) {
	data, err := os.ReadFile("testdata/retail_prices.json")
	if err != nil {
		t.Fatal(err)
	}
	records := testkit.AssertConnectorContract(t, func() connector.Connector {
		return New(bytes.NewReader(data))
	})

	for _, r := range records {
		if r.Provider != "azure" || r.Source.URL != sourceURL {
			t.Fatalf("unexpected provider or source: %#v", r)
		}
	}
}

func TestPlaceholderRowsAreSkipped(t *testing.T) {
	for _, r := range fixtureRecords(t) {
		if strings.HasPrefix(r.Product, "Test-") || r.Region == "global" ||
			r.Product == "Virtual Machines RI" || r.Product == "Dedicated Host Reservation" {
			t.Errorf("placeholder was published: %s %s %s", r.Product, r.SKU, r.Region)
		}
	}
}

func TestZeroPriceForARealSizeIsKept(t *testing.T) {
	for _, r := range fixtureRecords(t) {
		if r.Product == "Virtual Machines Mbsv4 series Windows" && r.Price.Amount == "0.0" {
			return
		}
	}
	t.Fatal("zero-priced VM row was dropped")
}

func TestTenYearReservation(t *testing.T) {
	for _, r := range fixtureRecords(t) {
		if r.PurchaseModel == modelReserved && r.BillingUnit == "10-year" {
			return
		}
	}
	t.Fatal("no 10-year reservation record")
}

// A row with a real price but no region is not a known placeholder.
func TestPricedRowWithoutRegionStillFails(t *testing.T) {
	item := priceItem{ProductName: "Virtual Machines X Series", RetailPrice: "1", ARMSKUName: "Standard_X1"}
	if isNotAPrice(item) {
		t.Fatal("a priced row must not be skipped")
	}
}
