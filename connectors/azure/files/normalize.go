package files

import (
	"fmt"
	"math/big"
	"strings"
	"time"

	"pricing-catalog/pkg/catalog"
)

func Normalize(item PriceItem) (catalog.PricingRecord, error) {
	var purchaseModel string

	switch item.Type {
	case "Consumption":
		purchaseModel = "on_demand"
	case "Reservation":
		purchaseModel = "reserved"
	default:
		return catalog.PricingRecord{}, fmt.Errorf(
			"unsupported price type: %s", item.Type,
		)
	}

	amount, err := priceDecimal(item.Price.String())
	if err != nil {
		return catalog.PricingRecord{}, err
	}

	record := catalog.PricingRecord{
		Provider:          "azure",
		Product:           item.ProductName,
		SKU:               item.SKUName,
		ProviderProductID: item.ProductID,
		ProviderSKUID:     item.SKUID,
		Region:            item.Region,
		PurchaseModel:     purchaseModel,
		BillingUnit:       item.Unit,
		PricingDimension:  pricingDimension(item.MeterName),

		Price: catalog.Money{
			Amount:   amount,
			Currency: item.Currency,
		},

		Dimensions: pricingDimensions(item),

		Attributes: map[string]string{
			"meter_id":   item.MeterID,
			"meter_name": item.MeterName,
		},

		Source: catalog.Source{
			Type: "azure_retail_prices_api",
			URL:  "https://prices.azure.com/api/retail/prices",
		},
	}

	if purchaseModel == "reserved" {
		if item.ReservationTerm == "" {
			return catalog.PricingRecord{}, fmt.Errorf(
				"missing reservation term",
			)
		}

		record.Dimensions["reservation_term"] = item.ReservationTerm
	}

	if item.EffectiveStart != "" {
		date, err := time.Parse(time.RFC3339, item.EffectiveStart)
		if err != nil {
			return catalog.PricingRecord{}, fmt.Errorf(
				"invalid effective start date: %w", err,
			)
		}
		record.EffectiveFrom = &date
	}

	if item.EffectiveEnd != "" {
		date, err := time.Parse(time.RFC3339, item.EffectiveEnd)
		if err != nil {
			return catalog.PricingRecord{}, fmt.Errorf(
				"invalid effective end date: %w", err,
			)
		}
		record.EffectiveTo = &date
	}

	return record, nil
}

func priceDecimal(raw string) (string, error) {
	value, ok := new(big.Rat).SetString(raw)
	if !ok || value.Sign() < 0 {
		return "", fmt.Errorf("invalid price: %q", raw)
	}

	precision, exact := value.FloatPrec()
	if !exact {
		return "", fmt.Errorf("price is not a finite decimal")
	}

	return value.FloatString(precision), nil
}

func pricingDimension(name string) string {
	name = strings.ToLower(name)

	switch {
	case strings.Contains(name, "overflow snapshot"):
		return "overflow_snapshot"

	case strings.Contains(name, "soft-deleted"):
		return "soft_deleted"

	case strings.Contains(name, "provisioned storage"):
		return "provisioned_storage"

	case strings.Contains(name, "provisioned iops"):
		return "provisioned_iops"

	case strings.Contains(name, "provisioned throughput"):
		return "provisioned_throughput"

	case strings.Contains(name, "burst transactions"):
		return "burst_transactions"

	case strings.Contains(name, "burst bandwidth"):
		return "burst_bandwidth"

	case strings.Contains(name, "data stored"):
		return "storage"

	case strings.Contains(name, "write operations"):
		return "write_operations"

	case strings.Contains(name, "read operations"):
		return "read_operations"

	case strings.Contains(name, "list operations"):
		return "list_operations"

	case strings.Contains(name, "other operations"):
		return "other_operations"

	case strings.Contains(name, "protocol operations"):
		return "protocol_operations"

	case strings.Contains(name, "delete operations"):
		return "delete_operations"

	case strings.Contains(name, "metadata"):
		return "metadata"

	case strings.Contains(name, "data retrieval"):
		return "data_retrieval"

	case strings.Contains(name, "snapshot"):
		return "snapshot"

	case strings.Contains(name, "provisioned"):
		return "provisioned_storage"

	default:
		return "other"
	}
}

func pricingDimensions(item PriceItem) map[string]string {
	dims := map[string]string{
		"azure_sku": item.SKUName,
		"meter_id":  item.MeterID,
	}

	switch item.ProductName {
	case "Files", "Files v2":
		dims["storage_type"] = "hdd"
		dims["billing_model"] = "pay_as_you_go"

	case "Premium Files":
		dims["storage_type"] = "ssd"
		dims["billing_model"] = "provisioned_v1"

	case "Azure Files Provisioned v2":
		dims["billing_model"] = "provisioned_v2"
	}

	for _, word := range strings.Fields(
		strings.ToLower(item.SKUName),
	) {
		switch word {
		case "lrs", "zrs", "grs", "gzrs":
			dims["redundancy"] = word

		case "hot", "cool":
			dims["access_tier"] = word

		case "hdd", "ssd":
			dims["storage_type"] = word
		}
	}

	if item.ProductName == "Files v2" &&
		strings.HasPrefix(item.SKUName, "Standard ") {
		dims["access_tier"] = "transaction_optimized"
	}

	if strings.HasSuffix(strings.ToLower(item.MeterName), " free") {
		dims["allowance"] = "free"
	}
	return dims
}
