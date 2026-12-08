package efs

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"time"

	"pricing-catalog/pkg/catalog"
)

const (
	offerBaseURL    = "https://pricing.us-east-1.amazonaws.com/offers/v1.0/aws/AmazonEFS/"
	currentOfferURL = offerBaseURL + "current/index.json"
	maxOfferSize    = 32 << 20 // 32 MiB, allowing room for the global offer to grow.
)

// Connector reads the public, all-region Amazon EFS offer.
type Connector struct {
	client *http.Client
}

// New uses the supplied HTTP client, or a client with a 30-second timeout if nil.
func New(client *http.Client) *Connector {
	if client == nil {
		client = &http.Client{Timeout: 30 * time.Second}
	}
	return &Connector{client: client}
}

func (c *Connector) Name() string { return "aws-efs" }

func (c *Connector) Fetch(ctx context.Context) ([]catalog.PricingRecord, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, currentOfferURL, nil)
	if err != nil {
		return nil, fmt.Errorf("create EFS pricing request: %w", err)
	}
	resp, err := c.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("fetch EFS offer: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("fetch EFS offer: HTTP %d", resp.StatusCode)
	}

	data, err := io.ReadAll(io.LimitReader(resp.Body, maxOfferSize+1))
	if err != nil {
		return nil, fmt.Errorf("read EFS offer: %w", err)
	}
	if len(data) > maxOfferSize {
		return nil, fmt.Errorf("EFS offer exceeds %d bytes", maxOfferSize)
	}
	records, err := parseOffer(data)
	if err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return records, nil
}
