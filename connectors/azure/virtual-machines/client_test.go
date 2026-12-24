package azurevirtualmachines

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"
)

const onePage = `{"Items":[{"skuId":"A","retailPrice":0.115}],"NextPageLink":null}`

// testClient returns a client pointed at a test server, plus the list of delays
// it would have slept.
func testClient(t *testing.T, handler http.HandlerFunc) (*client, *[]time.Duration) {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)

	var delays []time.Duration
	c := newClient()
	c.endpoint = server.URL
	c.sleep = func(_ context.Context, d time.Duration) error {
		delays = append(delays, d)
		return nil
	}
	return c, &delays
}

func TestFetchFollowsPages(t *testing.T) {
	c, _ := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("$skip") == "" {
			fmt.Fprintf(w, `{"Items":[{"skuId":"A"}],"NextPageLink":"http://%s/?$skip=1"}`, r.Host)
			return
		}
		io.WriteString(w, `{"Items":[{"skuId":"B"}],"NextPageLink":null}`)
	})

	items, err := c.fetch(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 2 || items[0].SKUID != "A" || items[1].SKUID != "B" {
		t.Fatalf("items = %#v", items)
	}
}

func TestFetchQuery(t *testing.T) {
	var filters []string
	c, _ := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if got := q.Get("api-version"); got != apiVersion {
			t.Errorf("api-version = %q", got)
		}
		if got := q.Get("currencyCode"); got != "'EUR'" {
			t.Errorf("currencyCode = %q", got)
		}
		filters = append(filters, q.Get("$filter"))
		io.WriteString(w, onePage)
	})
	c.currency = "EUR"
	c.regions = []string{"westeurope", "eastus"}

	items, err := c.fetch(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"serviceName eq 'Virtual Machines' and armRegionName eq 'westeurope'",
		"serviceName eq 'Virtual Machines' and armRegionName eq 'eastus'",
	}
	if !slices.Equal(filters, want) || len(items) != 2 {
		t.Fatalf("filters = %q, items = %d", filters, len(items))
	}
}

func TestFetchKeepsExactPriceText(t *testing.T) {
	c, _ := testClient(t, func(w http.ResponseWriter, _ *http.Request) {
		io.WriteString(w, `{"Items":[{"retailPrice":133.4710}]}`)
	})

	items, err := c.fetch(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if got := items[0].RetailPrice.String(); got != "133.4710" {
		t.Fatalf("retailPrice = %q", got)
	}
}

func TestFetchWaitsAsLongAsTheServerAsks(t *testing.T) {
	calls := 0
	c, delays := testClient(t, func(w http.ResponseWriter, _ *http.Request) {
		calls++
		if calls == 1 {
			w.Header().Set(retryAfterHeader, "60")
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		io.WriteString(w, onePage)
	})

	if _, err := c.fetch(context.Background()); err != nil {
		t.Fatal(err)
	}
	if want := []time.Duration{time.Minute}; !slices.Equal(*delays, want) {
		t.Fatalf("delays = %v, want %v", *delays, want)
	}
}

func TestFetchGivesUpWithExponentialBackoff(t *testing.T) {
	calls := 0
	c, delays := testClient(t, func(w http.ResponseWriter, _ *http.Request) {
		calls++
		w.WriteHeader(http.StatusServiceUnavailable)
	})

	if _, err := c.fetch(context.Background()); err == nil {
		t.Fatal("expected an error")
	}
	want := []time.Duration{2 * time.Second, 4 * time.Second, 8 * time.Second, 16 * time.Second, 32 * time.Second}
	if calls != maxAttempts || !slices.Equal(*delays, want) {
		t.Fatalf("calls = %d, delays = %v", calls, *delays)
	}
}

func TestFetchRetriesTruncatedBody(t *testing.T) {
	calls := 0
	c, _ := testClient(t, func(w http.ResponseWriter, _ *http.Request) {
		calls++
		if calls == 1 {
			// Promise more bytes than are sent.
			w.Header().Set("Content-Length", "1000")
			io.WriteString(w, `{"Items":[`)
			return
		}
		io.WriteString(w, onePage)
	})

	if _, err := c.fetch(context.Background()); err != nil {
		t.Fatal(err)
	}
	if calls != 2 {
		t.Fatalf("calls = %d, want 2", calls)
	}
}

func TestFetchDoesNotRetryPermanentFailures(t *testing.T) {
	tests := map[string]struct {
		status int
		body   string
		want   string
	}{
		"bad request":   {http.StatusBadRequest, "", "HTTP 400"},
		"invalid JSON":  {http.StatusOK, "<html>", "decode"},
		"missing Items": {http.StatusOK, `{}`, "Items"},
		"no results":    {http.StatusOK, `{"Items":[]}`, "no Virtual Machines prices"},
		"foreign link":  {http.StatusOK, `{"Items":[],"NextPageLink":"https://example.com/"}`, "leaves"},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			calls := 0
			c, _ := testClient(t, func(w http.ResponseWriter, _ *http.Request) {
				calls++
				w.WriteHeader(tt.status)
				io.WriteString(w, tt.body)
			})

			items, err := c.fetch(context.Background())
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("err = %v, want it to contain %q", err, tt.want)
			}
			if items != nil || calls != 1 {
				t.Fatalf("items = %v, calls = %d", items, calls)
			}
		})
	}
}

func TestFetchDetectsPaginationLoop(t *testing.T) {
	c, _ := testClient(t, func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintf(w, `{"Items":[{}],"NextPageLink":"http://%s/again"}`, r.Host)
	})

	if _, err := c.fetch(context.Background()); err == nil || !strings.Contains(err.Error(), "loop") {
		t.Fatalf("err = %v, want a pagination loop error", err)
	}
}

func TestFetchStopsWhenCancelled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	c, _ := testClient(t, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusTooManyRequests)
	})
	c.sleep = func(ctx context.Context, d time.Duration) error {
		cancel()
		return sleepContext(ctx, d)
	}

	if _, err := c.fetch(ctx); !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
}

func TestFetchRejectsUnsafeConfiguration(t *testing.T) {
	for _, c := range []*client{
		{currency: "usd"},
		{currency: "USD", regions: []string{"eastus' or '1' eq '1"}},
	} {
		if _, err := c.fetch(context.Background()); err == nil {
			t.Errorf("expected an error for %q %q", c.currency, c.regions)
		}
	}
}

func TestSameOriginAcceptsExplicitDefaultPort(t *testing.T) {
	first, err := newClient().queryURL("")
	if err != nil {
		t.Fatal(err)
	}
	if err := sameOrigin(first, "https://prices.azure.com:443/api/retail/prices?$skip=1000"); err != nil {
		t.Fatal(err)
	}
}

func TestRetryDelayIsCapped(t *testing.T) {
	if got := retryDelay(1, time.Hour); got != maxRetryWait {
		t.Fatalf("delay = %v, want %v", got, maxRetryWait)
	}
}
