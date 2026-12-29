package cloudrun

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
)

func newTestConnector(t *testing.T, handler http.HandlerFunc) *Connector {
	t.Helper()
	server := httptest.NewServer(handler)
	t.Cleanup(server.Close)
	c := New(WithAPIKey("test-key"), WithHTTPClient(server.Client()))
	c.catalogURL = server.URL + "/v1/services/152E-C115-5142/skus"
	return c
}

func TestDecodeResponseTrailingData(t *testing.T) {
	const page = `{"skus":[{"skuId":"first"}],"nextPageToken":"next"}`
	for _, tc := range []struct {
		name, suffix string
		wantErr      bool
	}{
		{"end of input", "", false},
		{"whitespace", " \t\r\n", false},
		{"second object", `{"skus":[]}`, true},
		{"extra null", " null", true},
		{"trailing garbage", " broken", true},
		{"truncated second object", `{"skus":`, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := decodeResponse(strings.NewReader(page + tc.suffix))
			if tc.wantErr {
				if err == nil || len(got.SKUs) != 0 || got.NextPageToken != "" {
					t.Fatalf("got %+v, err %v, want error without partial results", got, err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if len(got.SKUs) != 1 || got.SKUs[0].SKUID != "first" || got.NextPageToken != "next" {
				t.Fatalf("unexpected page: %+v", got)
			}
		})
	}
}

func TestFetchSKUsPagination(t *testing.T) {
	const token = "next+/=& page"
	c := newTestConnector(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/v1/services/152E-C115-5142/skus" {
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
		}
		if r.Header.Get("X-Goog-Api-Key") != "test-key" || r.Header.Get("Accept") != "application/json" {
			t.Error("missing or incorrect request headers")
		}
		q := r.URL.Query()
		if q.Get("currencyCode") != "USD" || q.Get("pageSize") != "5000" || q.Has("key") {
			t.Error("incorrect catalog query parameters")
		}
		switch {
		case !q.Has("pageToken"):
			fmt.Fprintf(w, `{"skus":[{"skuId":"first"}],"nextPageToken":%q}`, token)
		case q.Get("pageToken") == token:
			fmt.Fprint(w, `{"skus":[{"skuId":"second"},{"skuId":"third"}]}`)
		default:
			t.Error("unexpected page token")
			w.WriteHeader(http.StatusBadRequest)
		}
	})
	items, err := c.fetchSKUs(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if len(items) != 3 || items[0].SKUID != "first" || items[1].SKUID != "second" || items[2].SKUID != "third" {
		t.Fatalf("unexpected page results: %+v", items)
	}
}

func TestFetchSKUsPaginationGuards(t *testing.T) {
	for _, tc := range []struct {
		name    string
		pages   int
		next    func(string) string
		wantErr string
	}{
		{"same token", 2, func(string) string { return "a" }, "repeated pagination token"},
		{"token cycle", 3, func(token string) string {
			if token == "a" {
				return "b"
			}
			return "a"
		}, "repeated pagination token"},
		{"page limit", maxPages, func(token string) string { return token + "x" }, "pagination limit"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls atomic.Int32
			c := newTestConnector(t, func(w http.ResponseWriter, r *http.Request) {
				token := r.URL.Query().Get("pageToken")
				if calls.Add(1) > int32(tc.pages) {
					t.Error("requested a page beyond the limit")
					w.WriteHeader(http.StatusBadRequest)
					return
				}
				fmt.Fprintf(w, `{"skus":[{"skuId":"partial"}],"nextPageToken":%q}`, tc.next(token))
			})
			items, err := c.fetchSKUs(t.Context())
			if got := int(calls.Load()); got != tc.pages {
				t.Errorf("got %d requests, want %d", got, tc.pages)
			}
			if len(items) != 0 || err == nil || !strings.Contains(err.Error(), tc.wantErr) {
				t.Fatalf("got %d SKUs, err %v, want no SKUs and %q", len(items), err, tc.wantErr)
			}
		})
	}
}

func TestFetchSKUsSecondPageError(t *testing.T) {
	for _, status := range []int{http.StatusForbidden, http.StatusTooManyRequests, http.StatusInternalServerError} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			c := newTestConnector(t, func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Query().Get("pageToken") == "" {
					fmt.Fprint(w, `{"skus":[{"skuId":"partial"}],"nextPageToken":"next"}`)
					return
				}
				http.Error(w, "failed", status)
			})
			items, err := c.fetchSKUs(t.Context())
			if len(items) != 0 || err == nil || !strings.Contains(err.Error(), strconv.Itoa(status)) {
				t.Fatalf("got %d SKUs, err %v, want no SKUs and HTTP %d", len(items), err, status)
			}
			if strings.Contains(err.Error(), "test-key") {
				t.Error("API key exposed in error")
			}
		})
	}
}

func TestFetchPageErrors(t *testing.T) {
	c := newTestConnector(t, func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, `{"skus":`)
	})
	if _, err := c.fetchPage(t.Context(), ""); err == nil {
		t.Error("expected invalid JSON error")
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := c.fetchPage(ctx, ""); !errors.Is(err, context.Canceled) {
		t.Errorf("got %v, want context.Canceled", err)
	}
	c.catalogURL = "://invalid"
	if _, err := c.fetchPage(t.Context(), ""); err == nil {
		t.Error("expected invalid URL error")
	}
}
