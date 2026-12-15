package gcpmemorystore

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strings"
	"time"

	"pricing-catalog/pkg/catalog"
)

const (
	providerName      = "gcp"
	connectorName     = "gcp-memorystore"
	defaultSourceType = "gcp_cloud_billing_catalog"

	// pricingDocsURL is the human-readable pricing page used as the source URL
	// when a SKU's resource name does not carry its service identifier.
	pricingDocsURL = "https://cloud.google.com/memorystore/docs/redis/pricing"
)

// Memorystore is not one service in the Cloud Billing Catalog API: each engine
// is published under its own service identifier.
//
//	services/5AF5-2C11-D467  Cloud Memorystore for Redis (instances and Redis Cluster)
//	services/A2B5-E0F1-B0F3  Cloud Memorystore (Memorystore for Valkey)
//	services/9C2E-5AAC-D058  Cloud Memorystore for Memcached
const (
	redisServiceID     = "services/5AF5-2C11-D467"
	valkeyServiceID    = "services/A2B5-E0F1-B0F3"
	memcachedServiceID = "services/9C2E-5AAC-D058"
)

// defaultServiceIDs lists the Cloud Billing services a connector reads by
// default.
func defaultServiceIDs() []string {
	return []string{redisServiceID, valkeyServiceID, memcachedServiceID}
}

// serviceURL returns the Cloud Billing Catalog SKU listing endpoint for one
// service identifier.
func serviceURL(serviceID string) string {
	return "https://cloudbilling.googleapis.com/v1/" + strings.Trim(serviceID, "/") + "/skus"
}

// Option configures a Connector.
type Option func(*Connector)

// WithBaseURL overrides the Cloud Billing Catalog endpoint. Every configured
// service is then fetched from this URL, which lets tests point the connector
// at an httptest server.
func WithBaseURL(baseURL string) Option {
	return func(c *Connector) {
		if trimmed := strings.TrimSpace(baseURL); trimmed != "" {
			c.baseURL = trimmed
		}
	}
}

// WithHTTPClient sets a custom HTTP client for live fetches.
func WithHTTPClient(client *http.Client) Option {
	return func(c *Connector) {
		if client != nil {
			c.httpClient = client
		}
	}
}

// WithAPIKey sets the Google Cloud API key sent with public endpoint requests.
func WithAPIKey(apiKey string) Option {
	return func(c *Connector) {
		c.apiKey = apiKey
	}
}

// WithReader makes the connector decode one captured SKU payload from r
// instead of performing HTTP requests. A single payload may hold SKUs from all
// three services: normalization works from the SKUs themselves, not from the
// endpoint they came from.
func WithReader(r io.Reader) Option {
	return func(c *Connector) {
		if r != nil {
			c.reader = r
		}
	}
}

// WithServiceIDs replaces the Cloud Billing services read on the live path.
// It has no effect when WithReader is used.
func WithServiceIDs(serviceIDs ...string) Option {
	return func(c *Connector) {
		if len(serviceIDs) > 0 {
			c.serviceIDs = slices.Clone(serviceIDs)
		}
	}
}

// Connector fetches Memorystore SKUs and normalizes them into canonical
// catalog.PricingRecord values.
type Connector struct {
	serviceIDs []string
	baseURL    string
	apiKey     string
	httpClient *http.Client
	reader     io.Reader
}

// New creates a Memorystore connector.
func New(opts ...Option) *Connector {
	c := &Connector{
		serviceIDs: defaultServiceIDs(),
		apiKey:     os.Getenv("GCP_API_KEY"),
		httpClient: &http.Client{Timeout: 30 * time.Second},
	}
	for _, opt := range opts {
		opt(c)
	}
	return c
}

// Name returns the connector identifier.
func (c *Connector) Name() string { return connectorName }

// Fetch reads the configured sources, normalizes them into canonical pricing
// records and returns them in deterministic order.
func (c *Connector) Fetch(ctx context.Context) ([]catalog.PricingRecord, error) {
	skus, err := c.loadSKUs(ctx)
	if err != nil {
		return nil, fmt.Errorf("load SKUs: %w", err)
	}

	records, err := normalize(skus)
	if err != nil {
		return nil, fmt.Errorf("normalize SKUs: %w", err)
	}

	sortRecords(records)
	return records, nil
}

// loadSKUs reads SKUs from the injected reader, or pages through every
// configured Cloud Billing service.
func (c *Connector) loadSKUs(ctx context.Context) ([]gcpSKU, error) {
	if c.reader != nil {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		default:
		}

		var resp gcpResponse
		if err := json.NewDecoder(c.reader).Decode(&resp); err != nil {
			return nil, fmt.Errorf("decode reader source: %w", err)
		}
		return resp.Skus, nil
	}

	var all []gcpSKU
	for _, serviceID := range c.serviceIDs {
		endpoint := serviceURL(serviceID)
		if c.baseURL != "" {
			endpoint = c.baseURL
		}

		skus, err := c.fetchAllSKUs(ctx, endpoint)
		if err != nil {
			return nil, fmt.Errorf("fetch %s: %w", serviceID, err)
		}
		all = append(all, skus...)
	}

	return all, nil
}

// fetchAllSKUs follows nextPageToken until a service's SKU list is exhausted.
func (c *Connector) fetchAllSKUs(ctx context.Context, endpoint string) ([]gcpSKU, error) {
	var all []gcpSKU
	pageToken := ""

	for {
		page, err := c.fetchPage(ctx, endpoint, pageToken)
		if err != nil {
			return nil, err
		}

		all = append(all, page.Skus...)

		if page.NextPageToken == "" {
			break
		}
		pageToken = page.NextPageToken
	}

	return all, nil
}

// fetchPage requests a single page of SKUs from the configured endpoint.
func (c *Connector) fetchPage(ctx context.Context, endpoint string, pageToken string) (*gcpResponse, error) {
	u, err := url.Parse(endpoint)
	if err != nil {
		return nil, fmt.Errorf("parse endpoint: %w", err)
	}

	q := u.Query()
	if c.apiKey != "" {
		q.Set("key", c.apiKey)
	}
	if pageToken != "" {
		q.Set("pageToken", pageToken)
	}
	u.RawQuery = q.Encode()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, fmt.Errorf("create request: %w", err)
	}
	req.Header.Set("Accept", "application/json")

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("execute request: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("unexpected status %d from GCP API", resp.StatusCode)
	}

	var result gcpResponse
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return nil, fmt.Errorf("decode response: %w", err)
	}

	return &result, nil
}

// sortRecords orders records by their canonical key so connector output is
// deterministic.
func sortRecords(records []catalog.PricingRecord) {
	slices.SortFunc(records, func(a, b catalog.PricingRecord) int {
		return cmp.Compare(catalog.RecordKey(a), catalog.RecordKey(b))
	})
}
