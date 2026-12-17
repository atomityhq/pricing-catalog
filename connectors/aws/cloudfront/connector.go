package cloudfront

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"time"

	"pricing-catalog/pkg/catalog"
	"pricing-catalog/pkg/connector"
)

// sourceURL is AWS's public Price List file for CloudFront. CloudFront is a
// global service, so a single file covers every location
const sourceURL = "https://pricing.us-east-1.amazonaws.com/offers/v1.0/aws/AmazonCloudFront/current/index.json"

type Connector struct {
	reader io.Reader
	client *http.Client
}

var _ connector.Connector = (*Connector)(nil)

// New returns a connector. A nil reader means "download from AWS"; tests pass
// a reader over a fixture so they never touch the network.
func New(reader io.Reader) *Connector {
	return &Connector{
		reader: reader,
		client: &http.Client{Timeout: 60 * time.Second},
	}
}

func (c *Connector) Name() string {
	return "aws-cloudfront"
}

func (c *Connector) Fetch(ctx context.Context) ([]catalog.PricingRecord, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	reader := c.reader
	if reader == nil {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, sourceURL, nil)
		if err != nil {
			return nil, fmt.Errorf("create CloudFront pricing request: %w", err)
		}

		resp, err := c.client.Do(req)
		if err != nil {
			return nil, fmt.Errorf("fetch CloudFront pricing: %w", err)
		}
		defer resp.Body.Close()

		if resp.StatusCode != http.StatusOK {
			return nil, fmt.Errorf("fetch CloudFront pricing: unexpected HTTP status %s", resp.Status)
		}
		reader = resp.Body
	}

	data, err := io.ReadAll(reader)
	if err != nil {
		return nil, fmt.Errorf("read CloudFront pricing: %w", err)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return parseOffer(data)
}
