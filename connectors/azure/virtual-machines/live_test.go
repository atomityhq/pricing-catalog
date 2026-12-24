package azurevirtualmachines

import (
	"context"
	"os"
	"testing"
	"time"
)

// TestLiveFetch calls the real API. It is skipped unless AZURE_LIVE=1, so the
// normal test run stays offline and deterministic.
func TestLiveFetch(t *testing.T) {
	if os.Getenv("AZURE_LIVE") != "1" {
		t.Skip("set AZURE_LIVE=1 to call the Azure Retail Prices API")
	}

	c := newClient()
	c.regions = []string{"westeurope"}
	ctx, cancel := context.WithTimeout(context.Background(), 9*time.Minute)
	defer cancel()

	items, err := c.fetch(ctx)
	if err != nil {
		t.Fatal(err)
	}

	types := map[string]int{}
	units := map[string]int{}
	terms := map[string]int{}
	planTerms := map[string]int{}
	for _, item := range items {
		types[item.Type]++
		units[item.UnitOfMeasure]++
		terms[item.ReservationTerm]++
		for _, plan := range item.SavingsPlan {
			planTerms[plan.Term]++
		}
	}
	t.Logf("items=%d types=%v units=%v reservationTerms=%v savingsPlanTerms=%v",
		len(items), types, units, terms, planTerms)
}
