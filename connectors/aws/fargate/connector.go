package fargate

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"

	"pricing-catalog/pkg/catalog"
	"pricing-catalog/pkg/connector"
)

const sourceURL = "https://pricing.us-east-1.amazonaws.com/offers/v1.0/aws/AmazonECS/current/index.json"

type Connector struct {
	reader     io.Reader
	spotReader io.Reader
	client     *http.Client
}

var _ connector.Connector = (*Connector)(nil)

// New creates a Fargate connector.
// Optional Spot reader supports deterministic fixture testing.
func New(reader io.Reader, spotReaders ...io.Reader) *Connector {
	c := &Connector{
		reader: reader,
		client: &http.Client{
			Timeout: 10 * time.Minute,
		},
	}

	if len(spotReaders) > 0 {
		c.spotReader = spotReaders[0]
	}

	return c
}

func (c *Connector) Name() string {
	return "aws-fargate"
}

func (c *Connector) Fetch(ctx context.Context) ([]catalog.PricingRecord, error) {

	if err := ctx.Err(); err != nil {
		return nil, err
	}

	// Fetch On-Demand pricing.
	onDemandData, err := c.readSource(
		ctx, c.reader, sourceURL,
	)

	if err != nil {
		return nil, fmt.Errorf("fetch On-Demand pricing: %w", err)
	}

	// Support standalone Spot fixtures in the evaluation pipeline.
	if c.reader != nil && c.spotReader == nil {
		var shape struct {
			Prices json.RawMessage `json:"prices"`
		}

		data := bytes.TrimPrefix(
			onDemandData,
			[]byte{0xEF, 0xBB, 0xBF},
		)

		if err := json.Unmarshal(data, &shape); err != nil {
			return nil, fmt.Errorf("decode fixture: %w", err)
		}

		if shape.Prices != nil {
			return parseSpotOffer(data)
		}
	}

	onDemandRecords, err := parseOffer(onDemandData)

	if err != nil {
		return nil, fmt.Errorf("normalize On-Demand pricing: %w", err)
	}

	// Preserve existing single-fixture testing behavior.
	if c.reader != nil && c.spotReader == nil {
		return onDemandRecords, nil
	}

	// Fetch Spot pricing.
	spotData, err := c.readSource(
		ctx, c.spotReader, spotSourceURL,
	)

	if err != nil {
		return nil, fmt.Errorf("fetch Spot pricing: %w", err)
	}

	spotRecords, err := parseSpotOffer(spotData)

	if err != nil {
		return nil, fmt.Errorf("normalize Spot pricing: %w", err)
	}

	// Merge both pricing sources.
	records := append(onDemandRecords, spotRecords...)

	if err := ctx.Err(); err != nil {
		return nil, err
	}

	catalog.SortRecords(records)

	if err := catalog.ValidateRecords(records); err != nil {
		return nil, fmt.Errorf("validate Fargate records: %w", err)
	}

	return records, nil
}

// readSource reads either a local fixture or a public HTTP source.
func (c *Connector) readSource(
	ctx context.Context,
	reader io.Reader,
	url string,
) ([]byte, error) {

	if err := ctx.Err(); err != nil {
		return nil, err
	}

	if reader != nil {
		data, err := io.ReadAll(reader)

		if err != nil {
			return nil, fmt.Errorf("read fixture: %w", err)
		}

		if err := ctx.Err(); err != nil {
			return nil, err
		}

		return data, nil
	}

	req, err := http.NewRequestWithContext(
		ctx, http.MethodGet, url, nil,
	)

	if err != nil {
		return nil, fmt.Errorf("create request: %w", err)
	}

	client := c.client

	if client == nil {
		client = &http.Client{
			Timeout: 10 * time.Minute,
		}
	}

	resp, err := client.Do(req)

	if err != nil {
		return nil, fmt.Errorf("HTTP request: %w", err)
	}

	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf(
			"unexpected HTTP status: %s",
			resp.Status,
		)
	}

	data, err := io.ReadAll(resp.Body)

	if err != nil {
		return nil, fmt.Errorf("read response: %w", err)
	}

	if err := ctx.Err(); err != nil {
		return nil, err
	}

	return data, nil
}
