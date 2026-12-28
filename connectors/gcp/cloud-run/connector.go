package cloudrun

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"pricing-catalog/pkg/catalog"
	"pricing-catalog/pkg/connector"
	"time"
)

const connectorName = "gcp-cloud-run"

type Connector struct {
	catalogURL string
	apiKey     string
	httpClient *http.Client
	reader     io.Reader
}

var _ connector.Connector = (*Connector)(nil)

type Option func(*Connector)

func WithReader(r io.Reader) Option {
	return func(c *Connector) {
		c.reader = r
	}
}

func WithHTTPClient(client *http.Client) Option {
	return func(c *Connector) {
		if client != nil {
			c.httpClient = client
		}
	}
}

func WithAPIKey(apiKey string) Option {
	return func(c *Connector) {
		c.apiKey = apiKey
	}
}

func New(opts ...Option) *Connector {
	c := &Connector{
		catalogURL: "https://cloudbilling.googleapis.com/v1/services/" + serviceID + "/skus",
		apiKey:     os.Getenv("GCP_API_KEY"),
		httpClient: &http.Client{
			Timeout: 30 * time.Second,
		},
	}
	for _, opt := range opts {
		opt(c)
	}
	return c

}

func (c *Connector) Name() string {
	return connectorName
}

func (c *Connector) loadSKUs(ctx context.Context) ([]sku, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if c.reader != nil {
		response, err := decodeResponse(c.reader)
		if err != nil {
			return nil, fmt.Errorf("decode SKU data: %w", err)
		}
		if response.NextPageToken != "" {
			return nil, fmt.Errorf("incomplete SKU data: next page token present")
		}
		return response.SKUs, nil
	}
	if c.apiKey == "" {
		return nil, fmt.Errorf("provide GCP_API_KEY or use WithReader")
	}
	return c.fetchSKUs(ctx)
}

func (c *Connector) Fetch(ctx context.Context) ([]catalog.PricingRecord, error) {
	skus, err := c.loadSKUs(ctx)
	if err != nil {
		return nil, fmt.Errorf("error loading SKU data: %w", err)
	}
	records, err := normalize(skus)
	if err != nil {
		return nil, fmt.Errorf("error normalizing SKU data: %w", err)
	}
	return records, nil
}
