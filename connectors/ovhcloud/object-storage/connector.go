// Package ovhcloudobjectstorage is the pricing-catalog connector for OVHcloud
// Public Cloud S3-compatible object storage. It reads the public OVHcloud
// catalog API. See DESIGN.md.
package ovhcloudobjectstorage

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"

	"pricing-catalog/pkg/catalog"
	"pricing-catalog/pkg/connector"
)

const (
	connectorName    = "ovhcloud-object-storage"
	sourceType       = "ovh-public-catalog-api"
	defaultSourceURL = "https://eu.api.ovh.com/1.0/order/catalog/public/cloud?ovhSubsidiary=FR"
	defaultTimeout   = 30 * time.Second
	maxBodyBytes     = 32 << 20
)

var _ connector.Connector = (*Connector)(nil)

// Option configures a Connector.
type Option func(*Connector)

// WithReader configures the connector to decode a captured catalog payload
// instead of performing a live HTTP request.
func WithReader(r io.Reader) Option {
	return func(c *Connector) {
		c.reader = r
	}
}

// WithHTTPClient sets the HTTP client used for live fetches.
func WithHTTPClient(client *http.Client) Option {
	return func(c *Connector) {
		if client != nil {
			c.httpClient = client
		}
	}
}

// WithSourceURL overrides the catalog endpoint.
func WithSourceURL(url string) Option {
	return func(c *Connector) {
		if strings.TrimSpace(url) != "" {
			c.sourceURL = url
		}
	}
}

// Connector fetches and normalizes OVHcloud Object Storage pricing.
type Connector struct {
	httpClient *http.Client
	sourceURL  string
	reader     io.Reader
}

// New creates an OVHcloud Object Storage connector. Tests should pass
// WithReader so they never depend on the live API.
func New(opts ...Option) *Connector {
	c := &Connector{
		httpClient: &http.Client{Timeout: defaultTimeout},
		sourceURL:  defaultSourceURL,
	}
	for _, opt := range opts {
		if opt != nil {
			opt(c)
		}
	}
	return c
}

// Name returns the stable connector identifier.
func (c *Connector) Name() string { return connectorName }

// Fetch loads the catalog payload and returns canonical pricing records.
func (c *Connector) Fetch(ctx context.Context) ([]catalog.PricingRecord, error) {
	if err := ctx.Err(); err != nil {
		return nil, &connector.SourceError{Connector: connectorName, Err: err}
	}

	data, sourceURL, err := c.load(ctx)
	if err != nil {
		return nil, &connector.SourceError{Connector: connectorName, Err: err}
	}

	records, err := normalize(data, sourceURL)
	if err != nil {
		return nil, &connector.SourceError{Connector: connectorName, Err: err}
	}
	return records, nil
}

func (c *Connector) load(ctx context.Context) ([]byte, string, error) {
	sourceURL := c.sourceURL
	if strings.TrimSpace(sourceURL) == "" {
		sourceURL = defaultSourceURL
	}

	if c.reader != nil {
		data, err := readBody(c.reader, maxBodyBytes)
		if err != nil {
			return nil, "", fmt.Errorf("read catalog payload: %w", err)
		}
		if err := ctx.Err(); err != nil {
			return nil, "", err
		}
		return data, sourceURL, nil
	}

	client := c.httpClient
	if client == nil {
		client = &http.Client{Timeout: defaultTimeout}
	}

	request, err := http.NewRequestWithContext(ctx, http.MethodGet, sourceURL, nil)
	if err != nil {
		return nil, "", fmt.Errorf("build catalog request: %w", err)
	}
	request.Header.Set("Accept", "application/json")

	response, err := client.Do(request)
	if err != nil {
		return nil, "", fmt.Errorf("fetch catalog: %w", err)
	}
	defer response.Body.Close()

	if response.StatusCode < http.StatusOK || response.StatusCode >= http.StatusMultipleChoices {
		return nil, "", fmt.Errorf("fetch catalog: unexpected status %s", response.Status)
	}

	data, err := readBody(response.Body, maxBodyBytes)
	if err != nil {
		return nil, "", fmt.Errorf("read catalog response: %w", err)
	}
	return data, sourceURL, nil
}

func readBody(reader io.Reader, limit int64) ([]byte, error) {
	if reader == nil {
		return nil, errors.New("catalog payload reader is nil")
	}

	data, err := io.ReadAll(io.LimitReader(reader, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("catalog payload exceeds %d bytes", limit)
	}
	return data, nil
}
