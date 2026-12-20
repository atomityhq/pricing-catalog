package files

import (
	"context"
	"os"
	"testing"
	"time"

	"pricing-catalog/pkg/catalog"
)

func TestLiveAzureFiles(t *testing.T) {
	if os.Getenv("AZURE_FILES_LIVE") != "1" {
		t.Skip("live Azure test disabled")
	}

	ctx, cancel := context.WithTimeout(
		context.Background(), 20*time.Minute,
	)
	defer cancel()

	c := New()
	records, err := c.Fetch(ctx)
	if err != nil {
		t.Fatal(err)
	}

	if len(records) == 0 {
		t.Fatal("no pricing records returned")
	}

	if err := catalog.ValidateRecords(records); err != nil {
		t.Fatal(err)
	}

	t.Logf("Validated %d live Azure Files records", len(records))
}
