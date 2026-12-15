# Google Cloud Memorystore connector design

Status: **implemented**. The connector plumbing, conversion logic in `normalize.go`,
fixtures, and unit/contract tests are complete and verified against
`testdata/source.json`.

## Source

Memorystore is not one service in the Cloud Billing Catalog API. Each engine is
published under its own service identifier, and the connector reads all three:

| Engine | Cloud Billing service | Endpoint |
|---|---|---|
| Redis (instances and Redis Cluster) | `services/5AF5-2C11-D467` | `https://cloudbilling.googleapis.com/v1/services/5AF5-2C11-D467/skus` |
| Valkey | `services/A2B5-E0F1-B0F3` | `https://cloudbilling.googleapis.com/v1/services/A2B5-E0F1-B0F3/skus` |
| Memcached | `services/9C2E-5AAC-D058` | `https://cloudbilling.googleapis.com/v1/services/9C2E-5AAC-D058/skus` |

The Cloud Billing Catalog API is the authoritative machine-readable source: it
is the API the provider itself bills from, it carries the SKU identifiers,
regions, usage units, usage (purchase) models and effective times, and it needs
no private credentials beyond a public API key.

The service identifiers and SKU names were taken from Google's published SKU
group pages:

- <https://cloud.google.com/skus/sku-groups/cloud-memorystore-for-redis>
- <https://cloud.google.com/skus/sku-groups/cloud-memorystore-for-memcached>
- <https://cloud.google.com/skus/sku-groups/memorystore-cud-eligible-skus>

Prices in the fixture were transcribed from the public pricing pages, read on
2026-12-11:

- <https://cloud.google.com/memorystore/docs/redis/pricing>
- <https://cloud.google.com/memorystore/docs/valkey/pricing>
- <https://cloud.google.com/memorystore/docs/memcached/pricing>

Fetching the live endpoints requires a Google Cloud API key (`GCP_API_KEY`,
sent as the `key` query parameter); without one the API answers HTTP 403. Unit
and contract tests therefore read a captured payload through `WithReader`, and
`WithBaseURL` points the HTTP path at a test server. The test suite never calls
the live API. Fixture provenance, including which identifiers are real and which
are illustrative, is documented in `testdata/README.md`.

## Pricing model

What the sources say, engine by engine (US default prices, read 2026-12-11):

**Memorystore for Redis (instances).** Two service tiers. *Basic* is a
standalone instance; *Standard* is a highly available instance with cross-zone
replication and automatic failover, and it supports up to five read replicas.
An instance falls into a capacity tier by its provisioned capacity: M1 (1 to
4 GiB), M2 (5 to 10 GiB), M3 (11 to 35 GiB), M4 (36 to 100 GiB), M5 (over
100 GiB). Billing is per GiB-hour of provisioned capacity in one-second
increments, so the price depends on the tier the instance falls into (for
example Basic M1 is $0.049/GiB-hour and Basic M5 is $0.016/GiB-hour).
Standard Tier instances with read replicas enabled are billed as a different
SKU, per node: capacity times the node rate times the number of nodes. One-year
and three-year committed use discounts are published per tier (20% and 40%).

**Memorystore for Valkey.** Billed per node-hour by node type
(`shared-core-nano`, `custom-pico` to `custom-mini`, `standard-small`,
`standard-large`, `highmem-medium`, `highcpu-medium`, `highmem-xlarge`,
`highmem-2xlarge`), with node capacities from 1.25 GB to 110 GB. Replicas add
nodes. AOF persistence is billed separately per GB-hour of instance capacity,
backup storage per GB-hour with a 24-hour minimum, and cross-region replication
adds inter-region data transfer per GiB. One-year and three-year commitments are
published per node type.

**Memorystore for Memcached.** Billed per vCPU-hour plus memory per GiB-hour,
with two memory brackets: nodes of 4 GiB or less ($0.0044/GiB-hour) and nodes
larger than 4 GiB ($0.0089/GiB-hour). Commitments are published per item.

The consequence for the canonical model: capacity tier, service tier, node
type, billing basis and commitment term all change the price of otherwise
identical usage, so they have to survive normalization as dimensions.

## Mapping to the canonical schema

The connector emits one `catalog.PricingRecord` per (SKU, region) pair, and one
per quantity tier when a SKU is tiered. Field by field:

- **Provider** is always `gcp`.
- **Product** is one product per engine: `Memorystore for Redis`,
  `Memorystore for Valkey`, `Memorystore for Memcached`.
- **SKU** and **ProviderSKUID** keep the upstream `skuId`. **ProviderProductID**
  keeps the Cloud Billing service identifier (`services/...`), recovered from
  the SKU resource name.
- **Region** is the lowercased `serviceRegions` entry; a SKU published for
  several regions (for example the `Iowa/South Carolina/Oregon` SKUs) unrolls
  into one record per region.
- **PurchaseModel** is `on_demand` or `committed`.
- **BillingUnit** is the canonical name of the provider usage unit
  (`GiBy.h` to `GiB-hour`, `h` to `hour`, `GBy.h` to `GB-hour`, `GiBy` to
  `GiB`). Unrecognized units are preserved verbatim.
- **PricingDimension** names the primary priced thing: provisioned `capacity`,
  a Valkey `node`, a Memcached `vcpu` or `memory` charge.
- **Dimensions** carries the commercially meaningful distinctions:

  | Key | Values | Applies to |
  |---|---|---|
  | `engine` | `redis`, `valkey`, `memcached` | all records |
  | `service_tier` | `basic`, `standard` | Redis instances |
  | `capacity_tier` | `M1` to `M5` | Redis instances |
  | `node_type` | e.g. `highmem-medium` | Valkey |
  | `billing_basis` | `capacity`, `node`, `vcpu`, `memory` | all records |
  | `replicas` | `enabled` | Redis SKUs billed per node |
  | `commitment_term` | `1_year`, `3_year` | committed SKUs |
  | `charge` | e.g. `aof_storage`, `backup_storage`, `network_transfer` | non-instance charges |

- **Tier** comes from `pricingExpression.tieredRates`: GCP publishes only the
  lower bound of each bracket, so bracket *i* starts at `rates[i]` and ends at
  `rates[i+1]`, and the final bracket is open-ended.
- **Price** is an exact decimal string built from the provider's integer
  `units` plus `nanos` (10^-9). No `float64` anywhere in the conversion.
- **EffectiveFrom** is `pricingInfo.effectiveTime` in UTC. **Source** is the
  catalog endpoint the SKU was published under, with type
  `gcp_cloud_billing_catalog`. **Attributes** keeps the raw provider metadata
  (description, service, resource family and group, usage type, base unit,
  aggregation level and interval).
- **Deterministic output**: records are sorted by `catalog.RecordKey` before
  `Fetch` returns.

### Decimal and rounding rule

Prices are never rounded. `nanos` is expanded to exactly nine decimal places,
trailing zeros are trimmed, and the result is padded to a minimum of four
decimal places: `0` units + `49000000` nanos is `"0.0490"`, `0` + `547950` is
`"0.00054795"`, and `1` + `627400000` is `"1.6274"`. The rule is exact, stable
across runs, and preserves the sub-cent precision Valkey's AOF and backup SKUs
need. Negative units and nanos outside `0..999999999` are errors rather than
silently coerced.

## Scope rule

`isSupportedScope` (`normalize.go`) decides which SKUs become canonical records:

1. **Service ownership.** If `providerProductID(sku)` recovers a service ID from
   `sku.Name`, it must be one of the three Memorystore services
   (`services/5AF5-2C11-D467`, `services/A2B5-E0F1-B0F3`, or
   `services/9C2E-5AAC-D058`). Unrelated services such as Compute Engine
   (`services/6F81-5844-456A`) are rejected immediately. When `sku.Name` is
   omitted in synthetic unit tests, `category.serviceDisplayName` must contain
   `"memorystore"`.
2. **Excluded charges.** Descriptions containing `"network data transfer"` or
   `"network transfer"` are excluded (`3270-7096-928F`, *"Memorystore for Redis
   Cluster: Network Data Transfer GCP Inter Region within North America"*).
   Inter-region network transfer is billed per `GiB` transferred across a region
   pair and cannot be represented faithfully under a single `Region` field.
3. **Included resource types.** `resolvePricingDimension` must map the SKU to
   one of `"capacity"`, `"node"`, `"vcpu"`, `"memory"`, `"aof_storage"`, or
   `"backup_storage"`. Unrecognized SKU shapes are dropped rather than
   misclassified.

Against the 17 SKUs in `testdata/source.json`, this keeps 16 SKUs in scope:
Redis Basic and Standard `M1`–`M5` capacity (on-demand and 1-year/3-year
commitments), Redis Standard `M4` per-node read replicas, Valkey `highmem-medium`
nodes, Memcached `Custom Core` and `Custom RAM` (`M1`/`M2`), and both Redis
Cluster and Valkey AOF persistence storage (`A6C0-6426-E169`, `84C4-64DC-7AE8`).

## Capacity tiers and the `Tier` field

Memorystore for Redis capacity tiers (`M1` to `M5`) are separate billable SKUs
determined by provisioned instance size, not graduated quantity brackets within
one SKU. `extractDimensions` parses the `M1`–`M5` token from the description via
`extractCapacityTier` and stores it in `Dimensions["capacity_tier"]`, paired
with `Dimensions["service_tier"]` (`"basic"` or `"standard"`) and
`Dimensions["billing_basis"]` (`"capacity"`).

`PricingRecord.Tier` is populated solely by `buildTier` from
`pricingExpression.tieredRates`. Every SKU in `testdata/source.json` contains a
single bracket (`StartQuantity: "0"`, `EndQuantity: ""`), while multi-bracket
`buildTier` behavior is verified in `TestBuildTier`. Because the canonical schema
does not encode GiB range boundaries on `Tier`, a consumer pricing a 20 GiB
Standard instance selects the `M3` record (11–35 GiB per Google's documentation)
and multiplies its `GiB-hour` rate by 20 GiB and monthly hours.

## Commitments

`resolvePurchaseModel` normalizes `category.usageType` (and checks for a
`"commitment "` description prefix) to emit `"committed"` for `Commit1Yr` /
`Commit3Yr` SKUs and `"on_demand"` otherwise. `extractDimensions` separately
maps `Commit1Yr` → `"1_year"`, `Commit3Yr` → `"3_year"`, and
`Commit1Mo` → `"1_month"` into `Dimensions["commitment_term"]` (with
`"commitment v1:"` / `"commitment v3:"` description prefixes as fallback), and
omits `commitment_term` on on-demand SKUs.

Because each commitment SKU has its own `skuId` (`8C2E-5D3F-0B21` for 1-year,
`9D3F-6E40-1C32` for 3-year on Standard `M2`) as well as a distinct
`PurchaseModel` and `Dimensions["commitment_term"]` inside `catalog.RecordKey`,
committed rates are emitted as separate records alongside the on-demand rate
(`7B1D-4C2E-9A10`) rather than overwriting it.

## Read replicas

When `extractDimensions` detects `"read replica"` in a Redis SKU description
(such as `AE50-7F51-2D43`, *"Redis Capacity Standard M4 Node with read replicas
Iowa"*), it sets `Dimensions["billing_basis"] = "node"` and
`Dimensions["replicas"] = "enabled"`, and `resolvePricingDimension` returns
`"node"` (whereas standard/basic capacity SKUs produce `"capacity"` for both).
Its `usageUnit` `"h"` normalizes to `"hour"`. Consumers compute replica-enabled
cost from that per-node hourly rate (`"0.0190"` for Standard `M4` in
`us-central1`) multiplied by provisioned capacity and node count per Google's
read-replica pricing rules.

## Assumptions

- **Fixture identifiers.** The response shape follows the Cloud Billing Catalog
  API, but the live catalog could not be fetched while writing this connector
  because it requires an API key. Prices are transcribed from the pricing pages;
  most SKU identifiers come from Google's published SKU group pages, and the
  rest are illustrative. `testdata/README.md` lists which is which.
- **Description wording.** Scope and dimension rules are derived from the SKU
  descriptions published on the SKU group pages (`Redis Capacity Basic M1
  Iowa/South Carolina/Oregon`, `Memorystore for Valkey: highmem-medium Iowa`,
  `Custom Core M1 Iowa`). The live API may word these differently; the first
  thing to re-check against a real capture is the description vocabulary.
- **`resourceFamily` / `resourceGroup`.** The fixture uses
  `ApplicationServices` / `Memorystore` for all three services. Those values are
  assumed, not copied from a live response, which is why the mapping keys on the
  service display name and the description instead.
- **Fallback engine detection without `sku.Name`.** When `providerProductID(sku)`
  is empty (for example in partial unit test structs), `isSupportedScope`
  checks `category.serviceDisplayName` for `"memorystore"` and `resolveEngine`
  falls back to substring matching `"redis"`, `"valkey"`, or `"memcached"` on
  `serviceDisplayName` and `description`.
- **Valkey node-type extraction.** `extractValkeyNodeType` expects Valkey node
  descriptions to follow `"Memorystore for Valkey: <hyphenated-node-type> ..."`.
- **Committed capacity `billing_basis`.** Committed Redis capacity SKUs retain
  `"capacity"` in their descriptions, so `extractDimensions` emits
  `billing_basis: "capacity"` alongside `commitment_term`.

## Information that cannot be represented

- **One-second billing granularity.** Prices are per hour; the provider bills in
  one-second increments. The canonical model carries unit rates, so the
  granularity is a consumer concern.
- **Per-account and spend-based discounts.** Sustained-use style discounts and
  billing-account-level commitments depend on account-wide consumption rather
  than a static SKU rate, so they cannot be a catalog record.
- **Cross-region data transfer.** It is priced per region pair rather than per
  region, and the canonical model has one `Region` field; `isSupportedScope`
  excludes network transfer SKUs for this reason.
- **Minimum charges.** Backup storage carries a 24-hour minimum per backup,
  which is a rule about usage, not a unit rate.
- **Capacity tier boundaries** (1 to 4 GiB, 5 to 10 GiB, and so on) are
  documented provider rules rather than numeric ranges on `PricingRecord.Tier`.
- **Memcached RAM bracket threshold (<= 4 GiB vs > 4 GiB).** `Custom RAM M1`
  (`EB18-89D1-036F`) and `Custom RAM M2` (`AF84-AD5F-E9AC`) remain distinct
  records via `SKU` and `Attributes["description"]`, but the 4 GiB node
  threshold itself is not represented as a structured range.

## Known limitations

- **Description-driven classification.** `isSupportedScope`,
  `resolvePricingDimension`, and `extractDimensions` rely on description tokens
  and prefixes (`"capacity"`, `"read replica"`, `"aof storage"`, `"network data
  transfer"`, `"memorystore for valkey: <node-type>"`, `"custom core"`,
  `"custom ram"`, `"m1"`–`"m5"`). If live Cloud Billing descriptions differ from
  the SKU group wording in `testdata/source.json`, `isSupportedScope` may drop
  valid SKUs or `resolvePricingDimension` may return an error.
- **No live API capture verified.** The HTTP pagination path is tested against
  `httptest` servers and conversion logic is tested against `testdata/source.json`;
  live `cloudbilling.googleapis.com` responses have not been fetched or
  validated with a `GCP_API_KEY`.
- **Untested branches against real fixtures.** `extractCharge` /
  `isSupportedScope` allow `"backup_storage"` and `extractDimensions` handles
  `Commit1Mo`, and `buildTier` handles multi-bracket `tieredRates`, but
  `testdata/source.json` contains no backup storage, `Commit1Mo`, Valkey/Memcached
  committed, or multi-bracket SKUs.
- **Cross-region network transfer excluded.** Inter-region transfer SKUs such as
  `3270-7096-928F` are intentionally filtered out rather than emitted.

## How to run the connector tests

```bash
go test ./connectors/gcp/memorystore/ -v
go test ./connectors/gcp/memorystore/ -run TestConnectorContract -v
make check          # gofmt + go vet + go test ./...
make validate-example
```

The `TestCandidate_*` tests skip while the conversion stubs are unwritten and
run for real once they are implemented.

To read live data instead of the fixture, set `GCP_API_KEY` and call `New()`
without `WithReader`; the connector pages through all three service endpoints.
