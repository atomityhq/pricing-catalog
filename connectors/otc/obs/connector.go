package obs

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"sort"
	"time"

	"pricing-catalog/pkg/catalog"
	"pricing-catalog/pkg/connector"
)

const (
	connectorName  = "otc-obs"
	defaultAPIBase = "https://calculator.otc-service.com/en/open-telekom-price-api/?serviceName="
	defaultTimeout = 30 * time.Second
	maxBodyBytes   = 16 << 20
)

// Services are fetched in this fixed order.
var services = []string{"obs", "woss", "coss"}

var _ connector.Connector = (*Connector)(nil)

// Connector fetches and normalizes Open Telekom Cloud OBS pricing.
type Connector struct {
	client  *http.Client
	apiBase string
}

// Option configures a Connector.
type Option func(*Connector)

// WithHTTPClient sets the HTTP client used for requests.
func WithHTTPClient(client *http.Client) Option {
	return func(c *Connector) {
		if client != nil {
			c.client = client
		}
	}
}

// WithAPIBase overrides the API address.
// Tests can point it at a local server.
func WithAPIBase(base string) Option {
	return func(c *Connector) {
		if base != "" {
			c.apiBase = base
		}
	}
}

// New creates a new OBS connector.
func New(opts ...Option) *Connector {
	c := &Connector{
		client: &http.Client{
			Timeout: defaultTimeout,
		},
		apiBase: defaultAPIBase,
	}

	for _, opt := range opts {
		if opt != nil {
			opt(c)
		}
	}

	return c
}

// Name returns the connector name.
func (c *Connector) Name() string {
	return connectorName
}

// fetchService downloads the raw response for one service.
func (c *Connector) fetchService(
	ctx context.Context,
	service string,
) ([]byte, error) {

	req, err := http.NewRequestWithContext(
		ctx,
		http.MethodGet,
		c.apiBase+service,
		nil,
	)
	if err != nil {
		return nil, fmt.Errorf(
			"otc obs %s: create request: %w",
			service,
			err,
		)
	}

	resp, err := c.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf(
			"otc obs %s: request failed: %w",
			service,
			err,
		)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf(
			"otc obs %s: unexpected HTTP status: %d",
			service,
			resp.StatusCode,
		)
	}

	data, err := io.ReadAll(
		io.LimitReader(resp.Body, maxBodyBytes),
	)
	if err != nil {
		return nil, fmt.Errorf(
			"otc obs %s: read response: %w",
			service,
			err,
		)
	}

	return data, nil
}

// Fetch downloads and normalizes all OBS pricing services.
func (c *Connector) Fetch(
	ctx context.Context,
) ([]catalog.PricingRecord, error) {

	var all []catalog.PricingRecord

	for _, service := range services {

		// Fetch API response.
		data, err := c.fetchService(ctx, service)
		if err != nil {
			return nil, err
		}

		// Parse API response.
		items, err := parseResponse(data, service)
		if err != nil {
			return nil, err
		}

		// Normalize pricing items.
		records, err := normalizeAll(items, service)
		if err != nil {
			return nil, fmt.Errorf(
				"otc obs %s: normalize: %w",
				service,
				err,
			)
		}

		// Append normalized records.
		all = append(all, records...)
	}

	// Sort records by SKU.
	sort.Slice(all, func(i, j int) bool {
		return all[i].SKU < all[j].SKU
	})

	return all, nil
}

func parseResponse(data []byte, service string) ([]PriceItem, error) {
	var response APIResponse
	if err := json.Unmarshal(data, &response); err != nil {
		return nil, fmt.Errorf("otc obs %s: parse: %w", service, err)
	}
	if response.Response.Code != "Success" {
		return nil, fmt.Errorf("otc obs %s: unexpected code %q", service, response.Response.Code)
	}
	if response.Response.Stats.MaxPages != 1 {
		return nil, fmt.Errorf("otc obs %s: paging is not supported", service)
	}

	items, ok := response.Response.Result[service]
	if !ok || len(items) == 0 {
		return nil, fmt.Errorf("otc obs %s: no items", service)
	}
	if len(items) != response.Response.Stats.RecordsCount {
		return nil, fmt.Errorf("otc obs %s: got %d items, API says %d",
			service, len(items), response.Response.Stats.RecordsCount)
	}
	return items, nil
}

type APIResponse struct {
	Response Response `json:"response"`
}

type Response struct {
	Code   string                 `json:"code"`
	Stats  Stats                  `json:"stats"`
	Result map[string][]PriceItem `json:"result"`
}

type Stats struct {
	Count        int `json:"count"`
	RecordsCount int `json:"recordsCount"`
	MaxPages     int `json:"maxPages"`
	CurrentPage  int `json:"currentPage"`
}

type PriceItem struct {
	ID              string      `json:"id"`
	ProductID       string      `json:"productId"`
	ProductName     string      `json:"productName"`
	Region          string      `json:"region"`
	Unit            string      `json:"unit"`
	Currency        string      `json:"currency"`
	PriceAmount     string      `json:"priceAmount"`
	ProductCategory string      `json:"productCategory"`
	FromOn          json.Number `json:"fromOn"`
	UpTo            json.Number `json:"upTo"`
	IDGroup         string      `json:"_idGroup"`
	IDGroupTiered   string      `json:"idGroupTiered"`
}
