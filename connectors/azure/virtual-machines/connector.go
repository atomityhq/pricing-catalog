package azurevirtualmachines

import (
	"context"
	"fmt"
	"io"

	"pricing-catalog/pkg/catalog"
	"pricing-catalog/pkg/connector"
)

const connectorName = "azure-virtual-machines"

var _ connector.Connector = (*Connector)(nil)

// Config selects what a live connector downloads.
type Config struct {
	// Regions holds ARM region names such as "westeurope". Empty means every
	// region, which is a very large download.
	Regions []string
	// Currency is a three-letter currency code. Empty means USD.
	Currency string
}

// Connector fetches Azure Virtual Machines prices and normalizes them.
type Connector struct {
	reader io.Reader
	client *client
}

// New returns a connector that reads one saved API page from reader instead of
// calling the API. Use a fresh reader per connector.
func New(reader io.Reader) *Connector {
	return &Connector{reader: reader}
}

// NewLive returns a connector that reads the live Retail Prices API.
func NewLive(config Config) *Connector {
	c := newClient()
	c.regions = config.Regions
	if config.Currency != "" {
		c.currency = config.Currency
	}
	return &Connector{client: c}
}

// Name returns the connector identifier.
func (c *Connector) Name() string { return connectorName }

// Fetch loads the source and returns canonical pricing records.
func (c *Connector) Fetch(ctx context.Context) ([]catalog.PricingRecord, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	items, err := c.load(ctx)
	if err != nil {
		return nil, &connector.SourceError{Connector: connectorName, Err: err}
	}

	records, err := normalize(items)
	if err != nil {
		return nil, fmt.Errorf("normalize Azure virtual machine prices: %w", err)
	}
	return records, nil
}

func (c *Connector) load(ctx context.Context) ([]priceItem, error) {
	if c.reader != nil {
		data, err := io.ReadAll(c.reader)
		if err != nil {
			return nil, err
		}
		page, err := decodePage(data)
		if err != nil {
			return nil, err
		}
		return page.Items, nil
	}

	items, err := c.client.fetch(ctx)
	if err != nil {
		return nil, err
	}
	// Guard against the API ignoring the requested currency.
	for _, item := range items {
		if item.CurrencyCode != c.client.currency {
			return nil, fmt.Errorf("asked for %s prices, got %q", c.client.currency, item.CurrencyCode)
		}
	}
	return items, nil
}
