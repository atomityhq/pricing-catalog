# OVHcloud Object Storage Connector Design

## Source

The connector reads the **OVHcloud public catalog API** for Public Cloud:

- **Endpoint**: `https://eu.api.ovh.com/1.0/order/catalog/public/cloud?ovhSubsidiary=FR`
- **Source type**: `ovh-public-catalog-api`
- **Market**: France (`FR`), EUR, net of VAT (`taxRate: 20` is never applied)
- **Authentication**: none

It is the public JSON feed behind OVHcloud ordering and billing, and the only
source that publishes plan codes, exact integer prices, billing units,
ISO-8601 intervals and tier bounds together. The rendered price page is used
only to corroborate semantics ("Outgoing public traffic: Free"): it is
geolocated, FX-converted, rounded and exposes a subset of the catalog (one
Local Zone row instead of three).

Semantics come from the documentation, not the catalog:

| Topic | Source |
|---|---|
| Classes, deployment modes, minimum durations, retrieval rules | `docs.ovhcloud.com/en/guides/storage-and-backup/object-storage/s3-choosing-the-right-storage-class-for-your-needs` |
| Region codes and per-class availability | `docs.ovhcloud.com/en/guides/storage-and-backup/object-storage/s3-location` |
| 1-AZ / 3-AZ / Local Zone behaviour | `docs.ovhcloud.com/en/guides/storage-and-backup/object-storage/s3-regions-comparison` |
| Billing granularity, tier arithmetic, early-deletion formula | `help.ovhcloud.com/csm/en-public-cloud-storage-s3-faq?id=kb_article_view&sysparm_article=KB0059679` |

`New(WithReader(r))` decodes a captured payload, so tests need no network.
`New(WithHTTPClient(c))` performs live refreshes. `Source.URL` is the endpoint
actually used.

## Pricing Model

Five classes, each with a fixed deployment mode and retention rule:

| Class | `storage_class` | Deployment | Minimum | Retrieval |
|---|---|---|---|---|
| High Performance | `high_performance` | 1-AZ | none | none |
| Standard | `standard` | 1-AZ, 3-AZ, Local Zone | none | none |
| Infrequent Access | `infrequent_access` | 1-AZ, 3-AZ | 730 h (30 d) | per GiB fetched |
| Active Archive | `active_archive` | 3-AZ | 2 190 h (90 d) | per GiB fetched |
| Cold Archive | `cold_archive` | 3-AZ, Paris only | 4 380 h (180 d) | per GiB restored |

**Storage** is billed per GiB-hour at 1 GiB granularity. The monthly figure on
the website is `hourly × 730`, not a second price. Prices are integers scaled
by `1e-8` (`price / 100 000 000`), never by `10^-precision`.

Standard 3-AZ is the only tiered SKU:

| Tier | Range (GiB-hours) | Raw `price` | EUR / GiB-hour |
|---|---:|---:|---:|
| 1 | 1 … 37 376 000 | 1 917 | 0.00001917 |
| 2 | 37 376 001 … 373 760 000 | 1 712 | 0.00001712 |
| 3 | 373 760 001 … open | 1 506 | 0.00001506 |

The first bound is the documented `50 × 1024 × 730`.

**Retrieval** costs `0.004`/GiB for Infrequent Access (both deployments),
`0.018`/GiB for Active Archive (`get-object`) and `0.009`/GiB for Cold Archive
(`restore`).

**Minimum duration** is charged as
`(max(0, min_hours - stored_hours)) × hourly_rate`. The catalog exposes one
unitless `earlydelete_*` addon per affected class and deployment, mirroring its
storage rate; the connector emits it as `GiB-hour` with the minimum-duration
metadata.

**Outgoing traffic** is free. The catalog models it as zero-priced
`bandwidth_*_out` addons; the connector emits the nine that carry a `GiB` unit
so the zero is explicit. Ingress and internal rows are not customer-billed and
are not emitted. Cold Archive has only unitless aliases, so it has no egress
record; the absence is documented rather than manufactured.

**Purchase model** is `on_demand` for every record: all rows are
`pricingType: "consumption"` with `commitment: 0`, `phase: 0`, and no addon in
the catalog carries a promotion.

## Scope

Neither obvious grouping is a scope boundary. The `storage` plan family (81
plan codes) includes image storage, API calls and non-3-AZ aliases; the
`brick == "storage"` set (53 addons) includes legacy Swift and legacy Cold
Archive and omits the early-deletion addons. The connector therefore applies
an explicit allow list of 27 plan codes. It emits whichever allow-listed
addons are present and errors only if none are, so a provider deprecation costs
one price rather than the whole refresh; the tests pin the full 29-record,
27-SKU surface, so drift still fails CI.

### Storage (10 addons → 12 records)

| `planCode` | Class | Deployment | EUR / GiB-hour |
|---|---|---|---:|
| `storage-standard.consumption` | Standard | 1-AZ | 0.00000972 |
| `storage-standard.consumption.LZ` | Standard | Local Zone `LZ` | 0.00000972 |
| `storage-standard.consumption.LZ.EU` | Standard | Local Zone `LZ.EU` | 0.0000275 |
| `storage-standard.consumption.LZ.AF` | Standard | Local Zone `LZ.AF` | 0.00004932 |
| `storage-standard-3AZ.consumption` | Standard | 3-AZ | 0.00001917 / 0.00001712 / 0.00001506 |
| `storage-high-perf.consumption` | High Performance | 1-AZ | 0.000025 |
| `storage-standard-ia.consumption` | Infrequent Access | 1-AZ | 0.00000548 |
| `storage-standard-ia-3AZ.consumption` | Infrequent Access | 3-AZ | 0.00001301 |
| `storage-glacier-ir-3AZ.consumption` | Active Archive | 3-AZ | 0.00000617 |
| `storage-deep-archive-3AZ.consumption` | Cold Archive | 3-AZ | 0.00000228 |

### Retrieval and early deletion (8 addons → 8 records)

| `planCode` | Dimension | Deployment | Unit | EUR |
|---|---|---|---|---:|
| `retrieval_storage-standard-ia.consumption` | `retrieval` | 1-AZ | GiB | 0.004 |
| `retrieval_storage-standard-ia-3AZ.consumption` | `retrieval` | 3-AZ | GiB | 0.004 |
| `retrieval_storage-glacier-ir-3AZ.consumption` | `retrieval` | 3-AZ | GiB | 0.018 |
| `deep-archive-restore-3AZ.consumption` | `retrieval` | 3-AZ | GiB | 0.009 |
| `earlydelete_storage-standard-ia.consumption` | `early_deletion` | 1-AZ | GiB-hour | 0.00000548 |
| `earlydelete_storage-standard-ia-3AZ.consumption` | `early_deletion` | 3-AZ | GiB-hour | 0.00001301 |
| `earlydelete_storage-glacier-ir-3AZ.consumption` | `early_deletion` | 3-AZ | GiB-hour | 0.00000617 |
| `earlydelete_storage-deep-archive-3AZ.consumption` | `early_deletion` | 3-AZ | GiB-hour | 0.00000228 |

### Egress (9 addons → 9 records, all 0 EUR / GiB)

`bandwidth_storage-standard_out`, `-standard-3AZ_out`, `-standard-ia_out`,
`-standard-ia-3AZ_out`, `-high-perf_out`, `-glacier-ir-3AZ_out`, and the
`-standard_out` Local Zone variants (`.LZ`, `.LZ.EU`, `.LZ.AF`) — all
`.consumption`, all with a `GiB` unit.

**27 addons → 29 canonical records** (Standard 3-AZ contributes three tiers).

### Exclusions, by family

| Family | Reason |
|---|---|
| `*.monthly.postpaid` | The same rate expressed per GiB-month; would double-represent one price |
| `storage.consumption`, `archive.*`, `bandwidth_storage[._]*`, `bandwidth_archive_*` | Legacy Swift-era product, region-configured, different prices |
| `coldarchive.*` | Legacy dedicated Cold Archive (176 vs 228); superseded by the class SKU |
| Non-3-AZ archive aliases (`storage-glacier-ir`, `storage-deep-archive`, matching `retrieval_*`, `deep-archive-restore`, `earlydelete_*`) | Docs restrict both archive classes to 3-AZ; aliases duplicate prices without a unit |
| `restored-storage_*` | Standard rate applied to restored objects; already represented by the Standard storage record |
| `storage-api-call*`, `*_in*`, `*_internal*`, unitless egress aliases | Zero-priced and/or unitless; not a billable dimension |
| `image.*` | Image-registry storage, not object storage |
| VAT, other markets | Prices are net; `RecordKey` has no market component |

## Mapping Decisions

| Canonical field | Source | Normalization |
|---|---|---|
| `Provider` / `Product` | constants | `"ovhcloud"` / `"OVHcloud Object Storage"` |
| `SKU` / `ProviderSKUID` | `addon.planCode` | The provider's stable key, e.g. `storage-standard-3AZ.consumption` |
| `ProviderProductID` | `addon.product` | `publiccloud-storage`, or `publiccloud-bandwidth-storage-out` for egress |
| `Region` | derived | `"global"`: one price per class, no region configuration |
| `PurchaseModel` | derived | `"on_demand"` |
| `BillingUnit` | `blobs.commercial.price.unit` | `GiB*h` → `GiB-hour`, `GiB` → `GiB`; early deletion derives `GiB-hour` |
| `PricingDimension` | derived | `storage`, `retrieval`, `early_deletion`, `data_transfer` |
| `Dimensions` | derived | `storage_class`, `deployment_mode`, optional `local_zone_scope`, `direction`, `retrieval_type` |
| `Price` | `pricings[].price` | Integer / `1e8` as an exact decimal string; currency from `locale.currencyCode` (`EUR`) |
| `Tier` | `pricings[].quantity` | Only when an addon has more than one pricing row; `null` max is open-ended |
| `EffectiveFrom` / `EffectiveTo` | — | `nil`; the catalog publishes no validity dates |
| `Source` | constants | `ovh-public-catalog-api` + the endpoint actually used |

### Dimensions

| Dimension | Values | Applies to |
|---|---|---|
| `storage_class` | `standard`, `high_performance`, `infrequent_access`, `active_archive`, `cold_archive` | every record |
| `deployment_mode` | `1az`, `3az`, `local_zone` | every record |
| `local_zone_scope` | `LZ`, `LZ.EU`, `LZ.AF` | Local Zone storage and egress |
| `direction` | `out` | egress |
| `retrieval_type` | `get_object`, `restore` | retrieval |

### Attributes

Provider metadata: `invoice_name`, `commercial_name`, `brick_subtype`,
`price_unit_raw`, `price_interval_raw`, `pricing_strategy`, `pricing_mode`,
`billing_strategy`, `prorata_unit` — each emitted only when the source provides
it, because the early-deletion addons carry no `blobs` at all. Derived:
`available_regions`, `market`, `price_is_net_of_vat`. Storage, retrieval and
early-deletion records for classes with a minimum duration also carry
`minimum_storage_duration_hours` and `minimum_storage_duration_days`;
early-deletion records add `source_storage_sku` and `early_deletion_formula`.
Egress records carry neither, because a traffic fee is not a storage duration.

`available_regions` is a comma-separated list of S3 region codes: 11 codes for
1-AZ classes (`gra`, `rbx`, `sbg`, `de`, `uk`, `waw`, `bhs`, `ca-east-tor`,
`sgp`, `ap-southeast-syd`, `ap-south-mum`), `eu-west-par,eu-south-mil` for
3-AZ Standard, Infrequent Access and Active Archive, and `eu-west-par` for Cold
Archive. Local Zones publish no S3 region codes, so those records omit the
attribute.

Record order is deterministic but owned by the pipeline: `catalog.New` sorts by
`RecordKey`, and `RecordKey` stringifies tier bounds, so the 3-AZ tiers appear
in key order (`1`, `373760001`, `37376001`), not numeric order. Zero-padding
would fix the ordering but is rejected by canonical validation, which forbids
leading zeros. Tests therefore compare by key, not by position.

## Assumptions and Limitations

1. **The price is global, not regional.** One price per class/deployment;
   `available_regions` describes where it applies.
2. **Local Zone pricing is under-documented.** The catalog publishes three
   Standard prices (972, 2 750, 4 932 ×1e-8) while the marketing page shows one
   row, and no page maps `.LZ.EU`/`.LZ.AF` to specific zones. All three are
   preserved via `local_zone_scope`.
3. **Some SKUs are deliberately excluded.** Monthly-postpaid (same rate, other
   unit), legacy Swift/Cloud Archive and `coldarchive.*` (different product
   generation), non-3-AZ archive aliases (contradict documented availability),
   and `restored-storage_*` (Standard rate applied to restored objects).
4. **No effective dates and no promotions.** The catalog publishes neither.
5. **One market per snapshot, net of VAT.** `RecordKey` excludes price and
   currency, so two markets would collide; `taxRate` and `tax` are never applied.
6. **Tier order is key order, not numeric order**, as described above.

## Testing

`testdata/catalog.json` is a trimmed, deterministic capture of the FR catalog:
the 27 in-scope addons plus exclusion witnesses (monthly-postpaid, legacy
`storage.consumption`, `coldarchive.*`, `restored-storage_*`,
`storage-api-call`, a non-3-AZ alias, `image.*`, an ingress row and a unitless
egress alias) — 36 addons in total. Raw values are kept intact, including
`precision`, `formattedPrice` and `display: "free"`, so the tests prove those
fields are ignored.

Coverage: the `1e-8` scale; tier extraction and the open final tier; the scope
allow list and every exclusion witness; class/deployment mapping including the
three Local Zone scopes; `available_regions` per class; the derived early-deletion
unit; zero-priced egress; rejection paths for an unexpected market, an unknown
unit, a missing in-scope SKU and a malformed payload; and
`testkit.AssertConnectorContract`.

```bash
go test -v ./connectors/ovhcloud/object-storage/...
make check
```

Refresh the fixture with:

```bash
curl -sS 'https://eu.api.ovh.com/1.0/order/catalog/public/cloud?ovhSubsidiary=FR' \
  -o connectors/ovhcloud/object-storage/testdata/catalog.json
```
