# OVHcloud Public Cloud Compute Connector Design

## Scope

This connector normalizes the OVHcloud Public Cloud **compute instance** pricing
surface:

- instance flavors across General Purpose, Compute, Memory, Storage Optimized,
  GPU, Discovery and Metal families, including legacy billable flavors;
- hourly (`consumption`) and monthly (`monthly.postpaid`) billing;
- regional deployment modes: 1-AZ, 3-AZ and Local Zones;
- bundled Windows flavors (`win-*`) and the separate Windows Server vCore
  licence addon;
- local-storage addons referenced by instance flavors.

It stays inside `connectors/ovhcloud/compute/` and emits canonical
`catalog.PricingRecord` values; the snapshot pipeline validates, sorts and
persists them unchanged.

## Authoritative Source

The connector reads the **OVHcloud public catalog API** for Public Cloud:

- **Endpoint**: `https://eu.api.ovh.com/1.0/order/catalog/public/cloud?ovhSubsidiary=FR`
- **Source type**: `ovh-public-catalog-api`
- **Market**: France (`FR`), EUR, net of VAT (`locale.taxRate: 20` is never
  applied)
- **Authentication**: none

The catalog JSON is the public ordering feed behind OVHcloud checkout. It is
the authoritative structured source for plan codes, integer prices, billing
intervals, units, region availability and technical flavor specifications. The
marketing price pages are rendered, rounded, geo-converted and omit parts of
the catalog, so they are not ingested.

Prices are **integers scaled by `1e-8`** for every row (for example raw
`10180000` is `0.1018 EUR/hour` and raw `14_580` is `0.0001458 EUR/GiB-hour`).
The per-addon `precision` value varies and is not the scale; `formattedPrice`,
`tax` and `taxRate` are intentionally ignored.

Product semantics come from OVHcloud documentation:

| Topic | Documentation |
|---|---|
| Instance families, flavors, hourly/monthly billing, 1-AZ/3-AZ/Local Zones, Windows images | `docs.ovhcloud.com/en/guides/public-cloud/compute/key-concepts` |
| Hourly vs monthly billing rules and third-generation monthly exception | `docs.ovhcloud.com/en/guides/account-and-service-management/managing-billing-payments-and-services/changing-hourly-monthly-billing` |
| Monthly commitment is billed per commenced month and prorated when switched mid-month | `docs.ovhcloud.com/en/guides/public-cloud/compute/faq-change-of-monthly-billing-method` |
| 1-AZ / 3-AZ / Local Zone resilience, availability and relative cost | `docs.ovhcloud.com/en/guides/public-cloud/cross-functional/deployment-modes-comparison-resilience-details` |
| Local Zone compute capabilities and limitations | `docs.ovhcloud.com/en/guides/public-cloud/compute/local-zones-capabilities-limitations` |
| Savings Plans scope and billing model | `docs.ovhcloud.com/en/guides/public-cloud/cross-functional/savings-plans` |
| Flavor definition and Reserved Capacity discount model | `docs.ovhcloud.com/en/guides/public-cloud/cross-functional/introduction-about-instances` and `docs.ovhcloud.com/en/guides/public-cloud/compute/compute-reserved-capacity` |

`New(WithReader(r))` decodes a captured payload without network access.
`New(WithHTTPClient(c))` performs live refreshes and `WithSourceURL(u)`
overrides the endpoint. `Source.URL` records the endpoint actually used. The
response is capped at 32 MiB.

## Pricing Model

### In-scope products

The shared Public Cloud catalog contains many products. The connector selects
three explicitly:

| Catalog `product` | `PricingDimension` | Meaning |
|---|---|---|
| `publiccloud-instance` | `instance` | Base instance flavor price |
| `publiccloud-windows-vcore-license` | `license` | Windows Server per-vCore-hour licence |
| `publiccloud-local-storage-*` | `local_storage` | Local storage attached to an instance |

Everything else in the catalog is out of scope.

### Billing and deployment suffixes

Instance `planCode` values encode billing and deployment in the suffix:

| Suffix pattern | Billing | Deployment | Canonical unit |
|---|---|---|---|
| `<flavor>.consumption` | hourly | 1-AZ | `hour` |
| `<flavor>.consumption.3AZ` | hourly | 3-AZ | `hour` |
| `<flavor>.consumption.LZ.EU` | hourly | Local Zone | `hour` |
| `<flavor>.consumption.LZ.EUROZONE` | hourly | Local Zone | `hour` |
| `<flavor>.consumption.LZ.AF` | hourly | Local Zone | `hour` |
| `<flavor>.monthly.postpaid` | monthly | 1-AZ | `month` |

A flavor's hourly and monthly rows are different provider SKUs and different
commercial commitments: hourly is pay-as-you-go per commenced hour, while
monthly is payable per commenced month (with mid-month proration). Both are
preserved rather than folded together. OVHcloud documents that third-generation
flavors do not expose the ordinary monthly option; the connector emits exactly
the monthly SKUs the catalog publishes.

Each supported addon row must have `intervalUnit` `hour` or `month`. For
instances this is checked against the suffix billing mode so a catalog change
cannot silently produce a wrong `billing_mode`/unit pair.

`LZ.EU`, `LZ.EUROZONE` and `LZ.AF` carry different prices in the catalog (for
example `b3-16` is `0.1023` in 1-AZ/3-AZ/`LZ.EU`/`LZ.EUROZONE` and `0.186` in
`LZ.AF`). All three scopes are preserved as separate SKUs and dimensions.

### Licence and local storage addons

- **Windows licence**: `instance.windows-vcore-license.hour.consumption` has
  product `publiccloud-windows-vcore-license`, raw unit `vCore*h`, and is
  emitted with `BillingUnit: vCore-hour`. Bundled Windows instance flavors
  (`win-*`) remain separate `instance` records with
  `operating_system=windows`, so a consumer can compare bundled and BYOL/base
  Linux pricing plus the separate licence charge.
- **Local storage**: positive-priced `publiccloud-local-storage-*` addons are
  emitted with `BillingUnit: GiB-hour` and the generation dimension. The gen3
  positive addon is a real charge; `gen4` and `free` aliases are zero-priced
  and are not emitted (see Exclusions).

### Tiers

The connector handles multi-row tiered addons generically: rows must share a
phase and have contiguous quantity ranges, with a `null` maximum only on the
final tier. Each row becomes a canonical record with a `Tier`. In the captured
FR catalog every in-scope compute addon has a single pricing row, so emitted
compute records have `Tier: nil`; the tier path is covered by a synthetic unit
test for forward compatibility.

### Regions and market

Catalog prices are market-level, not per-region currency amounts. Region
availability is published in `configurations[name=region].values`; the
connector sets `Region: "global"` and preserves the sorted codes in the
`available_regions` attribute. Deployment mode and Local Zone scope are
first-class `Dimensions`, so 1-AZ, 3-AZ and Local Zone prices never collide.
Some SKUs (notably new-generation flavors and GPU rows) publish no region
configuration; those records omit `available_regions` rather than guessing.

The connector is intentionally pinned to FR/EUR: the URL requests
`ovhSubsidiary=FR`, and a payload with another subsidiary or currency is
rejected with `errUnexpectedMarket`. This keeps the EUR price and `market`
attribute unambiguous. Other markets and VAT-inclusive amounts are not
represented.

## Mapping Decisions

| Canonical field | Source | Normalization |
|---|---|---|
| `Provider` | constant | `ovhcloud` |
| `Product` | constant | `OVHcloud Public Cloud Instances` for all three in-scope products; `ProviderProductID`/`PricingDimension` preserve the product distinction |
| `SKU` / `ProviderSKUID` | `addon.planCode` | Stable provider ordering key, e.g. `b3-16.consumption.LZ.AF` |
| `ProviderProductID` | `addon.product` | e.g. `publiccloud-instance`, `publiccloud-windows-vcore-license`, `publiccloud-local-storage-gen3-gb` |
| `Region` | derived | `global`; availability in `available_regions` |
| `PurchaseModel` | derived | `on_demand` for every row (`pricingType: consumption`, `commitment: 0`, no promotions) |
| `BillingUnit` | `pricings[].intervalUnit` + product | `hour`/`month` for instances, `vCore-hour` for licence, `GiB-hour` for local storage |
| `PricingDimension` | derived | `instance`, `license`, `local_storage` |
| `Price` | `pricings[].price` | Exact decimal `price / 100000000`; currency `EUR`; never a float |
| `Tier` | `pricings[].quantity` | Emitted only when an addon has multiple pricing rows |
| `EffectiveFrom` / `EffectiveTo` | — | `nil`; the catalog publishes no validity dates |
| `Source` | constants | `ovh-public-catalog-api` and the endpoint used |

### Dimensions

| Dimension | Values | Applies to |
|---|---|---|
| `billing_mode` | `hourly`, `monthly` | every record |
| `flavor` | e.g. `b3-16`, `c2-7`, `win-c2-7`, `a100-180` | instance |
| `flavor_series` | e.g. `b3`, `c2`, `r3`, `a100` | instance |
| `instance_family` | `general_purpose`, `compute`, `memory`, `storage_optimized`, `gpu`, `discovery`, `metal` | instance when derivable |
| `deployment_mode` | `1az`, `3az`, `local_zone` | instance |
| `local_zone_scope` | `LZ.EU`, `LZ.EUROZONE`, `LZ.AF` | Local Zone instance |
| `operating_system` | `linux`, `windows` (raw `technical.os.family`) | instance and licence |
| `license_model` | `vcore` | licence |
| `storage_type` | `local_storage` | local storage |
| `storage_generation` | `gen3`, `gen4`, `free` | local storage when present |

`instance_family` comes from the catalog's `commercial.brickSubtype`
(`general-purpose` → `general_purpose`, `cpu` → `compute`, `ram` → `memory`,
`iops` → `storage_optimized`, `discovery` → `discovery`, `metal` → `metal`) or
`commercial.brick == gpu`. Known series prefixes (`b*`, `c*`, `r*`, `i1`,
`d2`, `bm`) are used only as a fallback. Legacy rows with no commercial blob
(such as `eg-*` and `ks-*`) keep `flavor`/`flavor_series` and their `legacy`
tag but omit `instance_family` rather than guess.

### Attributes

Raw provider metadata is retained only when present, so unitless legacy rows do
not invent values:

- Provider metadata: `invoice_name`, `pricing_type`, `pricing_strategy`,
  `pricing_mode`, `interval_unit_raw`, `addon_tags`.
- Billing metadata: `billing_strategy`, `prorata_unit`, `ping_end_policy`,
  `price_unit_raw`, `price_interval_raw`, `commercial_name`,
  `commercial_brick`, `commercial_brick_subtype`.
- Derived: `market`, `price_is_net_of_vat`, `available_regions` (sorted,
  comma-separated), `optional_addon_skus` (the license/local-storage addon
  references declared by the base instance's `addonFamilies`, sorted).
- Technical specification (flattened scalar attributes): technical name, OS
  family, CPU cores/threads/model/type/brand/frequency, memory size/unit, GPU
  model/count/memory/interface, bandwidth and vRack levels/flags, storage RAID
  and disk summary, and extra NVMe disk summary. Disk summaries preserve count,
  capacity, technology, interface and IOPS when published.

## Scope Decisions and Exclusions

| Excluded / skipped | Reason |
|---|---|
| Zero-priced in-scope addons | The catalog contains unpublished/placeholder flavors (`b4`/`c4`/`r4`, `Mi-XXL-256`, zero `metal.eg-*`) and zero-priced `local-storage-gen4`/`free` aliases. Zero rows carry no `active` tag, and emitting them as billable free offers would misrepresent placeholders; only positive published rates are emitted. |
| `publiccloud-instance-option-dc-adp`, `publiccloud-instance-option-managed-kubernetes-node` | Instance software/managed-service options, not base instance, Windows OS licence or local storage pricing. |
| `publiccloud-storage`, `publiccloud-snapshot`, `publiccloud-bandwidth-*` | Block/object storage, snapshots and bandwidth are separate Public Cloud services, covered by other domains, not instance pricing. |
| Databases, AI, networking and other `publiccloud-*` products | Separate services in the shared catalog. |
| Savings Plans / Reserved Capacity | The public catalog exposes only base instance tags such as `savings_plans`; it publishes no standalone recurring Savings Plan or Reserved Capacity price rows. The tags are preserved, but those commitment quotes are not represented as synthetic SKUs. |
| VAT (`tax`, `taxRate`) | Catalog prices are net; canonical prices are emitted net with `price_is_net_of_vat=true`. |
| `formattedPrice`, `precision` | Rounded/rendered hints; exact integer `price / 1e8` is authoritative. |
| Other markets/currencies | One pinned FR/EUR market per snapshot; `RecordKey` excludes currency, so a single market is deliberate. |

Legacy positive-priced flavors (for example `eg-*`, `hg-*`, `ks-*`, `sp-*`,
`vps-*`) are retained because they are still real billable SKUs with their own
prices and `legacy` tag; consumers can filter on `addon_tags`.

## Assumptions and Limitations

1. **Global market price, region availability.** The catalog does not publish
   different currency amounts for ordinary 1-AZ regions; deployment-mode and
   Local Zone differences are encoded in plan-code suffixes and are preserved
   as separate SKUs. Region codes are availability metadata, not price keys.
2. **Local Zone mapping is opaque.** The catalog identifies Local Zone price
   scopes as `LZ.EU`, `LZ.EUROZONE` and `LZ.AF` but does not map them to named
   cities/Local Zones; those scope labels are preserved verbatim. Local Zone
   features and restrictions (for example no GPU/Metal/Windows images, no
   vRack, no Savings Plans) are documented provider constraints and are not
   synthesized into per-flavor availability booleans.
3. **Zero-priced rows are ambiguous.** A zero price can mean a placeholder for
   an unreleased flavor or a genuinely free alias. Because the catalog does not
   mark them billable/active in a way that separates these cases, all zero rows
   are omitted. This is safer than publishing false zero-cost instances.
4. **Savings Plans / Reserved Capacity are not quoted here.** Only
   pay-as-you-go hourly and standard monthly postpaid catalog rows are
   normalized. Commitment pricing requires provider-specific plan configuration
   and is outside the public catalog payload.
5. **No effective dates or promotions.** The catalog publishes neither per-row
   validity dates nor compute promotions; `EffectiveFrom`/`EffectiveTo` are
   `nil`, and any future non-empty `promotions` should be researched before
   ingestion.
6. **Legacy and future schema drift.** Unknown products, unsupported plan-code
   suffixes, missing rows or unexpected units fail the refresh with a wrapped
   `connector.SourceError`, while unrelated products are ignored. Legacy rows
   without commercial blobs retain raw identifiers and tags but no guessed
   family or unit strings.
7. **VAT and official invoice rounding.** Prices are net exact decimals. The
   provider's rendered price and invoice presentation may round differently.

## Testing

`testdata/catalog.json` is a deterministic trimmed capture of the FR catalog
containing 31 addons that normalize to **22 canonical records**:

- 20 instance records covering all documented families
  (General Purpose, Compute, Memory, Storage Optimized, GPU, Discovery, Metal)
  plus legacy flavors, 1-AZ / 3-AZ / Local Zone scopes, hourly and monthly
  billing, Linux and bundled Windows OS, and GPU/NVMe technical specs;
- 1 Windows vCore-hour licence record;
- 1 local-storage gen3 record;
- exclusion witnesses: zero-priced placeholder/free aliases (`b4`, `Mi`,
  local-storage `free`/`gen4`) and out-of-scope positive/zero products
  (`dc-adp` option, block storage, snapshot, bandwidth).

Coverage includes exact record mapping (instance, monthly Windows, licence,
local storage), `1e-8` price formatting, record counts and dimension
distributions, deployment/local-zone price differences, optional addon links,
GPU attributes, zero/out-of-scope exclusions, synthetic tier extraction and
tier validation errors, market/unit/suffix/billing/price error paths,
determinism and the generic connector contract via
`testkit.AssertConnectorContract`.

```bash
go test -v ./connectors/ovhcloud/compute/...
make check
make validate-example
```

Refresh a fixture from the live source with:

```bash
curl -sS 'https://eu.api.ovh.com/1.0/order/catalog/public/cloud?ovhSubsidiary=FR' \
  -o connectors/ovhcloud/compute/testdata/catalog.json
```

The shipped fixture is trimmed to the representative addons listed above; the
normalizer was also verified against the complete captured FR payload
(318 positive-priced in-scope records).
