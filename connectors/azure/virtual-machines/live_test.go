package azurevirtualmachines

import (
	"context"
	"os"
	"testing"
	"time"

	"pricing-catalog/pkg/catalog"
)

// TestLiveFetch runs the connector against the real API and validates every
// record. It is skipped unless AZURE_LIVE=1, so the normal test run stays
// offline and deterministic.
func TestLiveFetch(t *testing.T) {
	if os.Getenv("AZURE_LIVE") != "1" {
		t.Skip("set AZURE_LIVE=1 to call the Azure Retail Prices API")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 9*time.Minute)
	defer cancel()

	records, err := NewLive(Config{Regions: []string{"westeurope"}}).Fetch(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := catalog.ValidateRecords(records); err != nil {
		t.Fatal(err)
	}

	models := map[string]int{}
	for _, r := range records {
		models[r.PurchaseModel+"/"+r.Dimensions["deployment"]]++
	}
	t.Logf("records=%d %v", len(records), models)
}
