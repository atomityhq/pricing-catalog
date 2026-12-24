package azuremanagedredis

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"pricing-catalog/pkg/catalog"
	"pricing-catalog/pkg/connector"
	"pricing-catalog/pkg/connector/testkit"
)

func fixture(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile("testdata/" + name + ".json")
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func server(t *testing.T, h http.HandlerFunc) *httptest.Server {
	s := httptest.NewServer(h)
	t.Cleanup(s.Close)
	return s
}

func TestContract(t *testing.T) {
	first, last := fixture(t, "first"), fixture(t, "last")
	s := server(t, func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/":
			if r.URL.Query().Get("$filter") != "contains(productName, 'Managed Redis')" {
				t.Error(r.URL)
			}
			fmt.Fprint(w, strings.Replace(first, "NEXT", "http://"+r.Host+"/last", 1))
		case "/last":
			fmt.Fprint(w, last)
		default:
			http.NotFound(w, r)
		}
	})
	records := testkit.AssertConnectorContract(t, func() connector.Connector { return New(s.Client(), s.URL) })

	assertOffers(t, records, map[string]expectedOffer{
		"DZH318Z0LKL8/00HB": {
			amount: "0.177", currency: "USD", region: "koreacentral", size: "X1",
			productID: "DZH318Z0LKL8", meterID: "0007ad0a-0c37-594e-985a-93bc751daeff",
			tier: "compute_optimized", model: "on_demand", unit: "hour", start: "2025-06-01T00:00:00Z",
		},
		"DZH318Z0LKL8/01H2": {
			amount: "1008.0", currency: "USD", region: "koreacentral", size: "X1",
			productID: "DZH318Z0LKL8", meterID: "0007ad0a-0c37-594e-985a-93bc751daeff",
			tier: "compute_optimized", model: "reserved", unit: "1-year", term: "1_year", start: "2025-10-01T00:00:00Z",
		},
		"DZH318Z0LKL8/01GM": {
			amount: "2093.0", currency: "USD", region: "koreacentral", size: "X1",
			productID: "DZH318Z0LKL8", meterID: "0007ad0a-0c37-594e-985a-93bc751daeff",
			tier: "compute_optimized", model: "reserved", unit: "3-year", term: "3_year", start: "2025-10-01T00:00:00Z",
		},
		"DZH318Z08MJT/0041": {
			amount: "0.016", currency: "USD", region: "eastus", size: "B0",
			productID: "DZH318Z08MJT", meterID: "3ee39494-18d9-5c21-847b-686edb92710c",
			tier: "balanced", model: "on_demand", unit: "hour", start: "2025-06-01T00:00:00Z",
		},
		"DZH318Z0CSLD/007K": {
			amount: "0.216", currency: "USD", region: "eastus", size: "M10",
			productID: "DZH318Z0CSLD", meterID: "40cb6a35-94af-5d34-8312-da0bc5a67894",
			tier: "memory_optimized", model: "on_demand", unit: "hour", start: "2025-06-01T00:00:00Z",
		},
		"DZH318Z0LKKN/0023": {
			amount: "1.56", currency: "USD", region: "eastus", size: "A250",
			productID: "DZH318Z0LKKN", meterID: "9bb2d0d9-834e-52d2-b3f5-a81265bfacdf",
			tier: "flash_optimized", model: "on_demand", unit: "hour", start: "2025-05-01T00:00:00Z",
		},
	})
}

type expectedOffer struct {
	amount, currency, region, size string
	productID, meterID             string
	tier, model, unit, term, start string
}

// All fixture offers are open-ended and priced per node.
func assertOffers(t *testing.T, records []catalog.PricingRecord, expected map[string]expectedOffer) {
	t.Helper()
	if len(records) != len(expected) {
		t.Fatalf("got %d offers, want %d", len(records), len(expected))
	}
	for _, r := range records {
		want, ok := expected[r.SKU]
		if !ok {
			t.Errorf("unexpected or repeated SKU %q", r.SKU)
			continue
		}
		delete(expected, r.SKU)
		if r.ProviderSKUID != r.SKU || r.Dimensions["pricing_scope"] != "per_node" || r.EffectiveTo != nil {
			t.Errorf("%s: unexpected identity, scope or end date: %+v", r.SKU, r)
		}
		if want.model == "reserved" && r.Attributes["price_basis"] != "total_for_term" {
			t.Errorf("%s: missing commitment price basis", r.SKU)
		}
		got := expectedOffer{
			amount: r.Price.Amount, currency: r.Price.Currency, region: r.Region, size: r.Dimensions["instance_size"],
			productID: r.ProviderProductID, meterID: r.Dimensions["meter_id"],
			tier: r.Dimensions["performance_tier"], model: r.PurchaseModel, unit: r.BillingUnit, term: r.Dimensions["commitment_term"],
		}
		if r.EffectiveFrom != nil {
			got.start = r.EffectiveFrom.Format(time.RFC3339Nano)
		}
		if got != want {
			t.Errorf("%s: got %+v, want %+v", r.SKU, got, want)
		}
	}
	if len(expected) > 0 {
		t.Errorf("missing offers: %v", expected)
	}
}

func fetchBody(t *testing.T, body string) ([]catalog.PricingRecord, error) {
	s := server(t, func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, body) })
	return New(nil, s.URL).Fetch(t.Context())
}

func TestCurrency(t *testing.T) {
	eur := fixture(t, "eur")
	rs, err := fetchBody(t, eur)
	if err != nil {
		t.Fatal(err)
	}
	assertOffers(t, rs, map[string]expectedOffer{
		"DZH318Z0LKL8/00HB": {
			amount: "0.1613", currency: "EUR", region: "koreacentral", size: "X1",
			productID: "DZH318Z0LKL8", meterID: "0007ad0a-0c37-594e-985a-93bc751daeff",
			tier: "compute_optimized", model: "on_demand", unit: "hour", start: "2025-06-01T00:00:00Z",
		},
	})

	usd, err := decodePage(strings.NewReader(fixture(t, "first")))
	if err != nil {
		t.Fatal(err)
	}
	r, err := normalize(*usd.Items[0], SourceURL)
	if err != nil || catalog.RecordKey(r) == catalog.RecordKey(rs[0]) {
		t.Fatal("currency collision", err)
	}
}

func TestOrderAndDuplicates(t *testing.T) {
	p, err := decodePage(strings.NewReader(fixture(t, "last")))
	if err != nil {
		t.Fatal(err)
	}
	var reversed atomic.Bool
	s := server(t, func(w http.ResponseWriter, r *http.Request) {
		page := *p
		page.Items = slices.Clone(p.Items)
		if reversed.Load() {
			slices.Reverse(page.Items)
		}
		json.NewEncoder(w).Encode(page)
	})
	c := New(nil, s.URL)
	a, err := c.Fetch(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	reversed.Store(true)
	b, err := c.Fetch(t.Context())
	if err != nil || !reflect.DeepEqual(a, b) {
		t.Fatal("order changed", err)
	}
	dup := *p
	dup.Items = append(slices.Clone(p.Items), p.Items[0])
	body, _ := json.Marshal(dup)
	requireFailure(t, string(body), "duplicate")
}

func requireFailure(t *testing.T, body, why string) {
	t.Helper()
	rs, err := fetchBody(t, body)
	var source *connector.SourceError
	if rs != nil || !errors.As(err, &source) || !strings.Contains(err.Error(), why) {
		t.Fatalf("expected %q, got %d rows, %v", why, len(rs), err)
	}
}

func TestFailures(t *testing.T) {
	last := fixture(t, "last")
	requireFailure(t, `{"Items":[]}`, "empty")
	requireFailure(t, strings.Replace(last, "USD", "EUR", 1), "currency")
	requireFailure(t, strings.Replace(last, "Balanced", "Unknown", 1), "unsupported product")
	requireFailure(t, strings.Replace(last, "Consumption", "Unknown", 1), "unsupported type")
	requireFailure(t, strings.Replace(fixture(t, "first"), "NEXT", "https://example.invalid/page", 1), "cross-origin")
	requireFailure(t, `{"Items":[],"NextPageLink":"//invalid"}`, "NextPageLink")
	for _, url := range []string{"ftp://localhost", "https://user@localhost", "%", "http://localhost?bad=%"} {
		if _, err := New(nil, url).Fetch(t.Context()); err == nil {
			t.Error(url)
		}
	}
	if NewLive().Name() != "azure-managed-redis" {
		t.Fatal("wrong name")
	}
	u, err := pageURL("https://prices.azure.com:443/api/retail/prices")
	if err != nil || u.String() != SourceURL {
		t.Fatal(u, err)
	}
}

func TestLaterPage(t *testing.T) {
	first := fixture(t, "first")
	for _, mode := range []string{"cycle", "bad json", "HTTP 400", "mixed currency"} {
		t.Run(mode, func(t *testing.T) {
			eur := fixture(t, "eur")
			var n atomic.Int32
			s := server(t, func(w http.ResponseWriter, r *http.Request) {
				if n.Add(1) > 2 {
					t.Error("unexpected request")
					w.WriteHeader(400)
					return
				}
				if r.URL.Path == "/" || mode == "cycle" {
					fmt.Fprint(w, strings.Replace(first, "NEXT", "http://"+r.Host+"/next", 1))
					return
				}
				switch mode {
				case "bad json":
					fmt.Fprint(w, "{")
				case "HTTP 400":
					w.WriteHeader(400)
				case "mixed currency":
					fmt.Fprint(w, eur)
				}
			})
			rs, err := New(nil, s.URL).Fetch(t.Context())
			var source *connector.SourceError
			if rs != nil || !errors.As(err, &source) || n.Load() != 2 || mode == "cycle" && !strings.Contains(err.Error(), "cycle") {
				t.Fatal(n.Load(), err)
			}
		})
	}
}

func TestRedirect(t *testing.T) {
	target := server(t, func(http.ResponseWriter, *http.Request) { t.Error("followed redirect") })
	s := server(t, func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, target.URL, 302) })
	if _, err := New(s.Client(), s.URL).Fetch(t.Context()); err == nil || !strings.Contains(err.Error(), "302") {
		t.Fatal(err)
	}
}

func TestRetry(t *testing.T) {
	body := fixture(t, "last")
	for _, tc := range []struct {
		code, failures, calls int
		wait                  string
	}{
		{429, 1, 2, "0"}, {503, 2, 3, "0"}, {500, 3, 3, "0"}, {404, 1, 1, "0"}, {502, 1, 1, "31"},
		{504, 1, 1, "18446744073709551616"},
	} {
		t.Run(fmt.Sprint(tc.code), func(t *testing.T) {
			var n atomic.Int32
			s := server(t, func(w http.ResponseWriter, r *http.Request) {
				if int(n.Add(1)) <= tc.failures {
					w.Header().Set("Retry-After", tc.wait)
					w.WriteHeader(tc.code)
					return
				}
				fmt.Fprint(w, body)
			})
			rs, err := New(nil, s.URL).Fetch(t.Context())
			if int(n.Load()) != tc.calls || (err == nil) != (tc.calls > tc.failures) || err != nil && rs != nil {
				t.Fatal(n.Load(), err)
			}
		})
	}
}
func TestRetryDelay(t *testing.T) {
	now := time.Unix(0, 0).UTC()
	for _, tc := range []struct {
		header string
		want   time.Duration
	}{
		{"0", 0}, {"10", 10 * time.Second}, {"30", 30 * time.Second},
		{"bad", 2 * time.Second},
		{now.Add(5 * time.Second).Format(http.TimeFormat), 5 * time.Second},
		{now.Add(-5 * time.Second).Format(http.TimeFormat), 0},
	} {
		if got := retryDelay(tc.header, 2, now); got != tc.want {
			t.Errorf("Retry-After %q: got %v, want %v", tc.header, got, tc.want)
		}
	}
	if retryDelay("18446744073709551616", 1, now) <= maxWait {
		t.Error("overflow must exceed retry budget")
	}
}

func TestCancel(t *testing.T) {
	for _, mode := range []string{"request", "retry"} {
		t.Run(mode, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			s := server(t, func(w http.ResponseWriter, r *http.Request) {
				if mode == "request" {
					cancel()
					<-r.Context().Done()
					return
				}
				w.Header().Set("Retry-After", "30")
				w.WriteHeader(429)
			})
			client := s.Client()
			if mode == "retry" {
				// Cancel only after the response body has been closed.
				client.Transport = cancelTransport{client.Transport, cancel}
			}
			rs, err := New(client, s.URL).Fetch(ctx)
			if rs != nil || !errors.Is(err, context.Canceled) {
				t.Fatal(err)
			}
		})
	}
}

type cancelTransport struct {
	http.RoundTripper
	cancel context.CancelFunc
}

func (c cancelTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	resp, err := c.RoundTripper.RoundTrip(r)
	if err == nil {
		resp.Body = cancelBody{resp.Body, c.cancel}
	}
	return resp, err
}

type cancelBody struct {
	io.ReadCloser
	cancel context.CancelFunc
}

func (b cancelBody) Close() error {
	defer b.cancel()
	return b.ReadCloser.Close()
}

func TestRequestedCurrency(t *testing.T) {
	body := fixture(t, "eur")
	s := server(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("currencyCode") == "" {
			t.Error("missing currency query")
		}
		fmt.Fprint(w, body)
	})
	if _, err := New(nil, s.URL+"?currencyCode='EUR'").Fetch(t.Context()); err != nil {
		t.Fatal(err)
	}
	if _, err := New(nil, s.URL+"?currencyCode=USD").Fetch(t.Context()); err == nil {
		t.Fatal("accepted wrong currency")
	}
}

func TestPaginationLimit(t *testing.T) {
	first := fixture(t, "first")
	for _, endAtLimit := range []bool{false, true} {
		t.Run(fmt.Sprintf("endAtLimit=%t", endAtLimit), func(t *testing.T) {
			const limit = 3
			var requests atomic.Int32
			s := server(t, func(w http.ResponseWriter, r *http.Request) {
				n := requests.Add(1)
				if n > limit {
					t.Error("fetched beyond limit")
					w.WriteHeader(400)
					return
				}
				next := fmt.Sprintf("http://%s/page/%d", r.Host, n+1)
				switch {
				case n == 1:
					fmt.Fprint(w, strings.Replace(first, "NEXT", next, 1))
				case endAtLimit && n == limit:
					fmt.Fprint(w, `{"Items":[],"NextPageLink":null}`)
				default:
					fmt.Fprintf(w, `{"Items":[],"NextPageLink":%q}`, next)
				}
			})
			c := New(nil, s.URL)
			if c.pageLimit != 1000 {
				t.Fatalf("default limit %d", c.pageLimit)
			}
			c.pageLimit = limit
			rs, err := c.Fetch(t.Context())
			if requests.Load() != limit {
				t.Fatalf("got %d requests", requests.Load())
			}
			if endAtLimit {
				if err != nil || len(rs) != 3 {
					t.Fatalf("at limit: got %d offers, %v", len(rs), err)
				}
				return
			}
			var source *connector.SourceError
			if rs != nil || !errors.As(err, &source) || !strings.Contains(err.Error(), "limit of 3 pages") {
				t.Fatalf("expected pagination failure without partial results, got %d offers, %v", len(rs), err)
			}
		})
	}
}

func TestCurrencyFromOffersWithoutEnvelope(t *testing.T) {
	body := strings.Replace(fixture(t, "last"), `"BillingCurrency": "USD",`, "", 1)
	rs, err := fetchBody(t, body)
	if err != nil || len(rs) != 3 {
		t.Fatalf("got %d offers, %v", len(rs), err)
	}
	requireFailure(t, strings.Replace(body, `"currencyCode": "USD"`, `"currencyCode": "EUR"`, 1), "currency")
}

func TestBillingCurrencyWithoutOffers(t *testing.T) {
	first := fixture(t, "first")
	page, err := decodePage(strings.NewReader(first))
	if err != nil {
		t.Fatal(err)
	}
	for name, items := range map[string][]*retailPriceItem{
		"empty":    {},
		"excluded": {page.Items[3]},
	} {
		t.Run(name, func(t *testing.T) {
			s := server(t, func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/" {
					fmt.Fprint(w, strings.Replace(first, "NEXT", "http://"+r.Host+"/last", 1))
					return
				}
				json.NewEncoder(w).Encode(retailPricePage{BillingCurrency: "EUR", Items: items})
			})
			rs, err := New(nil, s.URL).Fetch(t.Context())
			var source *connector.SourceError
			if rs != nil || !errors.As(err, &source) || !strings.Contains(err.Error(), "page 2: inconsistent billing currency") {
				t.Fatalf("got %d offers, %v", len(rs), err)
			}
		})
	}
}
