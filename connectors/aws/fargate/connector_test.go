package fargate

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"pricing-catalog/internal/evaluation/cases"
	"pricing-catalog/internal/evaluation/runner"
	"pricing-catalog/internal/pipeline"
	"pricing-catalog/pkg/catalog"
	"pricing-catalog/pkg/connector"
	"pricing-catalog/pkg/connector/testkit"
)

func loadFixture(t *testing.T, name string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatalf("read fixture %s: %v", name, err)
	}
	return data
}

func newCombinedFixtureConnector(t *testing.T) connector.Connector {
	t.Helper()
	ecsData := loadFixture(t, "ecs_offer.json")
	eksData := loadFixture(t, "eks_offer.json")
	spotData := loadFixture(t, "spot_prices.json")
	return NewLive(
		WithECSReader(bytes.NewReader(ecsData)),
		WithEKSReader(bytes.NewReader(eksData)),
		WithSpotReader(bytes.NewReader(spotData)),
	)
}

func TestConnectorContractCombined(t *testing.T) {
	records := testkit.AssertConnectorContract(t, func() connector.Connector {
		return newCombinedFixtureConnector(t)
	})
	if len(records) != 21 {
		t.Fatalf("combined fixture record count = %d, want 21", len(records))
	}
}

func TestConnectorContractSingleReaders(t *testing.T) {
	tests := []struct {
		name      string
		fixture   string
		wantCount int
	}{
		{name: "ecs_offer", fixture: "ecs_offer.json", wantCount: 10},
		{name: "eks_offer", fixture: "eks_offer.json", wantCount: 4},
		{name: "spot_prices", fixture: "spot_prices.json", wantCount: 7},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			data := loadFixture(t, tc.fixture)
			records := testkit.AssertConnectorContract(t, func() connector.Connector {
				return New(bytes.NewReader(data))
			})
			if len(records) != tc.wantCount {
				t.Fatalf("%s record count = %d, want %d", tc.name, len(records), tc.wantCount)
			}
		})
	}
}

func TestCombinedFixtureNormalization(t *testing.T) {
	conn := newCombinedFixtureConnector(t)
	records, err := conn.Fetch(context.Background())
	if err != nil {
		t.Fatalf("Fetch: %v", err)
	}

	cat, err := catalog.New("test", records, time.Unix(0, 0).UTC())
	if err != nil {
		t.Fatalf("catalog.New: %v", err)
	}

	// Out-of-scope and orphan SKUs must not appear.
	excluded := []string{"WW4WG5BHZCHJCS3K", "U9BK97D6NDSBWAYX", "C372WXFJQCBP6VQQ", "UNMATCHEDSKU0001"}
	for _, sku := range excluded {
		if got := cat.Prices(catalog.PriceQuery{SKU: sku}); len(got) != 0 {
			t.Errorf("excluded SKU %s produced %d records", sku, len(got))
		}
	}

	// Verify ECS Linux x86 vCPU On-Demand in us-east-1.
	ecsVCPU := findRecord(t, records, func(r catalog.PricingRecord) bool {
		return r.SKU == "8CESGAFWKAJ98PME"
	})
	assertEqual(t, "Provider", ecsVCPU.Provider, "aws")
	assertEqual(t, "Product", ecsVCPU.Product, "AWS Fargate")
	assertEqual(t, "Region", ecsVCPU.Region, "us-east-1")
	assertEqual(t, "PurchaseModel", ecsVCPU.PurchaseModel, "on_demand")
	assertEqual(t, "BillingUnit", ecsVCPU.BillingUnit, "vcpu-hour")
	assertEqual(t, "PricingDimension", ecsVCPU.PricingDimension, "vcpu")
	assertEqual(t, "Price.Amount", ecsVCPU.Price.Amount, "0.0404800000")
	assertEqual(t, "Price.Currency", ecsVCPU.Price.Currency, "USD")
	assertEqual(t, "Source.Type", ecsVCPU.Source.Type, "aws_price_list")
	assertEqual(t, "Source.URL", ecsVCPU.Source.URL, DefaultECSSourceURL)
	assertEqual(t, "Dimensions[orchestrator]", ecsVCPU.Dimensions["orchestrator"], "ecs")
	assertEqual(t, "Dimensions[operating_system]", ecsVCPU.Dimensions["operating_system"], "Linux")
	assertEqual(t, "Dimensions[cpu_architecture]", ecsVCPU.Dimensions["cpu_architecture"], "x86_64")
	if ecsVCPU.EffectiveFrom == nil {
		t.Error("expected EffectiveFrom on On-Demand record")
	}
	if ecsVCPU.Tier != nil {
		t.Errorf("expected nil Tier for 0-Inf range, got %+v", ecsVCPU.Tier)
	}

	// Verify ECS Linux ARM memory On-Demand in us-east-1.
	ecsARMMem := findRecord(t, records, func(r catalog.PricingRecord) bool {
		return r.SKU == "UNH9KPQP7W7C66C9"
	})
	assertEqual(t, "ARM memory PricingDimension", ecsARMMem.PricingDimension, "memory")
	assertEqual(t, "ARM memory BillingUnit", ecsARMMem.BillingUnit, "GB-hour")
	assertEqual(t, "ARM memory cpu_architecture", ecsARMMem.Dimensions["cpu_architecture"], "arm64")
	assertEqual(t, "ARM memory Price.Amount", ecsARMMem.Price.Amount, "0.0035600000")
	assertEqual(t, "ARM memory Attributes[unit]", ecsARMMem.Attributes["unit"], "hours")

	// Verify ECS Windows OS license fee in us-east-1.
	winOS := findRecord(t, records, func(r catalog.PricingRecord) bool {
		return r.SKU == "9D3ZWXRS2VXMZET6"
	})
	assertEqual(t, "Windows OS PricingDimension", winOS.PricingDimension, "os_license")
	assertEqual(t, "Windows OS BillingUnit", winOS.BillingUnit, "vcpu-hour")
	assertEqual(t, "Windows OS operating_system", winOS.Dimensions["operating_system"], "Windows")
	assertEqual(t, "Windows OS Price.Amount", winOS.Price.Amount, "0.0460000000")

	// Verify ECS Ephemeral Storage omits OS/arch dimensions.
	ecsStorage := findRecord(t, records, func(r catalog.PricingRecord) bool {
		return r.SKU == "7KPDPTDSCT4J3Z64"
	})
	assertEqual(t, "Storage PricingDimension", ecsStorage.PricingDimension, "ephemeral_storage")
	assertEqual(t, "Storage BillingUnit", ecsStorage.BillingUnit, "GB-hour")
	assertEqual(t, "Storage Price.Amount", ecsStorage.Price.Amount, "0.0001110000")
	if _, ok := ecsStorage.Dimensions["operating_system"]; ok {
		t.Error("ephemeral_storage should not fabricate operating_system")
	}

	// Verify EKS Fargate vCPU On-Demand in us-east-1.
	eksVCPU := findRecord(t, records, func(r catalog.PricingRecord) bool {
		return r.SKU == "3JPC5EER47BUUFC6"
	})
	assertEqual(t, "EKS orchestrator", eksVCPU.Dimensions["orchestrator"], "eks")
	assertEqual(t, "EKS Source.URL", eksVCPU.Source.URL, DefaultEKSSourceURL)
	assertEqual(t, "EKS service_code", eksVCPU.Attributes["service_code"], "AmazonEKS")

	// Verify Spot x86 vCPU in us-east-1.
	spotVCPU := findRecord(t, records, func(r catalog.PricingRecord) bool {
		return r.SKU == "4d839978-567c-49d7-876c-13043e5429ff"
	})
	assertEqual(t, "Spot PurchaseModel", spotVCPU.PurchaseModel, "spot")
	assertEqual(t, "Spot PricingDimension", spotVCPU.PricingDimension, "vcpu")
	assertEqual(t, "Spot BillingUnit", spotVCPU.BillingUnit, "vcpu-hour")
	assertEqual(t, "Spot cpu_architecture", spotVCPU.Dimensions["cpu_architecture"], "x86_64")
	assertEqual(t, "Spot Source.Type", spotVCPU.Source.Type, "aws_fargate_spot_prices")
	assertEqual(t, "Spot Price.Amount", spotVCPU.Price.Amount, "0.01299123")

	// Verify Spot scientific notation prices normalize cleanly without float rounding.
	spotSci1 := findRecord(t, records, func(r catalog.PricingRecord) bool {
		return r.Region == "ap-south-2" && r.PurchaseModel == "spot"
	})
	assertEqual(t, "ap-south-2 ARM-GB-Hours", spotSci1.Price.Amount, "0.000783")
	assertEqual(t, "ap-south-2 cpu_architecture", spotSci1.Dimensions["cpu_architecture"], "arm64")
	assertEqual(t, "ap-south-2 BillingUnit", spotSci1.BillingUnit, "GB-hour")

	spotSci2 := findRecord(t, records, func(r catalog.PricingRecord) bool {
		return r.Region == "ap-south-1" && r.PurchaseModel == "spot"
	})
	assertEqual(t, "ap-south-1 ARM-GB-Hours", spotSci2.Price.Amount, "0.00080398")
}

func TestLiveHTTPTransport(t *testing.T) {
	ecsData := loadFixture(t, "ecs_offer.json")
	eksData := loadFixture(t, "eks_offer.json")
	spotData := loadFixture(t, "spot_prices.json")

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/ecs.json":
			_, _ = w.Write(ecsData)
		case "/eks.json":
			_, _ = w.Write(eksData)
		case "/spot.json":
			_, _ = w.Write(spotData)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	liveConn := NewLive(
		WithHTTPClient(srv.Client()),
		WithECSSourceURL(srv.URL+"/ecs.json"),
		WithEKSSourceURL(srv.URL+"/eks.json"),
		WithSpotSourceURL(srv.URL+"/spot.json"),
	)
	httpRecords, err := liveConn.Fetch(context.Background())
	if err != nil {
		t.Fatalf("HTTP Fetch: %v", err)
	}

	readerRecords, err := newCombinedFixtureConnector(t).Fetch(context.Background())
	if err != nil {
		t.Fatalf("reader Fetch: %v", err)
	}

	if len(httpRecords) != len(readerRecords) {
		t.Fatalf("record count mismatch: http=%d reader=%d", len(httpRecords), len(readerRecords))
	}

	for i := range httpRecords {
		if httpRecords[i].SKU != readerRecords[i].SKU ||
			httpRecords[i].Price != readerRecords[i].Price ||
			httpRecords[i].PurchaseModel != readerRecords[i].PurchaseModel {
			t.Fatalf("record %d mismatch: http=%+v reader=%+v", i, httpRecords[i], readerRecords[i])
		}
	}
}

func TestHTTPErrorsAndContextCancellation(t *testing.T) {
	t.Run("non-2xx status", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.Error(w, "upstream error", http.StatusServiceUnavailable)
		}))
		defer srv.Close()

		conn := NewLive(
			WithHTTPClient(srv.Client()),
			WithECSSourceURL(srv.URL+"/ecs.json"),
			WithEKSSourceURL(""),
			WithSpotSourceURL(""),
		)
		_, err := conn.Fetch(context.Background())
		if err == nil {
			t.Fatal("expected error for HTTP 503")
		}
		var srcErr *connector.SourceError
		if !errors.As(err, &srcErr) {
			t.Errorf("expected *connector.SourceError, got %T", err)
		}
	})

	t.Run("cancelled context", func(t *testing.T) {
		ctx, cancel := context.WithCancel(context.Background())
		cancel()

		conn := newCombinedFixtureConnector(t)
		if _, err := conn.Fetch(ctx); err == nil {
			t.Fatal("expected error for cancelled context")
		}
	})

	t.Run("no sources configured", func(t *testing.T) {
		conn := NewLive(
			WithECSSourceURL(""),
			WithEKSSourceURL(""),
			WithSpotSourceURL(""),
		)
		if _, err := conn.Fetch(context.Background()); err == nil {
			t.Fatal("expected error when no sources are configured")
		}
	})

	t.Run("nil single reader", func(t *testing.T) {
		conn := New(nil)
		if _, err := conn.Fetch(context.Background()); err == nil {
			t.Fatal("expected error when single reader is nil")
		}
	})
}

func TestEvaluationRunnerIntegration(t *testing.T) {
	suite := &cases.Suite{
		Version: 1,
		Task:    "aws-fargate",
		Cases: []*cases.Case{
			{
				ID:       "ecs-offer",
				Category: "on_demand",
				Input:    &cases.Input{Fixture: "ecs_offer.json"},
				Expect: &cases.Expectations{
					Deterministic: true,
					Records: []*cases.RecordExpectation{
						{
							Match: &cases.FieldMatchers{
								SKU:    "exact",
								Region: "exact",
							},
							Values: &cases.RecordValues{
								Provider:         "aws",
								SKU:              "8CESGAFWKAJ98PME",
								Region:           "us-east-1",
								PurchaseModel:    "on_demand",
								BillingUnit:      "vcpu-hour",
								PricingDimension: "vcpu",
							},
							Price: &cases.PriceValue{Amount: "0.0404800000", Currency: "USD"},
						},
					},
				},
			},
			{
				ID:       "spot-feed",
				Category: "spot",
				Input:    &cases.Input{Fixture: "spot_prices.json"},
				Expect: &cases.Expectations{
					Deterministic: true,
					Records: []*cases.RecordExpectation{
						{
							Match: &cases.FieldMatchers{
								SKU:    "exact",
								Region: "exact",
							},
							Values: &cases.RecordValues{
								Provider:         "aws",
								SKU:              "acec1954-4c22-457d-8911-59dd466a6d6f",
								Region:           "ap-south-2",
								PurchaseModel:    "spot",
								BillingUnit:      "GB-hour",
								PricingDimension: "memory",
							},
							Price: &cases.PriceValue{Amount: "0.000783", Currency: "USD"},
						},
					},
				},
			},
		},
	}

	results, err := runner.RunSuite(
		context.Background(),
		suite,
		"testdata",
		func(r io.Reader) connector.Connector { return New(r) },
		pipeline.BuildOptions{Version: "test", GeneratedAt: time.Unix(0, 0).UTC()},
	)
	if err != nil {
		t.Fatalf("runner.RunSuite: %v", err)
	}
	for _, res := range results {
		if !res.Passed {
			t.Errorf("evaluation case %s failed: %v", res.CaseID, res.Error)
		}
	}
}

func TestDeterminismIndependentOfMapOrder(t *testing.T) {
	ecsRaw := loadFixture(t, "ecs_offer.json")

	// Decode and re-encode with Go maps so JSON object key order is randomized across runs.
	var doc map[string]any
	if err := json.Unmarshal(ecsRaw, &doc); err != nil {
		t.Fatalf("unmarshal fixture: %v", err)
	}

	var baseline string
	for i := 0; i < 5; i++ {
		remarshaled, err := json.Marshal(doc)
		if err != nil {
			t.Fatalf("marshal %d: %v", i, err)
		}
		snap, err := pipeline.BuildSnapshot(
			context.Background(),
			New(bytes.NewReader(remarshaled)),
			pipeline.BuildOptions{Version: "v1", GeneratedAt: time.Unix(0, 0).UTC()},
		)
		if err != nil {
			t.Fatalf("BuildSnapshot %d: %v", i, err)
		}
		out, err := json.Marshal(snap)
		if err != nil {
			t.Fatalf("marshal snapshot %d: %v", i, err)
		}
		if i == 0 {
			baseline = string(out)
		} else if string(out) != baseline {
			t.Fatalf("snapshot %d differed from baseline", i)
		}
	}
}

func findRecord(t *testing.T, records []catalog.PricingRecord, pred func(catalog.PricingRecord) bool) catalog.PricingRecord {
	t.Helper()
	for _, r := range records {
		if pred(r) {
			return r
		}
	}
	t.Fatal("expected matching record not found")
	return catalog.PricingRecord{}
}

func assertEqual(t *testing.T, field, got, want string) {
	t.Helper()
	if got != want {
		t.Errorf("%s: got %q, want %q", field, got, want)
	}
}
