package efs

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"strings"
	"testing"
	"testing/iotest"

	"pricing-catalog/pkg/connector"
	"pricing-catalog/pkg/connector/testkit"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

func fixture(t *testing.T, name string) []byte {
	t.Helper()
	data, err := os.ReadFile("testdata/" + name + ".json")
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestConnectorContract(t *testing.T) {
	data := fixture(t, "global")
	transport := roundTripFunc(func(req *http.Request) (*http.Response, error) {
		if req.Method != http.MethodGet || req.URL.String() != "https://pricing.us-east-1.amazonaws.com/offers/v1.0/aws/AmazonEFS/current/index.json" {
			t.Fatalf("unexpected offer request: %s %s", req.Method, req.URL)
		}
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(bytes.NewReader(data))}, nil
	})
	records := testkit.AssertConnectorContract(t, func() connector.Connector {
		return New(&http.Client{Transport: transport})
	})
	want := map[string]struct {
		region, storageClass, throughputClass, unit, amount string
	}{
		"YFV3RHAD3CDDP3VE": {"us-east-1", "General Purpose", "", "GB-Mo", "0.3000000000"},
		"WDJR7Q9RKV87VCVK": {"eu-west-1", "General Purpose", "", "GB-Mo", "0.3300000000"},
		"UZ53M743SDA37R4M": {"eu-west-1", "One Zone-General Purpose", "", "GB-Mo", "0.1760000000"},
		"473BGTKYR4VW7PZK": {"eu-west-1", "Archive", "", "GB-Mo", "0.0080000000"},
		"WXVH6VK5KXRPNHEM": {"eu-west-1", "", "Included", "MiBps-Mo", "0.0000000000"},
		"RV8CCARWJQXREPT4": {"eu-west-1", "", "Provisioned", "MiBps-Mo", "6.6000000000"},
	}
	for _, r := range records {
		w, ok := want[r.SKU]
		if !ok {
			t.Fatalf("unexpected SKU %s", r.SKU)
		}
		if r.Region != w.region || r.Dimensions["storageClass"] != w.storageClass ||
			r.Dimensions["throughputClass"] != w.throughputClass || r.BillingUnit != w.unit ||
			r.Price.Amount != w.amount || r.Price.Currency != "USD" {
			t.Errorf("incorrect price or dimensions for %s: %+v", r.SKU, r)
		}
		delete(want, r.SKU)
	}
	if len(want) != 0 {
		t.Errorf("missing SKUs: %v", want)
	}
}

func TestFetchErrors(t *testing.T) {
	data := string(fixture(t, "us-east-1"))
	replace := func(old, new string) string {
		t.Helper()
		if !strings.Contains(data, old) {
			t.Fatalf("fixture missing %q", old)
		}
		return strings.Replace(data, old, new, 1)
	}
	for _, tc := range []struct {
		name    string
		status  int
		body    string
		message string
	}{
		{"unavailable", 503, "", "HTTP 503"},
		{"partial response", 206, data, "HTTP 206"},
		{"truncated JSON", 200, data[:len(data)/2], "decode EFS offer"},
		{"empty offer", 200, `{"formatVersion":"v1.0","version":"1","offerCode":"AmazonEFS"}`, "matching EFS products"},
		{"missing product", 200, replace(`"YFV3RHAD3CDDP3VE":`, `"absent":`), "mismatched SKU or missing terms"},
		{"rate under wrong SKU", 200, strings.ReplaceAll(data, "YFV3RHAD3CDDP3VE.JRTCKXETXF.6YS6EN2CT7", "7F9VB2J3A3KYG3NW.JRTCKXETXF.6YS6EN2CT7"), "invalid rate code"},
		{"missing price", 200, replace(`"USD": "0.3000000000"`, ""), "expected a USD price"},
		{"invalid price", 200, replace(`"0.3000000000"`, `"invalid"`), "price.amount"},
		{"unsupported purchase model", 200, replace(`"OnDemand":`, `"Reserved":`), "matching EFS products"},
		{"invalid tier", 200, replace(`"endRange": "Inf"`, `"endRange": "0"`), "endRange must exceed"},
		{"restricted rate", 200, replace(`"appliesTo": []`, `"appliesTo": ["another-sku"]`), "appliesTo"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := New(&http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
				return &http.Response{StatusCode: tc.status, Body: io.NopCloser(strings.NewReader(tc.body))}, nil
			})})
			records, err := c.Fetch(t.Context())
			if records != nil || err == nil || !strings.Contains(err.Error(), tc.message) {
				t.Fatalf("got %d records and error %v, want failure containing %q", len(records), err, tc.message)
			}
		})
	}
}

func TestFetchReadError(t *testing.T) {
	readErr := errors.New("connection interrupted")
	c := New(&http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(iotest.ErrReader(readErr))}, nil
	})})
	records, err := c.Fetch(t.Context())
	if records != nil || !errors.Is(err, readErr) {
		t.Fatalf("got %d records and error %v, want read error", len(records), err)
	}
}

func TestFetchCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	c := New(&http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		cancel()
		return nil, req.Context().Err()
	})})
	records, err := c.Fetch(ctx)
	if records != nil || !errors.Is(err, context.Canceled) {
		t.Fatalf("got %d records and error %v, want cancellation", len(records), err)
	}
}
