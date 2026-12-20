package files

import (
	"fmt"
	"math/big"
	"sort"

	"pricing-catalog/pkg/catalog"
)

func NormalizeItems(items []PriceItem) ([]catalog.PricingRecord, error) {
	type entry struct {
		record catalog.PricingRecord
		start  *big.Rat
	}

	groups := make(map[string][]entry)

	for _, item := range items {
		record, err := Normalize(item)
		if err != nil {
			return nil, err
		}

		start, ok := new(big.Rat).SetString(item.TierMinimum.String())
		if !ok || start.Sign() < 0 {
			return nil, fmt.Errorf("invalid tier minimum: %s", item.TierMinimum)
		}

		key := catalog.RecordKey(record)
		groups[key] = append(groups[key], entry{record, start})
	}

	var records []catalog.PricingRecord

	for _, group := range groups {
		sort.Slice(group, func(i, j int) bool {
			return group[i].start.Cmp(group[j].start) < 0
		})

		for i, e := range group {
			if i > 0 && e.start.Cmp(group[i-1].start) == 0 {
				return nil, fmt.Errorf("duplicate pricing tier")
			}

			start, err := decimalString(e.start)
			if err != nil {
				return nil, err
			}

			tier := &catalog.Tier{StartQuantity: start}

			if i+1 < len(group) {
				tier.EndQuantity, err = decimalString(group[i+1].start)
				if err != nil {
					return nil, err
				}
			}

			e.record.Tier = tier
			records = append(records, e.record)
		}
	}

	catalog.SortRecords(records)
	return records, nil
}

func decimalString(value *big.Rat) (string, error) {
	precision, exact := value.FloatPrec()
	if !exact {
		return "", fmt.Errorf("quantity cannot be represented as a decimal")
	}
	return value.FloatString(precision), nil
}
