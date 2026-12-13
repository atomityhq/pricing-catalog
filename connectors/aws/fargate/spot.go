package fargate

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"

	"pricing-catalog/pkg/catalog"
)

const spotSourceURL = "https://dftu77xade0tc.cloudfront.net/fargate-spot-prices.json"

func parseSpotOffer(data []byte) ([]catalog.PricingRecord, error) {
	data = bytes.TrimPrefix(data, []byte{0xEF, 0xBB, 0xBF})

	var offer spotOffer

	if err := json.Unmarshal(data, &offer); err != nil {
		return nil, fmt.Errorf("decode Spot offer: %w", err)
	}

	var records []catalog.PricingRecord

	for _, item := range offer.Prices {

		var dimension, unit, architecture string

		switch item.Unit {
		case "vCPU-Hours":
			dimension = "vcpu"
			unit = "vCPU-hour"
			architecture = "x86"

		case "GB-Hours":
			dimension = "memory"
			unit = "GB-hour"
			architecture = "x86"

		case "ARM-vCPU-Hours":
			dimension = "vcpu"
			unit = "vCPU-hour"
			architecture = "arm"

		case "ARM-GB-Hours":
			dimension = "memory"
			unit = "GB-hour"
			architecture = "arm"

		default:
			return nil, fmt.Errorf(
				"unsupported Spot unit: %s", item.Unit,
			)
		}

		if item.ID == "" {
			return nil, fmt.Errorf("missing Spot price ID")
		}

		region := item.Attributes["aws:region"]

		if region == "" {
			return nil, fmt.Errorf(
				"missing region for Spot ID %s", item.ID,
			)
		}

		if len(item.Price) == 0 {
			return nil, fmt.Errorf(
				"missing price for Spot ID %s", item.ID,
			)
		}

		for currency, amount := range item.Price {

			decimal, err := normalizeSpotDecimal(amount)

			if err != nil {
				return nil, fmt.Errorf(
					"Spot ID %s: %w", item.ID, err,
				)
			}

			record := catalog.PricingRecord{
				Provider:         "aws",
				Product:          "Fargate",
				SKU:              "spot:" + item.ID,
				Region:           region,
				PurchaseModel:    "spot",
				BillingUnit:      unit,
				PricingDimension: dimension,

				Dimensions: map[string]string{
					"operating_system": "linux",
					"architecture":     architecture,
					"currency":         currency,
				},

				Price: catalog.Money{
					Amount:   decimal,
					Currency: currency,
				},

				Source: catalog.Source{
					Type: "aws_fargate_spot",
					URL:  spotSourceURL,
				},

				Attributes: map[string]string{
					"source_id":   item.ID,
					"source_unit": item.Unit,
					"description": item.Attributes["aws:label"],
				},
			}

			records = append(records, record)
		}
	}

	if len(records) == 0 {
		return nil, fmt.Errorf("no Spot pricing records found")
	}

	catalog.SortRecords(records)

	if err := catalog.ValidateRecords(records); err != nil {
		return nil, fmt.Errorf("validate Spot records: %w", err)
	}

	return records, nil
}

// Convert scientific notation without floating-point rounding.
func normalizeSpotDecimal(value string) (string, error) {
	parts := strings.Split(strings.ToLower(value), "e")

	if len(parts) > 2 {
		return "", fmt.Errorf("invalid decimal: %s", value)
	}

	mantissa := strings.Split(parts[0], ".")

	if len(mantissa) > 2 || mantissa[0] == "" {
		return "", fmt.Errorf("invalid decimal: %s", value)
	}

	digits := strings.Join(mantissa, "")

	for _, ch := range digits {
		if ch < '0' || ch > '9' {
			return "", fmt.Errorf("invalid decimal: %s", value)
		}
	}

	if len(parts) == 1 {
		return value, nil
	}

	exponent, err := strconv.Atoi(parts[1])

	if err != nil || exponent < -1000 || exponent > 1000 {
		return "", fmt.Errorf("invalid exponent: %s", value)
	}

	position := len(mantissa[0]) + exponent

	if position <= 0 {
		return "0." + strings.Repeat("0", -position) + digits, nil
	}

	if position >= len(digits) {
		return digits + strings.Repeat("0", position-len(digits)), nil
	}

	return digits[:position] + "." + digits[position:], nil
}
