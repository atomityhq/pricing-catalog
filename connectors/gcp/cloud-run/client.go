package cloudrun

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
)

const maxPages = 100

func decodeResponse(r io.Reader) (apiResponse, error) {
	var response apiResponse
	decoder := json.NewDecoder(r)
	err := decoder.Decode(&response)
	if err != nil {
		return apiResponse{}, fmt.Errorf("decoder error: %w", err)
	}
	var extra json.RawMessage
	err = decoder.Decode(&extra)

	if err == nil {
		return apiResponse{}, fmt.Errorf("unexpected extra JSON value")
	}

	if err != io.EOF {
		return apiResponse{}, fmt.Errorf("invalid trailing data: %w", err)
	}
	return response, nil
}

func (c *Connector) fetchPage(ctx context.Context, pageToken string) (apiResponse, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.catalogURL, nil)
	if err != nil {
		return apiResponse{}, fmt.Errorf("request error: %w", err)
	}
	query := req.URL.Query()
	query.Set("currencyCode", "USD")
	query.Set("pageSize", "5000")
	if pageToken != "" {
		query.Set("pageToken", pageToken)
	}
	req.URL.RawQuery = query.Encode()
	req.Header.Set("Accept", "application/json")
	req.Header.Set("X-Goog-Api-Key", c.apiKey)
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return apiResponse{}, fmt.Errorf("request error: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return apiResponse{}, fmt.Errorf("Google Billing API returned status %d", resp.StatusCode)
	}
	return decodeResponse(resp.Body)
}

func (c *Connector) fetchSKUs(ctx context.Context) ([]sku, error) {
	var skus []sku
	var pageToken string
	seenTokens := make(map[string]struct{})
	for page := 0; page < maxPages; page++ {
		response, err := c.fetchPage(ctx, pageToken)
		if err != nil {
			return nil, fmt.Errorf("fetch SKU page: %w", err)
		}
		skus = append(skus, response.SKUs...)
		if response.NextPageToken == "" {
			return skus, nil
		}
		if _, exists := seenTokens[response.NextPageToken]; exists {
			return nil, fmt.Errorf("repeated pagination token")
		}
		seenTokens[response.NextPageToken] = struct{}{}
		pageToken = response.NextPageToken
	}
	return nil, fmt.Errorf("pagination limit exceeded: %d pages", maxPages)
}
