package rds

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"regexp"
	"time"

	"pricing-catalog/pkg/catalog"
)

type regionEntry struct {
	Code string `json:"regionCode"`
	Path string `json:"currentVersionUrl"`
}

type offer struct {
	FormatVersion string                                `json:"formatVersion"`
	OfferCode     string                                `json:"offerCode"`
	Version       string                                `json:"version"`
	Products      map[string]product                    `json:"products"`
	Terms         map[string]map[string]map[string]term `json:"terms"`
}

type product struct {
	SKU        string            `json:"sku"`
	Family     string            `json:"productFamily"`
	Attributes map[string]string `json:"attributes"`
}

type term struct {
	SKU           string               `json:"sku"`
	Code          string               `json:"offerTermCode"`
	EffectiveDate string               `json:"effectiveDate"`
	Attributes    map[string]string    `json:"termAttributes"`
	Rates         map[string]priceRate `json:"priceDimensions"`
}

type priceRate struct {
	Code        string            `json:"rateCode"`
	Unit        string            `json:"unit"`
	Description string            `json:"description"`
	Begin       string            `json:"beginRange"`
	End         string            `json:"endRange"`
	Amounts     map[string]string `json:"pricePerUnit"`
	AppliesTo   []string          `json:"appliesTo"`
}

var regionPattern = regexp.MustCompile(`^[a-z]{2}(-[a-z0-9]+)+-[0-9]+$`)

func validRegion(value string) bool { return regionPattern.MatchString(value) }

func validVersion(value string) bool {
	_, err := time.Parse("20060102150405", value)
	return err == nil
}

func regionalPath(version, region string) string {
	return offerPath + version + "/" + region + "/index.json"
}

func readOffer(ctx context.Context, reader io.Reader, version, region string) ([]catalog.PricingRecord, error) {
	var data offer
	if err := decodeJSON(reader, maxOfferBytes, &data); err != nil {
		return nil, fmt.Errorf("decode RDS offer: %w", err)
	}
	if data.FormatVersion != "v1.0" || data.OfferCode != "AmazonRDS" || !validVersion(data.Version) {
		return nil, fmt.Errorf("invalid RDS offer header (format %q, service %q, version %q)", data.FormatVersion, data.OfferCode, data.Version)
	}
	if version != "" && version != data.Version {
		return nil, fmt.Errorf("offer version %s does not match index version %s", data.Version, version)
	}
	if len(data.Products) == 0 || len(data.Terms) == 0 {
		return nil, fmt.Errorf("RDS offer has no products or terms")
	}
	return normalize(ctx, data, region)
}

func decodeJSON(reader io.Reader, limit int64, out any) error {
	input := &io.LimitedReader{R: reader, N: limit + 1}
	decoder := json.NewDecoder(input)
	err := decoder.Decode(out)
	if err == nil {
		var extra json.RawMessage
		switch trailing := decoder.Decode(&extra); trailing {
		case io.EOF:
		case nil:
			err = fmt.Errorf("multiple JSON values")
		default:
			err = trailing
		}
	}
	if input.N == 0 {
		return fmt.Errorf("JSON exceeds %d bytes", limit)
	}
	return err
}
