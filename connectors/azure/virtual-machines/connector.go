package azurevirtualmachines

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"time"

	"pricing-catalog/pkg/catalog"
	"pricing-catalog/pkg/connector"
)

const (
	connectorName  = "azure-virtual-machines"
	defaultTimeout = 60 * time.Second

	// The preview API version is required for savings-plan rates. It is
	// backward compatible and returns both primary and non-primary meters.
	defaultAPIVersion = "2023-01-01-preview"
	sourceURL         = "https://prices.azure.com/api/retail/prices?%24filter=serviceName+eq+%27Virtual+Machines%27&api-version=2023-01-01-preview"
	defaultEndpoint   = "https://prices.azure.com/api/retail/prices"
)

// Connector retrieves Azure Virtual Machines retail prices and returns
// canonical pricing records. It implements connector.Connector.
type Connector struct {
	endpoint   string
	httpClient *http.Client
	reader     io.Reader
}

// Option configures a Connector.
type Option func(*Connector)

// WithBaseURL overrides the API endpoint. Production uses the public Azure
// Retail Prices endpoint; tests may point this at an httptest server.
func WithBaseURL(endpoint string) Option {
	return func(c *Connector) {
		if endpoint != "" {
			c.endpoint = endpoint
		}
	}
}

// WithSourceURL is an alias for WithBaseURL, matching the naming used by the
// other production connectors in this repository.
func WithSourceURL(endpoint string) Option { return WithBaseURL(endpoint) }

// WithHTTPClient replaces the HTTP client used for API requests.
func WithHTTPClient(client *http.Client) Option {
	return func(c *Connector) {
		if client != nil {
			c.httpClient = client
		}
	}
}

// WithReader makes the connector decode a single self-contained API page from
// a reader instead of performing HTTP requests. It exists for fixtures and
// tests; no network request is ever made in this mode.
func WithReader(r io.Reader) Option {
	return func(c *Connector) {
		c.reader = r
	}
}

// New creates a connector using the public Azure Retail Prices API by default.
func New(opts ...Option) *Connector {
	c := &Connector{
		endpoint:   defaultEndpoint,
		httpClient: &http.Client{Timeout: defaultTimeout},
	}
	for _, opt := range opts {
		opt(c)
	}
	return c
}

// Name returns the connector's stable identifier.
func (c *Connector) Name() string { return connectorName }

// Fetch retrieves, parses and normalizes all relevant price pages. Any source
// or normalization failure aborts the fetch so a partial catalog is never
// reported as a successful refresh.
func (c *Connector) Fetch(ctx context.Context) ([]catalog.PricingRecord, error) {
	if err := ctx.Err(); err != nil {
		return nil, sourceFailure(err)
	}

	var items []sourceItem
	var err error
	if c.reader != nil {
		items, err = decodeFixture(c.reader)
	} else {
		items, err = c.fetchAllItems(ctx)
	}
	if err != nil {
		return nil, sourceFailure(err)
	}

	records, err := normalizeItems(ctx, items)
	if err != nil {
		return nil, sourceFailure(fmt.Errorf("normalize records: %w", err))
	}
	return records, nil
}

func sourceFailure(err error) error {
	return &connector.SourceError{Connector: connectorName, Err: err}
}

var _ connector.Connector = (*Connector)(nil)
