package cloudrun

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"strings"
	"testing"

	"pricing-catalog/pkg/connector"
	"pricing-catalog/pkg/connector/testkit"
)

func TestNewConnector(t *testing.T) {
	t.Setenv("GCP_API_KEY", "env-key")
	c := New(WithHTTPClient(nil))
	if c.Name() != "gcp-cloud-run" || c.catalogURL != "https://cloudbilling.googleapis.com/v1/services/152E-C115-5142/skus" {
		t.Fatalf("unexpected connector %q at %q", c.Name(), c.catalogURL)
	}
	if c.httpClient == nil || c.httpClient.Timeout <= 0 || c.apiKey != "env-key" {
		t.Fatal("expected a default HTTP client with a timeout and the key from the environment")
	}
	client := &http.Client{}
	c = New(WithHTTPClient(client), WithAPIKey("override"))
	if c.httpClient != client || c.apiKey != "override" {
		t.Fatal("explicit options did not override defaults")
	}
}

func TestConnectorContract(t *testing.T) {
	t.Setenv("GCP_API_KEY", "")
	data, err := os.ReadFile("testdata/source.json")
	if err != nil {
		t.Fatal(err)
	}
	records := testkit.AssertConnectorContract(t, func() connector.Connector {
		return New(WithReader(bytes.NewReader(data)))
	})
	if len(records) != 1147 {
		t.Fatalf("got %d records, want 1147", len(records))
	}
}

func TestFetchHTTPAndReader(t *testing.T) {
	requests := fixtureSKU(t, "2DA5-55D3-E679")
	job := fixtureSKU(t, "0011-69F5-3E19")
	c := newTestConnector(t, func(w http.ResponseWriter, r *http.Request) {
		if err := json.NewEncoder(w).Encode(apiResponse{SKUs: []sku{requests}}); err != nil {
			t.Error(err)
		}
	})
	records, err := c.Fetch(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if len(records) != 2 || records[0].SKU != requests.SKUID || records[1].Price.Amount != "0.0000004" {
		t.Fatalf("unexpected HTTP records: %+v", records)
	}

	// An explicit reader takes precedence even if an API key is configured.
	data, err := json.Marshal(apiResponse{SKUs: []sku{job}})
	if err != nil {
		t.Fatal(err)
	}
	WithReader(bytes.NewReader(data))(c)
	records, err = c.Fetch(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if len(records) != 1 || records[0].SKU != job.SKUID {
		t.Fatalf("unexpected reader records: %+v", records)
	}
}

func TestFetchErrors(t *testing.T) {
	t.Setenv("GCP_API_KEY", "")
	for _, tc := range []struct {
		name, input, wantErr string
	}{
		{"missing source", "", "GCP_API_KEY"},
		{"malformed JSON", `{"skus":`, "decode SKU data"},
		{"incomplete export", `{"skus":[],"nextPageToken":"more"}`, "incomplete SKU data"},
		{"invalid SKU", `{"skus":[{"skuId":"bad-id"}]}`, "bad-id"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := New()
			c.catalogURL = "://no-network"
			if tc.input != "" {
				WithReader(strings.NewReader(tc.input))(c)
			}
			got, err := c.Fetch(t.Context())
			if len(got) != 0 || err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("got %d records, err %v, want no records and %q", len(got), err, tc.wantErr)
			}
		})
	}
}

func TestFetchCanceled(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	input := strings.NewReader(`{"skus":[]}`)
	c := New(WithReader(input))
	if _, err := c.Fetch(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("got %v, want context.Canceled", err)
	}
	if input.Len() != int(input.Size()) {
		t.Error("canceled fetch consumed its reader")
	}
}
