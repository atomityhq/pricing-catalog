// Package azuremanagedredis reads Azure Managed Redis retail node prices.
package azuremanagedredis

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"pricing-catalog/pkg/catalog"
	"pricing-catalog/pkg/connector"
)

const (
	SourceURL   = "https://prices.azure.com/api/retail/prices"
	maxAttempts = 3
	maxWait     = 30 * time.Second
)

type Connector struct {
	client    http.Client
	endpoint  string
	pageLimit int
}

var _ connector.Connector = (*Connector)(nil)

func NewLive() *Connector { return New(nil, SourceURL) }

// New accepts a base endpoint with optional query parameters such as currencyCode.
// The client is copied so redirect and timeout policies stay local to this connector.
func New(client *http.Client, endpoint string) *Connector {
	c := &Connector{endpoint: endpoint, pageLimit: 1000}
	if client != nil {
		c.client = *client
	}
	if c.client.Timeout <= 0 {
		c.client.Timeout = 30 * time.Second
	}
	// Never follow a Location header, even on the original host.
	c.client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return c
}

func (*Connector) Name() string { return "azure-managed-redis" }

func (c *Connector) Fetch(ctx context.Context) ([]catalog.PricingRecord, error) {
	records, err := c.fetch(ctx)
	if err != nil {
		return nil, &connector.SourceError{Connector: c.Name(), Err: err}
	}
	return records, nil
}

// Azure sometimes spells the default HTTPS port explicitly in NextPageLink.
func pageURL(raw string) (*url.URL, error) {
	u, err := url.Parse(raw)
	if err != nil {
		return nil, err
	}
	if (u.Scheme != "https" && u.Scheme != "http") || u.Hostname() == "" || u.User != nil || u.Fragment != "" {
		return nil, fmt.Errorf("invalid page URL %q", raw)
	}
	u.Host = strings.ToLower(u.Host)
	if u.Scheme == "https" && u.Port() == "443" || u.Scheme == "http" && u.Port() == "80" {
		u.Host = strings.TrimSuffix(u.Host, ":"+u.Port())
	}
	return u, nil
}

func initialURL(endpoint string) (*url.URL, string, error) {
	base, err := pageURL(endpoint)
	if err != nil {
		return nil, "", err
	}
	q, err := url.ParseQuery(base.RawQuery)
	if err != nil {
		return nil, "", err
	}
	q.Set("$filter", "contains(productName, 'Managed Redis')")
	base.RawQuery = strings.ReplaceAll(q.Encode(), "+", "%20")
	return base, strings.Trim(q.Get("currencyCode"), "'"), nil
}

// Skip only clearly unrelated products. Unknown Redis offers must fail.
func unrelatedProduct(item *retailPriceItem) bool {
	return item.ServiceName != "" && item.ServiceName != "Redis Cache" &&
		strings.TrimSpace(item.ProductName) != "" &&
		!strings.Contains(strings.ToLower(item.ProductName), "managed redis")
}

func (c *Connector) fetch(ctx context.Context) ([]catalog.PricingRecord, error) {
	base, currency, err := initialURL(c.endpoint)
	if err != nil {
		return nil, err
	}
	seen := make(map[string]bool)
	var records []catalog.PricingRecord

	for next := base.String(); next != ""; {
		if len(seen) >= c.pageLimit {
			return nil, fmt.Errorf("pagination exceeded limit of %d pages", c.pageLimit)
		}
		u, err := pageURL(next)
		if err != nil {
			return nil, fmt.Errorf("NextPageLink: %w", err)
		}
		if u.Scheme != base.Scheme || u.Host != base.Host {
			return nil, fmt.Errorf("cross-origin page %q", next)
		}
		if seen[u.String()] {
			return nil, fmt.Errorf("pagination cycle at %q", next)
		}
		seen[u.String()] = true
		page, err := c.readPage(ctx, u.String())
		if err != nil {
			return nil, fmt.Errorf("page %d: %w", len(seen), err)
		}
		if page.BillingCurrency != "" {
			if currency != "" && page.BillingCurrency != currency {
				return nil, fmt.Errorf("page %d: inconsistent billing currency %q, expected %q", len(seen), page.BillingCurrency, currency)
			}
			currency = page.BillingCurrency
		}
		for i, item := range page.Items {
			if err := ctx.Err(); err != nil {
				return nil, err
			}
			if unrelatedProduct(item) {
				continue
			}
			r, err := normalize(*item, base.String())
			if err != nil {
				return nil, fmt.Errorf("page %d item %d (%s): %w", len(seen), i, item.SKUID, err)
			}
			if currency == "" {
				currency = r.Price.Currency
			}
			if currency != r.Price.Currency {
				return nil, fmt.Errorf("inconsistent currency at SKU %s", item.SKUID)
			}
			records = append(records, r)
		}
		if page.NextPageLink == nil {
			break
		}
		next = *page.NextPageLink
	}
	if len(records) == 0 {
		return nil, fmt.Errorf("empty Managed Redis catalog")
	}
	if err := catalog.ValidateRecords(records); err != nil {
		return nil, err
	}
	// Azure normally gives each offer its own SKU ID.
	slices.SortFunc(records, func(a, b catalog.PricingRecord) int {
		if cmp := strings.Compare(a.SKU, b.SKU); cmp != 0 {
			return cmp
		}
		return strings.Compare(catalog.RecordKey(a), catalog.RecordKey(b))
	})
	return records, ctx.Err()
}

func (c *Connector) readPage(ctx context.Context, address string) (*retailPricePage, error) {
	for attempt := 1; ; attempt++ {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, address, nil)
		if err != nil {
			return nil, err
		}
		req.Header.Set("Accept", "application/json")
		resp, err := c.client.Do(req)
		if err != nil {
			return nil, err
		}
		if resp.StatusCode == http.StatusOK {
			defer resp.Body.Close()
			return decodePage(resp.Body)
		}
		resp.Body.Close()
		switch resp.StatusCode {
		case 429, 500, 502, 503, 504:
			if attempt < maxAttempts {
				delay := retryDelay(resp.Header.Get("Retry-After"), attempt, time.Now())
				if delay > maxWait {
					return nil, fmt.Errorf("HTTP %s: Retry-After exceeds %s", resp.Status, maxWait)
				}
				select {
				case <-ctx.Done():
					return nil, ctx.Err()
				case <-time.After(delay):
					continue
				}
			}
		}
		return nil, fmt.Errorf("HTTP %s after %d attempt(s)", resp.Status, attempt)
	}
}

func retryDelay(value string, attempt int, now time.Time) time.Duration {
	seconds, err := strconv.ParseUint(value, 10, 64)
	if errors.Is(err, strconv.ErrRange) || seconds > uint64(maxWait/time.Second) {
		return maxWait + time.Second
	}
	if err == nil {
		return time.Duration(seconds) * time.Second
	}
	if date, err := http.ParseTime(value); err == nil {
		return max(0, date.Sub(now))
	}
	return time.Second << (attempt - 1)
}
