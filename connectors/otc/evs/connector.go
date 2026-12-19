package otcevs

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"pricing-catalog/pkg/catalog"
)

const (
	providerName      = "otc"
	connectorName     = "otc-evs"
	defaultBaseURL    = "https://calculator.otc-service.com/en/open-telekom-price-api/"
	defaultSourceType = "otc_price_calculator_api"
	defaultPageSize   = 100
)

// defaultServices are the calculator service identifiers this connector reads.
// EVS is the primary disk catalog; VBS and CBR contribute volume-backup rows.
func defaultServices() []string {
	return []string{"evs", "vbs", "cbr"}
}

// Option configures a Connector.
type Option func(*Connector)

// WithBaseURL overrides the Price Calculator endpoint (tests use httptest).
func WithBaseURL(baseURL string) Option {
	return func(c *Connector) {
		if trimmed := strings.TrimSpace(baseURL); trimmed != "" {
			c.baseURL = trimmed
		}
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

// WithReader decodes a captured API envelope from r instead of calling HTTP.
func WithReader(r io.Reader) Option {
	return func(c *Connector) {
		c.reader = r
	}
}

// WithServices replaces the calculator services fetched on the live path.
func WithServices(services ...string) Option {
	return func(c *Connector) {
		if len(services) > 0 {
			c.services = slices.Clone(services)
		}
	}
}

// Connector fetches and normalizes OTC EVS (and related volume backup) pricing.
type Connector struct {
	baseURL    string
	httpClient *http.Client
	reader     io.Reader
	services   []string
}

// New creates an OTC EVS connector.
func New(opts ...Option) *Connector {
	c := &Connector{
		baseURL:    defaultBaseURL,
		httpClient: &http.Client{Timeout: 30 * time.Second},
		services:   defaultServices(),
	}
	for _, opt := range opts {
		opt(c)
	}
	return c
}

// Name returns the stable connector identifier.
func (c *Connector) Name() string { return connectorName }

// Fetch loads OTC pricing rows and returns canonical records.
func (c *Connector) Fetch(ctx context.Context) ([]catalog.PricingRecord, error) {
	products, err := c.loadProducts(ctx)
	if err != nil {
		return nil, fmt.Errorf("load products: %w", err)
	}

	records, err := normalize(products)
	if err != nil {
		return nil, fmt.Errorf("normalize products: %w", err)
	}

	slices.SortFunc(records, func(a, b catalog.PricingRecord) int {
		return cmp.Compare(catalog.RecordKey(a), catalog.RecordKey(b))
	})
	return records, nil
}

func (c *Connector) loadProducts(ctx context.Context) ([]otcProduct, error) {
	if c.reader != nil {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		default:
		}
		var env apiEnvelope
		if err := json.NewDecoder(c.reader).Decode(&env); err != nil {
			return nil, fmt.Errorf("decode reader source: %w", err)
		}
		return flattenResult(env.Response.Result)
	}
	return c.fetchAll(ctx)
}

func (c *Connector) fetchAll(ctx context.Context) ([]otcProduct, error) {
	var all []otcProduct
	limitFrom := 0

	for {
		page, stats, err := c.fetchPage(ctx, limitFrom)
		if err != nil {
			return nil, err
		}
		all = append(all, page...)

		if stats.MaxPages <= 0 || stats.CurrentPage >= stats.MaxPages {
			break
		}
		if stats.RecordsPerPage <= 0 {
			break
		}
		limitFrom += stats.RecordsPerPage
	}
	return all, nil
}

func (c *Connector) fetchPage(ctx context.Context, limitFrom int) ([]otcProduct, apiStats, error) {
	u, err := url.Parse(c.baseURL)
	if err != nil {
		return nil, apiStats{}, fmt.Errorf("parse endpoint: %w", err)
	}

	q := u.Query()
	for _, svc := range c.services {
		q.Add("serviceName[]", svc)
	}
	q.Set("limitMax", strconv.Itoa(defaultPageSize))
	q.Set("limitFrom", strconv.Itoa(limitFrom))
	q.Set("responseFormat", "json")
	u.RawQuery = q.Encode()

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return nil, apiStats{}, fmt.Errorf("create request: %w", err)
	}
	req.Header.Set("Accept", "application/json")

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, apiStats{}, fmt.Errorf("execute request: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, apiStats{}, fmt.Errorf("unexpected status %d from OTC API", resp.StatusCode)
	}

	var env apiEnvelope
	if err := json.NewDecoder(resp.Body).Decode(&env); err != nil {
		return nil, apiStats{}, fmt.Errorf("decode response: %w", err)
	}

	code := strings.ToLower(strings.TrimSpace(env.Response.Code))
	if code != "" && code != "success" {
		return nil, apiStats{}, fmt.Errorf("otc api error: %s", env.Response.Message)
	}

	products, err := flattenResult(env.Response.Result)
	if err != nil {
		return nil, apiStats{}, err
	}
	return products, env.Response.Stats, nil
}

func flattenResult(result map[string]json.RawMessage) ([]otcProduct, error) {
	var out []otcProduct
	for service, raw := range result {
		var products []otcProduct
		if err := json.Unmarshal(raw, &products); err != nil {
			// Some responses nest a single object; try one product.
			var one otcProduct
			if err2 := json.Unmarshal(raw, &one); err2 != nil {
				return nil, fmt.Errorf("decode service %q: %w", service, err)
			}
			if strings.TrimSpace(one.ID) != "" {
				if one.ProductIDParameter == "" {
					one.ProductIDParameter = service
				}
				out = append(out, one)
			}
			continue
		}
		for i := range products {
			if products[i].ProductIDParameter == "" {
				products[i].ProductIDParameter = service
			}
			out = append(out, products[i])
		}
	}
	return out, nil
}
