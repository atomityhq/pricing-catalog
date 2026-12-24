package azuremanagedredis

import (
	"strings"
	"testing"
)

func TestDecodePage(t *testing.T) {
	const body = `{
 "BillingCurrency":"USD","Count":2,
 "NextPageLink":"https://prices.azure.com/api/retail/prices?$skip=2",
 "Items":[
  {"currencyCode":"USD","armRegionName":"koreacentral","skuId":"DZH318Z0LKL8/00HB",
   "productName":"Azure Managed Redis - Compute Optimized","type":"Consumption",
   "retailPrice":0.177000000000000001,"unitPrice":0.17700,"tierMinimumUnits":0.0,
   "isPrimaryMeterRegion":false},
  {"type":"Reservation","reservationTerm":"1 Year","retailPrice":0,"unitPrice":0.00}
 ]}  `
	page, err := decodePage(strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Items) != 2 || page.Count == nil || *page.Count != 2 || page.BillingCurrency != "USD" ||
		page.NextPageLink == nil || *page.NextPageLink != "https://prices.azure.com/api/retail/prices?$skip=2" {
		t.Fatalf("unexpected page: %+v", page)
	}
	a, b := page.Items[0], page.Items[1]
	if a.CurrencyCode != "USD" || a.ARMRegionName != "koreacentral" || a.SKUID != "DZH318Z0LKL8/00HB" ||
		a.ProductName != "Azure Managed Redis - Compute Optimized" || a.Type != "Consumption" ||
		a.IsPrimaryMeterRegion == nil || *a.IsPrimaryMeterRegion || a.ReservationTerm != "" {
		t.Errorf("unexpected consumption metadata: %+v", a)
	}
	if a.RetailPrice != "0.177000000000000001" || a.UnitPrice != "0.17700" || a.TierMinimumUnits != "0.0" {
		t.Errorf("decimal text changed: %+v", a)
	}
	if b.Type != "Reservation" || b.ReservationTerm != "1 Year" || b.RetailPrice != "0" || b.UnitPrice != "0.00" ||
		b.TierMinimumUnits != "" || b.IsPrimaryMeterRegion != nil {
		t.Errorf("unexpected reservation: %+v", b)
	}
}

func TestDecodePageEnd(t *testing.T) {
	page, err := decodePage(strings.NewReader(`{"Items":[],"NextPageLink":null,"Count":0}`))
	if err != nil {
		t.Fatal(err)
	}
	if page.NextPageLink != nil || len(page.Items) != 0 || page.Count == nil || *page.Count != 0 {
		t.Fatalf("unexpected final page: %+v", page)
	}
}

func TestDecodePageMissingNumbers(t *testing.T) {
	page, err := decodePage(strings.NewReader(`{"Items":[{}]}`))
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Items) != 1 || page.Items[0].RetailPrice != "" || page.Items[0].UnitPrice != "" || page.Count != nil || page.NextPageLink != nil {
		t.Fatalf("unexpected defaults: %+v", page)
	}
}

func TestDecodePageErrors(t *testing.T) {
	for name, body := range map[string]string{
		"malformed":        `{"Items":[`,
		"missing":          `{}`,
		"null items":       `{"Items":null}`,
		"null page":        `null`,
		"wrong shape":      `{"Items":{}}`,
		"invalid price":    `{"Items":[{"retailPrice":"free"}]}`,
		"second value":     `{"Items":[]} null`,
		"trailing garbage": `{"Items":[]} junk`,
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := decodePage(strings.NewReader(body)); err == nil || !strings.Contains(err.Error(), "Azure Managed Redis") {
				t.Fatalf("expected contextual error, got %v", err)
			}
		})
	}
}

func TestPageStructure(t *testing.T) {
	for _, body := range []string{`{"Items":[null]}`, `{"Items":[],"Count":-1}`} {
		if _, err := decodePage(strings.NewReader(body)); err == nil {
			t.Errorf("accepted %s", body)
		}
	}
	page, err := decodePage(strings.NewReader(`{"Items":[{"unitPrice":"0.1613","retailPrice":1e-3}],"Count":2}`))
	if err != nil {
		t.Fatal(err)
	}
	if page.Items[0].UnitPrice != "0.1613" || page.Items[0].RetailPrice != "1e-3" {
		t.Fatal("lost number text")
	}
}
