package fargate

import (
	"bytes"
	"context"
	"os"
	"testing"

	"pricing-catalog/pkg/connector"
	"pricing-catalog/pkg/connector/testkit"
)

func TestCombinedConnectorContract(t *testing.T) {

	onDemandData, err := os.ReadFile("testdata/offer.json")
	if err != nil {
		t.Fatal(err)
	}

	spotData, err := os.ReadFile("testdata/spot.json")
	if err != nil {
		t.Fatal(err)
	}

	records := testkit.AssertConnectorContract(
		t,
		func() connector.Connector {
			return New(
				bytes.NewReader(onDemandData),
				bytes.NewReader(spotData),
			)
		},
	)

	onDemandCount := 0
	spotCount := 0

	for _, record := range records {
		switch record.PurchaseModel {
		case "on_demand":
			onDemandCount++

		case "spot":
			spotCount++

		default:
			t.Fatalf(
				"unexpected purchase model: %s",
				record.PurchaseModel,
			)
		}
	}

	if onDemandCount != 8 {
		t.Fatalf(
			"expected 8 On-Demand records, got %d",
			onDemandCount,
		)
	}

	expectedSpot, err := parseSpotOffer(spotData)
	if err != nil {
		t.Fatal(err)
	}

	if spotCount != len(expectedSpot) {
		t.Fatalf(
			"expected %d Spot records, got %d",
			len(expectedSpot), spotCount,
		)
	}

	if spotCount == 0 {
		t.Fatal("Spot records are missing")
	}

	t.Logf("On-Demand records: %d", onDemandCount)
	t.Logf("Spot records: %d", spotCount)
	t.Logf("Total records: %d", len(records))
}

func TestCombinedConnectorRejectsInvalidSpot(t *testing.T) {

	onDemandData, err := os.ReadFile("testdata/offer.json")
	if err != nil {
		t.Fatal(err)
	}

	c := New(
		bytes.NewReader(onDemandData),
		bytes.NewReader([]byte(`{"prices":`)),
	)

	records, err := c.Fetch(context.Background())

	if err == nil {
		t.Fatal("expected invalid Spot pricing error")
	}

	if len(records) != 0 {
		t.Fatal("connector must not return partial records")
	}
}

func TestStandaloneSpotContract(t *testing.T) {
	data, err := os.ReadFile("testdata/spot.json")
	if err != nil {
		t.Fatal(err)
	}

	records := testkit.AssertConnectorContract(
		t,
		func() connector.Connector {
			return New(bytes.NewReader(data))
		},
	)

	if len(records) == 0 {
		t.Fatal("expected Spot records")
	}

	for _, record := range records {
		if record.PurchaseModel != "spot" {
			t.Fatalf(
				"unexpected purchase model: %s",
				record.PurchaseModel,
			)
		}
	}
}
