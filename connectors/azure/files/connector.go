// This file connects to Azure’s pricing API, reads the JSON and calls Normalize().

package files

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"pricing-catalog/pkg/catalog"
)

const apiURL = "https://prices.azure.com/api/retail/prices"

type Connector struct {
	client *http.Client
}

func New() *Connector {
	return &Connector{
		client: &http.Client{
			Timeout: 30 * time.Second,
		},
	}
}

func (c *Connector) Name() string {
	return "azure-files"
}

func (c *Connector) Fetch(ctx context.Context) ([]catalog.PricingRecord, error) {
	query := url.Values{}
	query.Set("$filter",
		"serviceName eq 'Storage' and ("+
			"productName eq 'Files' or "+
			"productName eq 'Files v2' or "+
			"productName eq 'Premium Files' or "+
			"productName eq 'Azure Files Provisioned v2')",
	)

	next := apiURL + "?" + query.Encode()
	var items []PriceItem
	visited := make(map[string]bool)

	for next != "" {
		if visited[next] {
			return nil, fmt.Errorf("repeated pagination link")
		}
		visited[next] = true

		req, err := http.NewRequestWithContext(ctx, http.MethodGet, next, nil)
		if err != nil {
			return nil, err
		}

		resp, err := c.client.Do(req)
		if err != nil {
			return nil, err
		}

		if resp.StatusCode != http.StatusOK {
			resp.Body.Close()
			return nil, fmt.Errorf("Azure API returned HTTP %d", resp.StatusCode)
		}

		var page PricePage
		err = json.NewDecoder(resp.Body).Decode(&page)
		resp.Body.Close()
		if err != nil {
			return nil, err
		}

		items = append(items, page.Items...)
		next = page.NextPageLink
	}

	return NormalizeItems(items)
}

func (c *Connector) doWithRetry(req *http.Request) (*http.Response, error) {
	const maxAttempts = 5

	for attempt := 0; attempt < maxAttempts; attempt++ {
		resp, err := c.doWithRetry(req)
		if err != nil {
			return nil, err
		}

		if resp.StatusCode != http.StatusTooManyRequests ||
			attempt == maxAttempts-1 {
			return resp, nil
		}

		delay := time.Duration(2<<attempt) * time.Second

		if seconds, err := strconv.Atoi(resp.Header.Get("Retry-After")); err == nil && seconds >= 0 && seconds <= 3600 {
			delay = time.Duration(seconds) * time.Second
		} else if date, err := http.ParseTime(resp.Header.Get("Retry-After")); err == nil {
			delay = time.Until(date)
			if delay < 0 {
				delay = 0
			}
		}

		resp.Body.Close()

		select {
		case <-req.Context().Done():
			return nil, req.Context().Err()
		case <-time.After(delay):
		}
	}

	return nil, fmt.Errorf("Azure retry attempts exhausted")
}
