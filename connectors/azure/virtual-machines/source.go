// Package azurevirtualmachines implements the pricing-catalog connector for
// the Azure Virtual Machines retail price feed.
//
// Provider-specific decoding, pagination and normalization stay inside this
// package. The generic catalog validation and snapshot pipeline remain the
// responsibility of the repository.
package azurevirtualmachines

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
)

// Source response shapes. Fields are named exactly as in the Azure Retail
// Prices API; optional fields decode to their Go zero value.
type pricePage struct {
	Items        []sourceItem `json:"Items"`
	NextPageLink string       `json:"NextPageLink"`
}

type sourceItem struct {
	CurrencyCode         string              `json:"currencyCode"`
	TierMinimumUnits     decimal             `json:"tierMinimumUnits"`
	ReservationTerm      string              `json:"reservationTerm"`
	RetailPrice          decimal             `json:"retailPrice"`
	UnitPrice            decimal             `json:"unitPrice"`
	ArmRegionName        string              `json:"armRegionName"`
	Location             string              `json:"location"`
	EffectiveStartDate   string              `json:"effectiveStartDate"`
	EffectiveEndDate     string              `json:"effectiveEndDate"`
	MeterID              string              `json:"meterId"`
	MeterName            string              `json:"meterName"`
	ProductID            string              `json:"productId"`
	SKUID                string              `json:"skuId"`
	AvailabilityID       *string             `json:"availabilityId"`
	ProductName          string              `json:"productName"`
	SKUName              string              `json:"skuName"`
	ServiceName          string              `json:"serviceName"`
	ServiceID            string              `json:"serviceId"`
	ServiceFamily        string              `json:"serviceFamily"`
	UnitOfMeasure        string              `json:"unitOfMeasure"`
	Type                 string              `json:"type"`
	IsPrimaryMeterRegion *bool               `json:"isPrimaryMeterRegion"`
	ArmSkuName           string              `json:"armSkuName"`
	SavingsPlan          []sourceSavingsPlan `json:"savingsPlan"`
}

type sourceSavingsPlan struct {
	UnitPrice   decimal `json:"unitPrice"`
	RetailPrice decimal `json:"retailPrice"`
	Term        string  `json:"term"`
}

// decimal keeps provider numbers as exact decimal strings. It accepts JSON
// numbers and JSON strings, including exponent notation, without ever routing
// a price through float64.
type decimal string

var decimalSyntax = regexp.MustCompile(`^([+-]?)([0-9]+)(?:\.([0-9]+))?(?:[eE]([+-]?[0-9]+))?$`)

func (d *decimal) UnmarshalJSON(data []byte) error {
	raw := strings.TrimSpace(string(data))
	if raw == "" || raw == "null" {
		*d = ""
		return nil
	}

	if strings.HasPrefix(raw, `"`) {
		var text string
		if err := json.Unmarshal(data, &text); err != nil {
			return fmt.Errorf("decode decimal string: %w", err)
		}
		raw = strings.TrimSpace(text)
		if raw == "" {
			*d = ""
			return nil
		}
	}

	normalized, err := normalizeDecimal(raw)
	if err != nil {
		return err
	}
	*d = decimal(normalized)
	return nil
}

func normalizeDecimal(raw string) (string, error) {
	parts := decimalSyntax.FindStringSubmatch(raw)
	if parts == nil {
		return "", fmt.Errorf("invalid decimal %q", raw)
	}

	exponent := 0
	if parts[4] != "" {
		parsed, err := strconv.Atoi(parts[4])
		if err != nil || parsed < -1000 || parsed > 1000 {
			return "", fmt.Errorf("decimal exponent out of supported range: %q", raw)
		}
		exponent = parsed
	}

	digits := parts[2] + parts[3]
	scale := len(parts[3]) - exponent
	var value string

	switch {
	case scale <= 0:
		integer := new(big.Int)
		integer.SetString(digits, 10)
		value = integer.String() + strings.Repeat("0", -scale)
	case scale > len(digits):
		value = "0." + strings.Repeat("0", scale-len(digits)) + digits
	default:
		split := len(digits) - scale
		integer := strings.TrimLeft(digits[:split], "0")
		if integer == "" {
			integer = "0"
		}
		value = integer + "." + digits[split:]
	}

	if parts[1] == "-" {
		value = "-" + value
	}
	return value, nil
}

func isZeroDecimal(value string) bool {
	value = strings.TrimSpace(value)
	if !strings.Contains(value, ".") {
		return value == "0" || value == "-0"
	}
	value = strings.TrimRight(strings.TrimRight(value, "0"), ".")
	return value == "0" || value == "-0"
}

// fetchAllItems pages through the API until NextPageLink is absent. A failure
// on any page aborts the entire fetch; partial catalogs are never returned as
// success.
func (c *Connector) fetchAllItems(ctx context.Context) ([]sourceItem, error) {
	next, err := c.firstPageURL()
	if err != nil {
		return nil, err
	}

	visited := make(map[string]struct{})
	pageNumber := 0
	var items []sourceItem

	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}

		if _, seen := visited[next]; seen {
			return nil, fmt.Errorf("pagination cycle detected at %q", next)
		}
		visited[next] = struct{}{}
		pageNumber++

		page, err := c.fetchPage(ctx, next)
		if err != nil {
			return nil, fmt.Errorf("page %d (%s): %w", pageNumber, next, err)
		}
		items = append(items, page.Items...)

		if strings.TrimSpace(page.NextPageLink) == "" {
			return items, nil
		}

		next, err = c.validatePageURL(page.NextPageLink)
		if err != nil {
			return nil, fmt.Errorf("invalid NextPageLink %q: %w", page.NextPageLink, err)
		}
	}
}

func (c *Connector) firstPageURL() (string, error) {
	u, err := url.Parse(c.endpoint)
	if err != nil {
		return "", fmt.Errorf("parse endpoint %q: %w", c.endpoint, err)
	}
	if !u.IsAbs() || u.Host == "" {
		return "", fmt.Errorf("endpoint %q must be an absolute URL", c.endpoint)
	}

	query := u.Query()
	if query.Get("api-version") == "" {
		query.Set("api-version", defaultAPIVersion)
	}
	if query.Get("$filter") == "" {
		query.Set("$filter", vmFilter)
	}
	u.RawQuery = query.Encode()
	return u.String(), nil
}

// validatePageURL only allows following links to the same API origin/path as
// the configured endpoint. This prevents an unexpected NextPageLink from
// sending authenticated-adjacent requests to an arbitrary host.
func (c *Connector) validatePageURL(raw string) (string, error) {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return "", fmt.Errorf("parse URL: %w", err)
	}
	if !u.IsAbs() || u.Host == "" || u.User != nil {
		return "", fmt.Errorf("URL must be absolute and contain no user information")
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return "", fmt.Errorf("unsupported URL scheme %q", u.Scheme)
	}

	base, err := url.Parse(c.endpoint)
	if err != nil {
		return "", fmt.Errorf("parse endpoint: %w", err)
	}
	if !strings.EqualFold(u.Hostname(), base.Hostname()) {
		return "", fmt.Errorf("host %q does not match endpoint host %q", u.Hostname(), base.Hostname())
	}
	if effectivePort(u) != effectivePort(base) {
		return "", fmt.Errorf("port of %q does not match endpoint", raw)
	}
	if u.Path != base.Path {
		return "", fmt.Errorf("path %q does not match endpoint path %q", u.Path, base.Path)
	}
	return u.String(), nil
}

func effectivePort(u *url.URL) string {
	if port := u.Port(); port != "" {
		return port
	}
	if u.Scheme == "https" {
		return "443"
	}
	if u.Scheme == "http" {
		return "80"
	}
	return ""
}

func (c *Connector) fetchPage(ctx context.Context, pageURL string) (*pricePage, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, pageURL, nil)
	if err != nil {
		return nil, fmt.Errorf("create request: %w", err)
	}
	req.Header.Set("Accept", "application/json")

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("execute request: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		return nil, fmt.Errorf("unexpected HTTP status %d", resp.StatusCode)
	}

	page, err := decodePage(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("decode response: %w", err)
	}
	return &page, nil
}

// decodeFixture accepts one captured API page. NextPageLink is intentionally
// ignored for reader-backed fixtures: they are self-contained snapshots and
// must never trigger network requests.
func decodeFixture(r io.Reader) ([]sourceItem, error) {
	page, err := decodePage(r)
	if err != nil {
		return nil, fmt.Errorf("decode fixture: %w", err)
	}
	return page.Items, nil
}

func decodePage(r io.Reader) (pricePage, error) {
	var page pricePage
	if err := json.NewDecoder(r).Decode(&page); err != nil {
		return page, err
	}
	return page, nil
}
