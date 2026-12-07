package fargate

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
	connectorName  = "aws-fargate"
	defaultTimeout = 5 * time.Minute

	// DefaultECSSourceURL is the public AWS Price List Bulk API offer file for Amazon ECS.
	DefaultECSSourceURL = "https://pricing.us-east-1.amazonaws.com/offers/v1.0/aws/AmazonECS/current/index.json"
	// DefaultEKSSourceURL is the public AWS Price List Bulk API offer file for Amazon EKS.
	DefaultEKSSourceURL = "https://pricing.us-east-1.amazonaws.com/offers/v1.0/aws/AmazonEKS/current/index.json"
	// DefaultSpotSourceURL is the public JSON feed powering the AWS Fargate Spot pricing table.
	DefaultSpotSourceURL = "https://dftu77xade0tc.cloudfront.net/fargate-spot-prices.json"
)

var _ connector.Connector = (*Connector)(nil)

// Connector fetches and normalizes AWS Fargate pricing for Amazon ECS, Amazon EKS,
// and ECS Fargate Spot into canonical pricing records.
type Connector struct {
	httpClient *http.Client

	singleReader io.Reader
	singleMode   bool

	ecsURL  string
	eksURL  string
	spotURL string

	ecsReader  io.Reader
	eksReader  io.Reader
	spotReader io.Reader
}

// Option configures a Connector created with NewLive.
type Option func(*Connector)

// WithHTTPClient overrides the HTTP client used for live fetches.
func WithHTTPClient(client *http.Client) Option {
	return func(c *Connector) {
		c.httpClient = client
	}
}

// WithECSSourceURL overrides the Amazon ECS offer URL. Pass an empty string to disable the ECS source.
func WithECSSourceURL(rawURL string) Option {
	return func(c *Connector) {
		c.ecsURL = rawURL
	}
}

// WithEKSSourceURL overrides the Amazon EKS offer URL. Pass an empty string to disable the EKS source.
func WithEKSSourceURL(rawURL string) Option {
	return func(c *Connector) {
		c.eksURL = rawURL
	}
}

// WithSpotSourceURL overrides the Fargate Spot pricing URL. Pass an empty string to disable the Spot source.
func WithSpotSourceURL(rawURL string) Option {
	return func(c *Connector) {
		c.spotURL = rawURL
	}
}

// WithECSReader injects an io.Reader for the Amazon ECS offer file (for offline tests/fixtures).
func WithECSReader(r io.Reader) Option {
	return func(c *Connector) {
		c.ecsReader = r
	}
}

// WithEKSReader injects an io.Reader for the Amazon EKS offer file (for offline tests/fixtures).
func WithEKSReader(r io.Reader) Option {
	return func(c *Connector) {
		c.eksReader = r
	}
}

// WithSpotReader injects an io.Reader for the Fargate Spot JSON feed (for offline tests/fixtures).
func WithSpotReader(r io.Reader) Option {
	return func(c *Connector) {
		c.spotReader = r
	}
}

// New returns a Connector backed by a single io.Reader. It auto-detects whether the
// input is an AWS Price List offer file (AmazonECS or AmazonEKS) or the Fargate Spot
// pricing JSON feed. Use NewLive with options to combine all three sources.
func New(reader io.Reader) *Connector {
	return &Connector{
		httpClient:   &http.Client{Timeout: defaultTimeout},
		singleReader: reader,
		singleMode:   true,
		ecsURL:       DefaultECSSourceURL,
		eksURL:       DefaultEKSSourceURL,
		spotURL:      DefaultSpotSourceURL,
	}
}

// NewLive returns a Connector configured for live fetching from all three public
// AWS Fargate pricing sources (ECS offer, EKS offer, and Fargate Spot feed),
// unless overridden by options.
func NewLive(opts ...Option) *Connector {
	c := &Connector{
		httpClient: &http.Client{Timeout: defaultTimeout},
		ecsURL:     DefaultECSSourceURL,
		eksURL:     DefaultEKSSourceURL,
		spotURL:    DefaultSpotSourceURL,
	}
	for _, opt := range opts {
		if opt != nil {
			opt(c)
		}
	}
	return c
}

// Name returns the connector identifier.
func (c *Connector) Name() string { return connectorName }

// Fetch retrieves, parses, and normalizes AWS Fargate pricing into canonical records.
func (c *Connector) Fetch(ctx context.Context) ([]catalog.PricingRecord, error) {
	if err := ctx.Err(); err != nil {
		return nil, &connector.SourceError{Connector: connectorName, Err: err}
	}

	if c.singleMode {
		records, err := c.fetchSingleReader(ctx)
		if err != nil {
			return nil, &connector.SourceError{Connector: connectorName, Err: err}
		}
		if err := catalog.ValidateRecords(records); err != nil {
			return nil, &connector.SourceError{
				Connector: connectorName,
				Err:       fmt.Errorf("validate records: %w", err),
			}
		}
		catalog.SortRecords(records)
		return records, nil
	}

	var allRecords []catalog.PricingRecord
	sourcesConfigured := false

	if c.ecsReader != nil || c.ecsURL != "" {
		sourcesConfigured = true
		recs, err := c.fetchOfferSource(ctx, "ecs", c.ecsReader, c.ecsURL)
		if err != nil {
			return nil, &connector.SourceError{Connector: connectorName, Err: err}
		}
		allRecords = append(allRecords, recs...)
	}

	if c.eksReader != nil || c.eksURL != "" {
		sourcesConfigured = true
		recs, err := c.fetchOfferSource(ctx, "eks", c.eksReader, c.eksURL)
		if err != nil {
			return nil, &connector.SourceError{Connector: connectorName, Err: err}
		}
		allRecords = append(allRecords, recs...)
	}

	if c.spotReader != nil || c.spotURL != "" {
		sourcesConfigured = true
		recs, err := c.fetchSpotSource(ctx, c.spotReader, c.spotURL)
		if err != nil {
			return nil, &connector.SourceError{Connector: connectorName, Err: err}
		}
		allRecords = append(allRecords, recs...)
	}

	if !sourcesConfigured {
		return nil, &connector.SourceError{
			Connector: connectorName,
			Err:       fmt.Errorf("no pricing sources configured"),
		}
	}

	if err := catalog.ValidateRecords(allRecords); err != nil {
		return nil, &connector.SourceError{
			Connector: connectorName,
			Err:       fmt.Errorf("validate combined records: %w", err),
		}
	}

	catalog.SortRecords(allRecords)
	return allRecords, nil
}

func (c *Connector) fetchSingleReader(ctx context.Context) ([]catalog.PricingRecord, error) {
	if c.singleReader == nil {
		return nil, fmt.Errorf("input reader is nil")
	}

	kind, offerCode, products, terms, spotFeed, err := decodeAutoSource(ctx, c.singleReader)
	if err != nil {
		return nil, err
	}

	switch kind {
	case sourceKindOffer:
		srcURL := c.ecsURL
		if offerCode == "AmazonEKS" {
			srcURL = c.eksURL
		}
		return normalizeOfferRecords(products, terms, srcURL)
	case sourceKindSpot:
		return normalizeSpotRecords(spotFeed, c.spotURL)
	default:
		return nil, fmt.Errorf("unsupported source kind %q", kind)
	}
}

func (c *Connector) fetchOfferSource(ctx context.Context, label string, r io.Reader, rawURL string) ([]catalog.PricingRecord, error) {
	reader, cleanup, err := c.openReader(ctx, r, rawURL)
	if err != nil {
		return nil, fmt.Errorf("%s source: %w", label, err)
	}
	if cleanup != nil {
		defer cleanup()
	}

	if err := ctx.Err(); err != nil {
		return nil, err
	}

	offerCode, products, terms, err := decodeOfferFile(ctx, reader)
	if err != nil {
		return nil, fmt.Errorf("decode %s offer file: %w", label, err)
	}

	srcURL := rawURL
	if srcURL == "" {
		if offerCode == "AmazonEKS" || label == "eks" {
			srcURL = DefaultEKSSourceURL
		} else {
			srcURL = DefaultECSSourceURL
		}
	}

	records, err := normalizeOfferRecords(products, terms, srcURL)
	if err != nil {
		return nil, fmt.Errorf("normalize %s records: %w", label, err)
	}
	return records, nil
}

func (c *Connector) fetchSpotSource(ctx context.Context, r io.Reader, rawURL string) ([]catalog.PricingRecord, error) {
	reader, cleanup, err := c.openReader(ctx, r, rawURL)
	if err != nil {
		return nil, fmt.Errorf("spot source: %w", err)
	}
	if cleanup != nil {
		defer cleanup()
	}

	if err := ctx.Err(); err != nil {
		return nil, err
	}

	feed, err := decodeSpotFile(ctx, reader)
	if err != nil {
		return nil, fmt.Errorf("decode spot file: %w", err)
	}

	srcURL := rawURL
	if srcURL == "" {
		srcURL = DefaultSpotSourceURL
	}

	records, err := normalizeSpotRecords(feed, srcURL)
	if err != nil {
		return nil, fmt.Errorf("normalize spot records: %w", err)
	}
	return records, nil
}

func (c *Connector) openReader(ctx context.Context, r io.Reader, targetURL string) (io.Reader, func(), error) {
	if r != nil {
		return r, nil, nil
	}

	client := c.httpClient
	if client == nil {
		client = &http.Client{Timeout: defaultTimeout}
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, targetURL, nil)
	if err != nil {
		return nil, nil, fmt.Errorf("create request for %s: %w", targetURL, err)
	}
	req.Header.Set("Accept", "application/json")

	resp, err := client.Do(req)
	if err != nil {
		return nil, nil, fmt.Errorf("fetch %s: %w", targetURL, err)
	}

	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		resp.Body.Close()
		return nil, nil, fmt.Errorf("unexpected HTTP status %d from %s", resp.StatusCode, targetURL)
	}

	cleanup := func() {
		resp.Body.Close()
	}
	return resp.Body, cleanup, nil
}
