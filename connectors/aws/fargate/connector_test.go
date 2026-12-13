package fargate

import (
	"bytes"
	"context"
	"errors"
	"os"
	"testing"

	"pricing-catalog/pkg/connector"
	"pricing-catalog/pkg/connector/testkit"
)

func TestParseOffer(t *testing.T) {
	data := []byte(`{
		"formatVersion":"v1.0",
		"offerCode":"AmazonECS",
		"products":{
			"FARGATE-CPU":{
				"sku":"FARGATE-CPU",
				"productFamily":"Compute Instance",
				"attributes":{
					"servicecode":"AmazonECS",
					"regionCode":"us-east-1",
					"usagetype":"Fargate-vCPU-Hours:perCPU",
					"vcpu":"1"
				}
			}
		},
		"terms":{
			"OnDemand":{
				"FARGATE-CPU":{
					"JRTCKXETXF":{
						"sku":"FARGATE-CPU",
						"offerTermCode":"JRTCKXETXF",
						"effectiveDate":"2024-01-01T00:00:00Z",
						"priceDimensions":{
							"FARGATE-CPU.JRTCKXETXF.1":{
								"rateCode":"FARGATE-CPU.JRTCKXETXF.1",
								"description":"CPU usage",
								"unit":"Hrs",
								"beginRange":"0",
								"endRange":"Inf",
								"pricePerUnit":{"USD":"0.04048"}
							}
						}
					}
				}
			}
		}
	}`)

	records, err := New(bytes.NewReader(data)).Fetch(t.Context())

	if err != nil {
		t.Fatalf("Fetch() error = %v", err)
	}

	if len(records) != 1 {
		t.Fatalf("got %d records, want 1", len(records))
	}

	record := records[0]

	if record.Provider != "aws" || record.Product != "Fargate" {
		t.Fatalf("unexpected provider/product: %s/%s",
			record.Provider, record.Product)
	}

	if record.Price.Amount != "0.04048" ||
		record.Price.Currency != "USD" {
		t.Fatalf("unexpected price: %+v", record.Price)
	}
}

func TestConnectorContract(t *testing.T) {
	data, err := os.ReadFile("testdata/offer.json")

	if err != nil {
		t.Fatal(err)
	}

	records := testkit.AssertConnectorContract(
		t,
		func() connector.Connector {
			return New(bytes.NewReader(data))
		},
	)

	if len(records) != 8 {
		t.Fatalf("got %d pricing records, want 8", len(records))
	}
}

func TestConnectorName(t *testing.T) {
	c := New(nil)

	if c.Name() != "aws-fargate" {
		t.Fatalf("unexpected connector name: %s", c.Name())
	}
}

func TestFetchCancelledContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	c := New(bytes.NewReader([]byte(`{}`)))

	_, err := c.Fetch(ctx)

	if !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context cancellation, got %v", err)
	}
}
