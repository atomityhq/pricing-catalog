package ovhcloudblockstorage

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"time"

	"pricing-catalog/pkg/catalog"
)

const (
	providerName      = "ovhcloud"
	connectorName     = "ovhcloud-block-storage"
	defaultBaseURL    = "https://api.ovh.com/v1/order/catalog/public/cloud"
	defaultSubsidiary = "GB"
	sourceType        = "ovhcloud_order_catalog"
)

var subsidiaryPattern = regexp.MustCompile(`^[A-Z]{2}$`)

// Option configures a Connector.
type Option func(*Connector)

// WithReader makes the connector decode the catalog from r instead of
// calling the OVHcloud API. Used by tests with captured fixtures. A reader is
// consumed by one Fetch call, so create a new Connector per fetch.
func WithReader(r io.Reader) Option {
	return func(c *Connector) { c.reader = r }
}

// WithBaseURL overrides the catalog endpoint (without query string).
func WithBaseURL(baseURL string) Option {
	return func(c *Connector) { c.baseURL = baseURL }
}

// WithHTTPClient sets the HTTP client used for live requests.
func WithHTTPClient(client *http.Client) Option {
	return func(c *Connector) {
		if client != nil {
			c.httpClient = client
		}
	}
}

// WithSubsidiary selects the OVHcloud subsidiary (two-letter code such as
// "GB", "FR", "US"). The subsidiary determines the catalog currency.
func WithSubsidiary(subsidiary string) Option {
	return func(c *Connector) { c.subsidiary = subsidiary }
}

// WithCurrency sets the ISO currency code to use when the catalog response
// carries no locale information (for example a trimmed capture). If the
// response does declare a currency, the two must agree.
func WithCurrency(currency string) Option {
	return func(c *Connector) { c.currency = currency }
}

// Connector fetches OVHcloud Public Cloud Block Storage prices and normalizes
// them into canonical pricing records.
type Connector struct {
	baseURL    string
	subsidiary string
	currency   string
	httpClient *http.Client
	reader     io.Reader
}

// New creates a Connector. By default it reads the live public catalog for
// the GB subsidiary; no credentials are needed.
func New(opts ...Option) *Connector {
	c := &Connector{
		baseURL:    defaultBaseURL,
		subsidiary: defaultSubsidiary,
		httpClient: &http.Client{Timeout: 60 * time.Second},
	}
	for _, opt := range opts {
		opt(c)
	}
	return c
}

// Name returns the connector identifier.
func (c *Connector) Name() string { return connectorName }

// Fetch loads the catalog, keeps the block storage add-ons, and returns the
// canonical records in deterministic order. Any fetch, decode or
// normalization problem is returned as an error; the connector never returns
// a partial catalog.
func (c *Connector) Fetch(ctx context.Context) ([]catalog.PricingRecord, error) {
	if !subsidiaryPattern.MatchString(c.subsidiary) {
		return nil, fmt.Errorf("invalid subsidiary %q: want a two-letter uppercase code", c.subsidiary)
	}

	resp, err := c.load(ctx)
	if err != nil {
		return nil, fmt.Errorf("load catalog: %w", err)
	}

	sourceURL, err := c.catalogURL()
	if err != nil {
		return nil, err
	}

	records, err := normalize(resp, c.currency, sourceURL)
	if err != nil {
		return nil, fmt.Errorf("normalize catalog: %w", err)
	}

	slices.SortFunc(records, func(a, b catalog.PricingRecord) int {
		return cmp.Compare(catalog.RecordKey(a), catalog.RecordKey(b))
	})
	return records, nil
}

// catalogURL is the canonical URL recorded as the source of every record.
func (c *Connector) catalogURL() (string, error) {
	u, err := url.Parse(c.baseURL)
	if err != nil {
		return "", fmt.Errorf("parse catalog URL: %w", err)
	}
	q := u.Query()
	q.Set("ovhSubsidiary", c.subsidiary)
	u.RawQuery = q.Encode()
	return u.String(), nil
}

func (c *Connector) load(ctx context.Context) (catalogResponse, error) {
	var resp catalogResponse

	if c.reader != nil {
		if err := ctx.Err(); err != nil {
			return resp, err
		}
		if err := json.NewDecoder(c.reader).Decode(&resp); err != nil {
			return resp, fmt.Errorf("decode reader source: %w", err)
		}
		return resp, nil
	}

	endpoint, err := c.catalogURL()
	if err != nil {
		return resp, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return resp, fmt.Errorf("create request: %w", err)
	}
	req.Header.Set("Accept", "application/json")

	httpResp, err := c.httpClient.Do(req)
	if err != nil {
		return resp, fmt.Errorf("execute request: %w", err)
	}
	defer httpResp.Body.Close()

	if httpResp.StatusCode != http.StatusOK {
		return resp, fmt.Errorf("unexpected status %d from OVHcloud catalog", httpResp.StatusCode)
	}
	if err := json.NewDecoder(httpResp.Body).Decode(&resp); err != nil {
		return resp, fmt.Errorf("decode response: %w", err)
	}
	return resp, nil
}
