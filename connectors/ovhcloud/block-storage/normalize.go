package ovhcloudblockstorage

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"pricing-catalog/pkg/catalog"
)

type catalogFile struct {
	Locale struct {
		CurrencyCode string `json:"currencyCode"`
		Subsidiary   string `json:"subsidiary"`
	} `json:"locale"`
	Addons []addon `json:"addons"`
}

type addon struct {
	PlanCode    string `json:"planCode"`
	Product     string `json:"product"`
	Consumption struct {
		ProrataUnit string `json:"prorataUnit"`
	} `json:"consumptionConfiguration"`
	Configurations []struct {
		Name   string   `json:"name"`
		Values []string `json:"values"`
	} `json:"configurations"`
	Blobs *struct {
		Commercial *struct {
			Price struct {
				Unit string `json:"unit"`
			} `json:"price"`
		} `json:"commercial"`
		Tags      []string `json:"tags"`
		Technical *struct {
			Volume struct {
				Capacity struct {
					Max int64 `json:"max"`
				} `json:"capacity"`
				IOPS struct {
					Guaranteed bool   `json:"guaranteed"`
					Level      int64  `json:"level"`
					Max        int64  `json:"max"`
					Unit       string `json:"unit"`
				} `json:"iops"`
			} `json:"volume"`
			Bandwidth *struct {
				Level float64 `json:"level"`
				Max   int64   `json:"max"`
				Unit  string  `json:"unit"`
			} `json:"bandwidth"`
		} `json:"technical"`
	} `json:"blobs"`
	Pricings []struct {
		Price      *int64 `json:"price"`
		Commitment int    `json:"commitment"`
		Quantity   struct {
			Min int64  `json:"min"`
			Max *int64 `json:"max"`
		} `json:"quantity"`
	} `json:"pricings"`
}

var inScope = regexp.MustCompile(`^(volume|volume-backup)\.`)

// zones maps plan code suffixes to the deployment class they price.
var zones = []struct{ suffix, zone string }{
	{".LZ.AF", "local-zone-af"},
	{".LZ.EU", "local-zone-eu"},
	{".LZ", "local-zone"},
	{".3AZ", "3-az"},
}

// formatPrice converts the integer price (1e-8 currency units) to a decimal
// string without going through floating point.
func formatPrice(v int64) string {
	s := fmt.Sprintf("%d.%08d", v/100_000_000, v%100_000_000)
	return strings.TrimSuffix(strings.TrimRight(s, "0"), ".")
}

func normalize(file catalogFile, url string) ([]catalog.PricingRecord, error) {
	var records []catalog.PricingRecord
	for _, a := range file.Addons {
		if !inScope.MatchString(a.PlanCode) {
			continue
		}
		if len(a.Pricings) == 0 {
			return nil, fmt.Errorf("%s: no pricing", a.PlanCode)
		}

		zone := "standard"
		for _, z := range zones {
			if strings.HasSuffix(a.PlanCode, z.suffix) {
				zone = z.zone
				break
			}
		}
		model, unit := "on-demand", "gib-hour"
		if strings.HasSuffix(a.PlanCode, ".monthly.postpaid") {
			model, unit = "monthly-postpaid", "gib-month"
		}
		attrs := map[string]string{"subsidiary": file.Locale.Subsidiary, "tax": "excluded"}
		if p := a.Consumption.ProrataUnit; p != "" {
			attrs["prorata_unit"] = p
		}

		// Some plans carry no commercial blob; their unit is then inferred.
		declared := ""
		if a.Blobs != nil && a.Blobs.Commercial != nil {
			declared = a.Blobs.Commercial.Price.Unit
		}
		switch {
		case declared == "":
			attrs["billing_unit_source"] = "inferred-from-plan-code"
		case declared == "GiB*h" && unit == "gib-hour", declared == "M/GiB" && unit == "gib-month":
		default:
			return nil, fmt.Errorf("%s: unexpected unit %q", a.PlanCode, declared)
		}

		if a.Blobs != nil {
			if len(a.Blobs.Tags) > 0 {
				attrs["catalog_tags"] = strings.Join(a.Blobs.Tags, ",")
			}
			if t := a.Blobs.Technical; t != nil {
				if v := t.Volume.Capacity.Max; v > 0 {
					attrs["max_capacity_gb"] = strconv.FormatInt(v, 10)
				}
				if i := t.Volume.IOPS; i.Level > 0 {
					attrs["iops_level"] = strconv.FormatInt(i.Level, 10)
					attrs["iops_guaranteed"] = strconv.FormatBool(i.Guaranteed)
					if i.Unit != "" {
						attrs["iops_unit"] = i.Unit
						attrs["iops_max"] = strconv.FormatInt(i.Max, 10)
					}
				}
				if b := t.Bandwidth; b != nil {
					attrs["bandwidth_level"] = strconv.FormatFloat(b.Level, 'f', -1, 64)
					attrs["bandwidth_unit"] = b.Unit
					attrs["bandwidth_max_mb_s"] = strconv.FormatInt(b.Max, 10)
				}
			}
		}
		// The catalog repeats one region list on 3AZ and Local Zone plans, so it
		// is only meaningful on standard plans.
		if zone == "standard" {
			for _, c := range a.Configurations {
				if c.Name == "region" {
					values := slices.Clone(c.Values)
					slices.Sort(values)
					attrs["catalog_regions"] = strings.Join(values, ",")
				}
			}
		}

		for _, p := range a.Pricings {
			if p.Price == nil || *p.Price < 0 {
				return nil, fmt.Errorf("%s: missing or negative price", a.PlanCode)
			}
			if p.Commitment != 0 {
				return nil, fmt.Errorf("%s: unsupported commitment %d", a.PlanCode, p.Commitment)
			}
			var tier *catalog.Tier
			if len(a.Pricings) > 1 {
				tier = &catalog.Tier{StartQuantity: strconv.FormatInt(p.Quantity.Min, 10)}
				if p.Quantity.Max != nil {
					tier.EndQuantity = strconv.FormatInt(*p.Quantity.Max, 10)
				}
			}
			records = append(records, catalog.PricingRecord{
				Provider:          "ovhcloud",
				Product:           "block-storage",
				SKU:               a.PlanCode,
				ProviderProductID: a.Product,
				ProviderSKUID:     a.PlanCode,
				Region:            zone,
				PurchaseModel:     model,
				BillingUnit:       unit,
				PricingDimension:  "storage-capacity",
				Price:             catalog.Money{Amount: formatPrice(*p.Price), Currency: file.Locale.CurrencyCode},
				Tier:              tier,
				Source:            catalog.Source{Type: sourceType, URL: url},
				Attributes:        attrs,
			})
		}
	}
	if len(records) == 0 {
		return nil, errors.New("no block storage plans in catalog")
	}
	slices.SortFunc(records, func(a, b catalog.PricingRecord) int {
		return strings.Compare(catalog.RecordKey(a), catalog.RecordKey(b))
	})
	return records, nil
}
