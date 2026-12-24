package ovhcloudblockstorage

import (
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"

	"pricing-catalog/pkg/catalog"
)

const (
	// scopeProductPrefix selects block storage add-ons. It covers volumes
	// (classic, high-speed, high-speed-gen2, plus -luks / -multiattach
	// variants), volume snapshots and volume backup storage. Instance
	// snapshots ("publiccloud-snapshot"), file share snapshots and database
	// backups use other product names and are out of scope.
	scopeProductPrefix = "publiccloud-volume-"

	// priceScale: catalog prices are integers in units of 10^-8 of the
	// currency. This is not stated by the catalog; it was derived by matching
	// the catalog against OVHcloud's published hourly rates (for example
	// Classic 4200 <-> 0.000042 per GiB-hour). See DESIGN.md.
	priceScale = 8

	// globalRegion is used because the catalog does not tie a price to a
	// region; see DESIGN.md.
	globalRegion = "global"

	purchaseModelOnDemand = "on_demand"

	unitGiBHour  = "GiB-hour"
	unitGiBMonth = "GiB-month"
)

var (
	digitsPattern  = regexp.MustCompile(`^[0-9]+$`)
	decimalPattern = regexp.MustCompile(`^(0|[1-9][0-9]*)(\.[0-9]+)?$`)
)

// classification is what the plan code and product say about an add-on.
type classification struct {
	product     string // canonical product name
	dimension   string // canonical pricing dimension
	volumeType  string // classic | high-speed | high-speed-gen2; empty for snapshot/backup
	encrypted   bool
	multiAttach bool
	deployment  string // standard | 3az | lz | lz-eu | lz-af
	billing     string // hourly | monthly
}

// normalize converts the catalog response into canonical records. It returns
// an error rather than skipping anything inside the block storage scope that
// it does not understand, so a catalog change fails the refresh instead of
// silently dropping or misreading prices.
func normalize(resp catalogResponse, optionCurrency, sourceURL string) ([]catalog.PricingRecord, error) {
	currency, err := resolveCurrency(resp.Locale, optionCurrency)
	if err != nil {
		return nil, err
	}

	var records []catalog.PricingRecord
	for _, a := range resp.Addons {
		if !strings.HasPrefix(a.Product, scopeProductPrefix) {
			continue
		}
		addonRecords, err := normalizeAddon(a, currency, sourceURL)
		if err != nil {
			return nil, fmt.Errorf("add-on %s: %w", a.PlanCode, err)
		}
		records = append(records, addonRecords...)
	}

	if len(records) == 0 {
		return nil, fmt.Errorf("no block storage add-ons (product prefix %q) found in catalog", scopeProductPrefix)
	}
	return records, nil
}

func resolveCurrency(locale *catalogLocale, option string) (string, error) {
	declared := ""
	if locale != nil {
		declared = locale.CurrencyCode
	}
	switch {
	case declared == "" && option == "":
		return "", fmt.Errorf("catalog declares no currency (locale.currencyCode); set one with WithCurrency")
	case declared != "" && option != "" && declared != option:
		return "", fmt.Errorf("catalog currency %q does not match configured currency %q", declared, option)
	case declared != "":
		return declared, nil
	default:
		return option, nil
	}
}

func normalizeAddon(a addon, currency, sourceURL string) ([]catalog.PricingRecord, error) {
	cls, err := classify(a)
	if err != nil {
		return nil, err
	}
	if len(a.Pricings) != 1 {
		return nil, fmt.Errorf("expected exactly one price entry, got %d", len(a.Pricings))
	}

	p := a.Pricings[0]
	if p.Type != "consumption" || !slices.Contains(p.Capacities, "consumption") {
		return nil, fmt.Errorf("unsupported price entry type %q capacities %v", p.Type, p.Capacities)
	}
	if p.Phase != 0 || p.Commitment != 0 || p.Mode != "default" {
		return nil, fmt.Errorf("unsupported price entry: phase=%d commitment=%d mode=%q", p.Phase, p.Commitment, p.Mode)
	}

	var unit string
	switch cls.billing {
	case "hourly":
		if p.IntervalUnit != "none" {
			return nil, fmt.Errorf("hourly plan has interval unit %q, want \"none\"", p.IntervalUnit)
		}
		unit = unitGiBHour
	case "monthly":
		if p.IntervalUnit != "month" || p.Interval != 1 {
			return nil, fmt.Errorf("monthly plan has interval %d %q, want 1 month", p.Interval, p.IntervalUnit)
		}
		unit = unitGiBMonth
	}

	amount, err := scaledDecimal(p.Price)
	if err != nil {
		return nil, fmt.Errorf("price: %w", err)
	}
	tier, err := tierFor(p.Quantity)
	if err != nil {
		return nil, err
	}

	attributes := map[string]string{}
	setIf(attributes, "invoice_name", a.InvoiceName)
	setIf(attributes, "billing_strategy", a.ConsumptionConfiguration.BillingStrategy)
	setIf(attributes, "prorata_unit", a.ConsumptionConfiguration.ProrataUnit)
	if p.Tax != "" {
		tax, err := scaledDecimal(p.Tax)
		if err != nil {
			return nil, fmt.Errorf("tax: %w", err)
		}
		attributes["tax_amount"] = tax
	}
	setIf(attributes, "listed_regions", listedRegions(a))
	addTechnicalAttributes(attributes, a.Blobs)

	dimensions := map[string]string{"deployment": cls.deployment}
	if cls.volumeType != "" {
		dimensions["volume_type"] = cls.volumeType
		dimensions["encryption"] = "none"
		if cls.encrypted {
			dimensions["encryption"] = "luks"
		}
		dimensions["multi_attach"] = strconv.FormatBool(cls.multiAttach)
	}

	return []catalog.PricingRecord{{
		Provider:          providerName,
		Product:           cls.product,
		SKU:               a.PlanCode,
		ProviderProductID: a.Product,
		ProviderSKUID:     a.PlanCode,
		Region:            globalRegion,
		PurchaseModel:     purchaseModelOnDemand,
		BillingUnit:       unit,
		PricingDimension:  cls.dimension,
		Dimensions:        dimensions,
		Price:             catalog.Money{Amount: amount, Currency: currency},
		Tier:              tier,
		Source:            catalog.Source{Type: sourceType, URL: sourceURL},
		Attributes:        attributes,
	}}, nil
}

// classify derives product kind, variant flags, deployment and billing model
// from the product name and plan code.
func classify(a addon) (classification, error) {
	base := strings.TrimPrefix(a.Product, scopeProductPrefix)

	var cls classification
	switch {
	case strings.HasSuffix(base, "-luks"):
		cls.encrypted = true
		base = strings.TrimSuffix(base, "-luks")
	case strings.HasSuffix(base, "-multiattach"):
		cls.multiAttach = true
		base = strings.TrimSuffix(base, "-multiattach")
	}

	switch base {
	case "classic", "high-speed", "high-speed-gen2":
		cls.product = "Block Storage Volume"
		cls.dimension = "storage"
		cls.volumeType = base
	case "snapshot":
		cls.product = "Block Storage Snapshot"
		cls.dimension = "snapshot_storage"
	case "backup-storage":
		cls.product = "Block Storage Backup"
		cls.dimension = "backup_storage"
	default:
		return cls, fmt.Errorf("unsupported block storage product %q", a.Product)
	}
	if cls.volumeType == "" && (cls.encrypted || cls.multiAttach) {
		return cls, fmt.Errorf("product %q: encryption/multi-attach only apply to volumes", a.Product)
	}

	deployment, billing, err := parsePlanCode(a.PlanCode)
	if err != nil {
		return cls, err
	}
	cls.deployment = deployment
	cls.billing = billing
	return cls, nil
}

// parsePlanCode reads the deployment and billing model from the plan code
// suffix:
//
//	<name>.consumption[.3AZ|.LZ|.LZ.EU|.LZ.AF]  hourly
//	<name>.monthly.postpaid                    monthly (legacy)
func parsePlanCode(planCode string) (deployment, billing string, err error) {
	parts := strings.Split(planCode, ".")

	if n := len(parts); n >= 2 && parts[n-2] == "monthly" && parts[n-1] == "postpaid" {
		return "standard", "monthly", nil
	}

	idx := slices.Index(parts, "consumption")
	if idx < 0 {
		return "", "", fmt.Errorf("unrecognized plan code %q", planCode)
	}
	switch suffix := strings.Join(parts[idx+1:], "."); suffix {
	case "":
		return "standard", "hourly", nil
	case "3AZ":
		return "3az", "hourly", nil
	case "LZ":
		return "lz", "hourly", nil
	case "LZ.EU":
		return "lz-eu", "hourly", nil
	case "LZ.AF":
		return "lz-af", "hourly", nil
	default:
		return "", "", fmt.Errorf("unrecognized deployment suffix %q in plan code %q", suffix, planCode)
	}
}

// scaledDecimal converts a catalog integer price (units of 10^-priceScale)
// into an exact decimal string using string arithmetic only.
func scaledDecimal(n json.Number) (string, error) {
	s := n.String()
	if !digitsPattern.MatchString(s) {
		return "", fmt.Errorf("must be a non-negative integer, got %q", s)
	}

	s = strings.TrimLeft(s, "0")
	if s == "" {
		return "0", nil
	}
	if len(s) <= priceScale {
		s = strings.Repeat("0", priceScale+1-len(s)) + s
	}

	whole := s[:len(s)-priceScale]
	frac := strings.TrimRight(s[len(s)-priceScale:], "0")
	if frac == "" {
		return whole, nil
	}
	return whole + "." + frac, nil
}

// tierFor returns a canonical tier only for a real quantity range. Every
// price in the current catalog is a single open-ended entry starting at 1,
// which is not tiering and is left without a Tier.
func tierFor(q quantity) (*catalog.Tier, error) {
	start := q.Min.String()
	if !decimalPattern.MatchString(start) {
		return nil, fmt.Errorf("invalid quantity.min %q", start)
	}
	if q.Max == nil {
		if start == "1" {
			return nil, nil
		}
		return &catalog.Tier{StartQuantity: start}, nil
	}
	end := q.Max.String()
	if !decimalPattern.MatchString(end) {
		return nil, fmt.Errorf("invalid quantity.max %q", end)
	}
	return &catalog.Tier{StartQuantity: start, EndQuantity: end}, nil
}

func listedRegions(a addon) string {
	for _, cfg := range a.Configurations {
		if cfg.Name != "region" || len(cfg.Values) == 0 {
			continue
		}
		regions := slices.Clone(cfg.Values)
		sort.Strings(regions)
		return strings.Join(regions, ",")
	}
	return ""
}

func addTechnicalAttributes(attrs map[string]string, b *blobs) {
	if b == nil || b.Technical == nil {
		return
	}
	t := b.Technical

	if t.Volume != nil {
		if t.Volume.Capacity != nil {
			setIf(attrs, "capacity_max", t.Volume.Capacity.Max.String())
		}
		if io := t.Volume.IOPS; io != nil {
			attrs["iops_guaranteed"] = strconv.FormatBool(io.Guaranteed)
			setIf(attrs, "iops_level", io.Level.String())
			setIf(attrs, "iops_unit", io.Unit)
			setIf(attrs, "iops_max", io.Max.String())
			setIf(attrs, "iops_max_unit", io.MaxUnit)
		}
	}
	if bw := t.Bandwidth; bw != nil {
		attrs["bandwidth_guaranteed"] = strconv.FormatBool(bw.Guaranteed)
		setIf(attrs, "bandwidth_level", bw.Level.String())
		setIf(attrs, "bandwidth_unit", bw.Unit)
		setIf(attrs, "bandwidth_max", bw.Max.String())
		setIf(attrs, "bandwidth_max_unit", bw.MaxUnit)
	}
}

func setIf(m map[string]string, key, value string) {
	if value != "" {
		m[key] = value
	}
}
