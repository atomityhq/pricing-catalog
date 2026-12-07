package fargate

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
)

type spotMetadata struct {
	Copyright     string `json:"copyright"`
	Disclaimer    string `json:"disclaimer"`
	FormatVersion string `json:"format:version"`
	SourceVersion string `json:"source:version"`
}

type spotPriceEntry struct {
	ID         string            `json:"id"`
	Unit       string            `json:"unit"`
	Price      map[string]string `json:"price"`
	Attributes map[string]string `json:"attributes"`
}

type spotPriceFeed struct {
	Metadata spotMetadata     `json:"metadata"`
	Prices   []spotPriceEntry `json:"prices"`
}

func decodeSpotFile(ctx context.Context, r io.Reader) (spotPriceFeed, error) {
	if err := ctx.Err(); err != nil {
		return spotPriceFeed{}, err
	}

	var feed spotPriceFeed
	dec := json.NewDecoder(r)
	if err := dec.Decode(&feed); err != nil {
		return spotPriceFeed{}, fmt.Errorf("spot JSON: %w", err)
	}
	if err := validateSpotFeed(feed); err != nil {
		return spotPriceFeed{}, err
	}
	return feed, nil
}

func parseSpotObjectFromFirstKey(ctx context.Context, dec *json.Decoder, firstKey string) (spotPriceFeed, error) {
	var feed spotPriceFeed
	var sawPrices bool

	handleKey := func(key string) error {
		switch key {
		case "metadata":
			if err := dec.Decode(&feed.Metadata); err != nil {
				return fmt.Errorf("spot JSON: decoding metadata: %w", err)
			}
		case "prices":
			sawPrices = true
			if err := dec.Decode(&feed.Prices); err != nil {
				return fmt.Errorf("spot JSON: decoding prices: %w", err)
			}
		default:
			if err := skipValue(dec); err != nil {
				return fmt.Errorf("spot JSON: skipping key %q: %w", key, err)
			}
		}
		return nil
	}

	if err := handleKey(firstKey); err != nil {
		return spotPriceFeed{}, err
	}

	for dec.More() {
		if err := ctx.Err(); err != nil {
			return spotPriceFeed{}, err
		}
		tok, err := dec.Token()
		if err != nil {
			return spotPriceFeed{}, fmt.Errorf("spot JSON: reading key: %w", err)
		}
		key, ok := tok.(string)
		if !ok {
			return spotPriceFeed{}, fmt.Errorf("spot JSON: expected string key, got %T", tok)
		}
		if err := handleKey(key); err != nil {
			return spotPriceFeed{}, err
		}
	}

	tok, err := dec.Token()
	if err != nil {
		return spotPriceFeed{}, fmt.Errorf("spot JSON: expected closing '}': %w", err)
	}
	if delim, ok := tok.(json.Delim); !ok || delim != '}' {
		return spotPriceFeed{}, fmt.Errorf("spot JSON: expected '}', got %v", tok)
	}

	if !sawPrices {
		return spotPriceFeed{}, fmt.Errorf("spot JSON: missing 'prices' array")
	}
	if err := validateSpotFeed(feed); err != nil {
		return spotPriceFeed{}, err
	}
	return feed, nil
}

func validateSpotFeed(feed spotPriceFeed) error {
	if len(feed.Prices) == 0 {
		return fmt.Errorf("spot JSON: 'prices' list is empty")
	}
	return nil
}
