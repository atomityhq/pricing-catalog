package azurevirtualmachines

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const (
	// sourceURL is the Azure Retail Prices API endpoint.
	sourceURL = "https://prices.azure.com/api/retail/prices"
	// apiVersion is a preview version because stable responses omit savings
	// plan prices.
	apiVersion = "2023-01-01-preview"

	defaultCurrency = "USD"
	requestTimeout  = time.Minute
	maxAttempts     = 6
	baseRetryWait   = 2 * time.Second
	maxRetryWait    = 2 * time.Minute
	// maxPageBytes is far above the size of a full 1000-item page.
	maxPageBytes = 16 << 20

	// retryAfterHeader is the header Azure uses to say how many seconds a
	// throttled caller must wait.
	retryAfterHeader = "x-ms-ratelimit-retailprices-retry-after"
)

var (
	// Values placed in the OData query are restricted to these shapes, so
	// configuration can never change the meaning of the filter.
	regionPattern   = regexp.MustCompile(`^[a-z0-9]+$`)
	currencyPattern = regexp.MustCompile(`^[A-Z]{3}$`)
)

// client downloads Virtual Machines rows from the Retail Prices API.
type client struct {
	endpoint   string
	httpClient *http.Client
	currency   string
	// regions limits the download to these ARM region names. Empty means all.
	regions []string
	// sleep waits between retries. Tests replace it to avoid real delays.
	sleep func(context.Context, time.Duration) error
}

func newClient() *client {
	return &client{
		endpoint:   sourceURL,
		httpClient: &http.Client{Timeout: requestTimeout},
		currency:   defaultCurrency,
		sleep:      sleepContext,
	}
}

// fetch returns every matching row. It returns either the complete result or an
// error, never a partial list.
func (c *client) fetch(ctx context.Context) ([]priceItem, error) {
	if !currencyPattern.MatchString(c.currency) {
		return nil, fmt.Errorf("invalid currency %q", c.currency)
	}
	for _, region := range c.regions {
		if !regionPattern.MatchString(region) {
			return nil, fmt.Errorf("invalid region %q", region)
		}
	}

	if len(c.regions) == 0 {
		return c.fetchRegion(ctx, "")
	}

	var items []priceItem
	for _, region := range c.regions {
		regionItems, err := c.fetchRegion(ctx, region)
		if err != nil {
			return nil, err
		}
		items = append(items, regionItems...)
	}
	return items, nil
}

// fetchRegion follows NextPageLink until the last page. An empty region means
// no region filter.
func (c *client) fetchRegion(ctx context.Context, region string) ([]priceItem, error) {
	first, err := c.queryURL(region)
	if err != nil {
		return nil, err
	}

	var items []priceItem
	visited := make(map[string]bool)
	for next := first.String(); next != ""; {
		if visited[next] {
			return nil, fmt.Errorf("pagination loop at %s", next)
		}
		visited[next] = true

		page, err := c.fetchPage(ctx, next)
		if err != nil {
			return nil, err
		}
		items = append(items, page.Items...)

		if page.NextPageLink != "" {
			if err := sameOrigin(first, page.NextPageLink); err != nil {
				return nil, err
			}
		}
		next = page.NextPageLink
	}

	// The API answers an unknown region with an empty list, which would
	// otherwise drop that region from the catalog without any error.
	if len(items) == 0 {
		return nil, fmt.Errorf("no Virtual Machines prices for region %q", region)
	}
	return items, nil
}

func (c *client) queryURL(region string) (*url.URL, error) {
	u, err := url.Parse(c.endpoint)
	if err != nil {
		return nil, fmt.Errorf("parse endpoint: %w", err)
	}

	filter := "serviceName eq 'Virtual Machines'"
	if region != "" {
		filter += fmt.Sprintf(" and armRegionName eq '%s'", region)
	}

	q := u.Query()
	q.Set("api-version", apiVersion)
	q.Set("currencyCode", "'"+c.currency+"'")
	q.Set("$filter", filter)
	u.RawQuery = q.Encode()
	return u, nil
}

// sameOrigin rejects a next-page link that points away from the endpoint. Azure
// writes the default port explicitly (":443"), so ports are compared after
// applying the default.
func sameOrigin(first *url.URL, link string) error {
	next, err := url.Parse(link)
	if err != nil {
		return fmt.Errorf("parse next page link: %w", err)
	}
	if next.Scheme != first.Scheme || next.Hostname() != first.Hostname() || port(next) != port(first) {
		return fmt.Errorf("next page link leaves %s: %s", first.Host, link)
	}
	return nil
}

func port(u *url.URL) string {
	if p := u.Port(); p != "" {
		return p
	}
	if strings.EqualFold(u.Scheme, "https") {
		return "443"
	}
	return "80"
}

// retryableError marks a temporary failure. wait is the delay the server asked
// for, or zero if it did not ask.
type retryableError struct {
	err  error
	wait time.Duration
}

func (e *retryableError) Error() string { return e.err.Error() }
func (e *retryableError) Unwrap() error { return e.err }

// fetchPage requests one page, retrying temporary failures.
func (c *client) fetchPage(ctx context.Context, pageURL string) (pricePage, error) {
	for attempt := 1; ; attempt++ {
		page, err := c.tryPage(ctx, pageURL)
		if err == nil {
			return page, nil
		}
		if ctx.Err() != nil {
			return pricePage{}, ctx.Err()
		}
		retry, ok := err.(*retryableError)
		if !ok {
			return pricePage{}, err
		}
		if attempt == maxAttempts {
			return pricePage{}, fmt.Errorf("giving up after %d attempts: %w", attempt, err)
		}
		if err := c.sleep(ctx, retryDelay(attempt, retry.wait)); err != nil {
			return pricePage{}, err
		}
	}
}

// tryPage sends one request.
func (c *client) tryPage(ctx context.Context, pageURL string) (pricePage, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, pageURL, nil)
	if err != nil {
		return pricePage{}, fmt.Errorf("create request: %w", err)
	}
	req.Header.Set("Accept", "application/json")

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return pricePage{}, &retryableError{err: err}
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		err := fmt.Errorf("request %s: HTTP %d", pageURL, resp.StatusCode)
		if resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500 {
			return pricePage{}, &retryableError{err: err, wait: serverWait(resp.Header)}
		}
		return pricePage{}, err
	}

	data, err := io.ReadAll(io.LimitReader(resp.Body, maxPageBytes+1))
	if err != nil {
		// The connection dropped part way through the body.
		return pricePage{}, &retryableError{err: fmt.Errorf("read %s: %w", pageURL, err)}
	}
	if len(data) > maxPageBytes {
		return pricePage{}, fmt.Errorf("page %s is larger than %d bytes", pageURL, maxPageBytes)
	}

	page, err := decodePage(data)
	if err != nil {
		return pricePage{}, fmt.Errorf("page %s: %w", pageURL, err)
	}
	return page, nil
}

// serverWait reads the delay requested by the server, in seconds.
func serverWait(h http.Header) time.Duration {
	for _, name := range []string{retryAfterHeader, "Retry-After"} {
		if seconds, err := strconv.Atoi(h.Get(name)); err == nil && seconds > 0 {
			return time.Duration(seconds) * time.Second
		}
	}
	return 0
}

// retryDelay prefers the server's delay and otherwise backs off exponentially.
// Both are capped.
func retryDelay(attempt int, requested time.Duration) time.Duration {
	delay := requested
	if delay <= 0 {
		delay = baseRetryWait << (attempt - 1)
	}
	return min(delay, maxRetryWait)
}

func sleepContext(ctx context.Context, d time.Duration) error {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}
