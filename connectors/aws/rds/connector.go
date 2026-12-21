package rds

import (
	"context"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"pricing-catalog/pkg/catalog"
	"pricing-catalog/pkg/connector"
)

const (
	name           = "aws-rds"
	pricingOrigin  = "https://pricing.us-east-1.amazonaws.com"
	offerPath      = "/offers/v1.0/aws/AmazonRDS/"
	regionIndexURL = pricingOrigin + offerPath + "current/region_index.json"
	maxIndexBytes  = 1 << 20
	maxOfferBytes  = 128 << 20
)

var _ connector.Connector = (*Connector)(nil)

type Connector struct {
	client   *http.Client
	indexURL string
	reader   io.Reader
}

type Option func(*Connector)

// WithReader supplies one AWS offer in place of live HTTP requests.
// A fresh reader is needed for each fetch.
func WithReader(reader io.Reader) Option {
	return func(c *Connector) { c.reader = reader }
}

func WithHTTPClient(client *http.Client) Option {
	return func(c *Connector) { c.client = client }
}

// WithRegionIndexURL overrides the AWS index location, for example in HTTP tests.
func WithRegionIndexURL(indexURL string) Option {
	return func(c *Connector) { c.indexURL = indexURL }
}

func New(options ...Option) *Connector {
	c := &Connector{
		client:   &http.Client{Timeout: 90 * time.Second},
		indexURL: regionIndexURL,
	}
	for _, option := range options {
		option(c)
	}
	return c
}

func (c *Connector) Name() string { return name }

func (c *Connector) Fetch(ctx context.Context) ([]catalog.PricingRecord, error) {
	records, err := c.fetch(ctx)
	if err != nil {
		return nil, &connector.SourceError{Connector: name, Err: err}
	}
	return records, nil
}

func (c *Connector) fetch(ctx context.Context) ([]catalog.PricingRecord, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if c.reader != nil {
		return readOffer(ctx, c.reader, "", "")
	}

	regions, err := c.readRegionIndex(ctx)
	if err != nil {
		return nil, fmt.Errorf("read region index: %w", err)
	}
	base, err := url.Parse(c.indexURL)
	if err != nil {
		return nil, fmt.Errorf("parse region index URL: %w", err)
	}

	// Validate every path and pin the version before fetching any offers.
	regionCodes := slices.Sorted(maps.Keys(regions))
	var version string
	for _, code := range regionCodes {
		entry := regions[code]
		if entry.Code != code {
			return nil, fmt.Errorf("region index key %q disagrees with regionCode %q", code, entry.Code)
		}
		parts := strings.Split(strings.TrimPrefix(entry.Path, offerPath), "/")
		if len(parts) != 3 || !validVersion(parts[0]) ||
			!validRegion(code) || entry.Path != regionalPath(parts[0], code) {
			return nil, fmt.Errorf("region %q has invalid versioned offer path %q", code, entry.Path)
		}
		if version != "" && parts[0] != version {
			return nil, fmt.Errorf("region %q points to offer version %s, expected %s", code, parts[0], version)
		}
		version = parts[0]
	}

	var records []catalog.PricingRecord
	for _, code := range regionCodes {
		target := base.ResolveReference(&url.URL{Path: regions[code].Path})
		regional, err := c.fetchRegion(ctx, target.String(), version, code)
		if err != nil {
			return nil, fmt.Errorf("region %s: %w", code, err)
		}
		records = append(records, regional...)
	}
	return records, nil
}

func (c *Connector) readRegionIndex(ctx context.Context) (map[string]regionEntry, error) {
	body, err := c.get(ctx, c.indexURL)
	if err != nil {
		return nil, err
	}
	defer body.Close()
	var index struct {
		FormatVersion string                 `json:"formatVersion"`
		Regions       map[string]regionEntry `json:"regions"`
	}
	if err := decodeJSON(body, maxIndexBytes, &index); err != nil {
		return nil, err
	}
	if index.FormatVersion != "v1.0" || len(index.Regions) == 0 {
		return nil, fmt.Errorf("unsupported format %q or empty regions", index.FormatVersion)
	}
	return index.Regions, nil
}

func (c *Connector) fetchRegion(ctx context.Context, target, version, region string) ([]catalog.PricingRecord, error) {
	body, err := c.get(ctx, target)
	if err != nil {
		return nil, err
	}
	defer body.Close()
	return readOffer(ctx, body, version, region)
}

func (c *Connector) get(ctx context.Context, target string) (io.ReadCloser, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	resp, err := c.client.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		return nil, fmt.Errorf("unexpected HTTP status %s from %s", resp.Status, target)
	}
	return resp.Body, nil
}
