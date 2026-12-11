package cloudfront_test

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"

	"pricing-catalog/connectors/aws/cloudfront"
	"pricing-catalog/pkg/connector"
	"pricing-catalog/pkg/connector/testkit"
)

func TestConnectorContract(t *testing.T) {
	newConnector := func() connector.Connector {
		data, err := os.ReadFile(filepath.Join("testdata", "source.json"))
		if err != nil {
			t.Fatalf("read fixture: %v", err)
		}

		return cloudfront.New(bytes.NewReader(data))
	}

	records := testkit.AssertConnectorContract(t, newConnector)

	// The fixture holds 11 in-scope SKUs and 3 out-of-scope ones. In-scope SKUs
	// expand to 19 records (7 + 2 + 2 tiers, 8 single prices); nothing may be lost.
	if len(records) != 178 {
		t.Fatalf("expected 178 records, got %d", len(records))
	}

	regions := map[string]bool{}
	var tiered int
	for _, record := range records {
		if record.PurchaseModel != "on_demand" {
			t.Fatalf("purchase model information was lost: %q", record.PurchaseModel)
		}
		if record.Tier != nil {
			tiered++
		}
		regions[record.Region] = true
	}

	// 7 data-transfer tiers + 2 invalidation + 2 function tiers + 2 free allowances.
	if tiered != 78 {
		t.Fatalf("expected 78 records with tier information, got %d", tiered)
	}

	// Edge-location groups, an AWS region and "global" must all stay distinct.
	for _, want := range []string{"united-states", "asia-pacific", "south-africa", "eu-central-1", "ap-northeast-2", "global"} {
		if len(regions) != 24 {
			t.Fatalf("expected 24 distinct regions, got %d: %v", len(regions), regions)
		}
		if !regions[want] {
			t.Fatalf("region %q was lost; got %v", want, regions)
		}
	}
}
