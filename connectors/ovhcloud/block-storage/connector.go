// Package ovhcloudblockstorage reads OVHcloud Public Cloud block storage
// prices from the public order catalog API. See DESIGN.md.
package ovhcloudblockstorage

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"

	"pricing-catalog/pkg/catalog"
	"pricing-catalog/pkg/connector"
)

const (
	connectorName = "ovhcloud-block-storage"
	sourceType    = "ovh-public-catalog-api"
	sourceURL     = "https://eu.api.ovh.com/1.0/order/catalog/public/cloud?ovhSubsidiary=FR"
	maxBodyBytes  = 32 << 20
)

var _ connector.Connector = (*Connector)(nil)

type Connector struct {
	client *http.Client
	url    string
	data   []byte
}

type Option func(*Connector)

func WithData(data []byte) Option { return func(c *Connector) { c.data = data } }

func WithSourceURL(url string) Option { return func(c *Connector) { c.url = url } }

func New(opts ...Option) *Connector {
	c := &Connector{client: &http.Client{Timeout: 30 * time.Second}, url: sourceURL}
	for _, opt := range opts {
		opt(c)
	}
	return c
}

func (c *Connector) Name() string { return connectorName }

func (c *Connector) Fetch(ctx context.Context) ([]catalog.PricingRecord, error) {
	records, err := c.fetch(ctx)
	if err != nil {
		return nil, &connector.SourceError{Connector: connectorName, Err: err}
	}
	return records, nil
}

func (c *Connector) fetch(ctx context.Context) ([]catalog.PricingRecord, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	data := c.data
	if data == nil {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.url, nil)
		if err != nil {
			return nil, err
		}
		res, err := c.client.Do(req)
		if err != nil {
			return nil, err
		}
		defer res.Body.Close()
		if res.StatusCode != http.StatusOK {
			return nil, fmt.Errorf("unexpected status %s", res.Status)
		}
		data, err = io.ReadAll(io.LimitReader(res.Body, maxBodyBytes+1))
		if err != nil {
			return nil, err
		}
		if len(data) > maxBodyBytes {
			return nil, fmt.Errorf("catalog exceeds %d bytes", maxBodyBytes)
		}
	}
	var file catalogFile
	if err := json.Unmarshal(data, &file); err != nil {
		return nil, fmt.Errorf("decode catalog: %w", err)
	}
	return normalize(file, c.url)
}
