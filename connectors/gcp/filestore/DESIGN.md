# Google Cloud Filestore connector design

## Source

The authoritative machine-readable source is the **Google Cloud Billing Catalog
API v1**:

- **Service:** Cloud Filestore (`services/D97E-AB26-5D95`)
- **Endpoint:** `https://cloudbilling.googleapis.com/v1/services/D97E-AB26-5D95/skus`

The service identifier and SKU IDs were taken from Google's published SKU group
page <https://cloud.google.com/skus/sku-groups/filestore> (read 2026-12-19).

Hourly unit prices in `testdata/source.json` for `us-central1` were transcribed
from the public pricing page <https://cloud.google.com/filestore/pricing>
(Iowa / us-central1 table, read 2026-12-19). The Belgium/Netherlands/Finland
Basic HDD SKU uses a distinct fixture rate to exercise regional price
differences; its absolute value is illustrative pending a live API fetch.

Live fetches need a Google Cloud API key (`GCP_API_KEY` query parameter). Tests
never call the live API: they use `WithReader` fixtures and `WithBaseURL`
httptest servers.

## Pricing model

Filestore is managed NFS capacity billed per second. Commercially meaningful
distinctions:

1. **Service tier** — Basic HDD, Basic SSD, Zonal / High Scale (shared capacity
   SKU), Regional / Enterprise (shared capacity SKU).
2. **Custom Performance** — when enabled on Zonal or Regional instances, pricing
   splits into per-instance (`Instance Count`), per-GiB capacity
   (`Instance Capacity`), and per-IOPS (`Instance IOPS`) SKUs at different rates
   than the default capacity SKUs.
3. **Region** — capacity and backup SKUs are published per region (or region
   groups such as Iowa/South Carolina/Oregon).
4. **Backups** — billed per stored GiB-hour with a one-hour minimum; separate
   product from instance capacity.

There is no committed-use Filestore pricing on the public pricing page; every
record is `on_demand`.

## Mapping decisions

| Canonical field | Mapping |
|---|---|
| `Provider` | `gcp` |
| `ProviderProductID` | `services/D97E-AB26-5D95` |
| `SKU` / `ProviderSKUID` | upstream `skuId` |
| `Product` | `Filestore` or `Filestore Backup` |
| `PurchaseModel` | `on_demand` (defensive `committed` if usageType starts with `commit`) |
| `PricingDimension` | `capacity`, `instance`, `provisioned_iops`, or `backup_storage` |
| `BillingUnit` | `GiBy.h` → `GiB-hour`, `h` → `hour` |
| `Dimensions.service_tier` | `basic_hdd`, `basic_ssd`, `zonal_high_scale`, `regional_enterprise`, `zonal`, `regional` |
| `Dimensions.custom_performance` | `on` for Instance Capacity/Count/IOPS SKUs, else `off` for capacity |
| `Dimensions.charge` | `capacity`, `instance`, `iops`, or `backup_storage` |

Region lists on a SKU are unrolled into one record per region. Money uses exact
`units` + `nanos` decimal formatting (no `float64`). Output is sorted by
`catalog.RecordKey`.

## Assumptions

- Fixture prices for Iowa match the public hourly table; European Basic HDD
  price in the fixture is representative, not live-verified.
- `resourceGroup` values in the fixture follow repository convention
  (`Filestore`); live API wording may differ — scope filtering keys primarily
  on description.
- Shared catalog SKUs for "Regional and Enterprise" and "Zonal and High Scale"
  mean those tier pairs are not separately priced at the SKU layer; the
  connector preserves the shared group name rather than inventing duplicates.

## Information that could not be represented / limitations

- **Basic HDD instance fee below 1 TiB** appears on the pricing page but was not
  found as a distinct SKU on the published SKU group list; it is documented
  rather than invented.
- **Cross-region backup network transfer** rates live under networking SKUs
  outside this service and are out of scope.
- **Filestore agent volumes** (hot/cold/transfer) are a separate product line on
  the pricing page and are intentionally filtered out.
- **Backup early deletion** fees are filtered (penalty, not a lookup unit rate).
- **Snapshots** are not billed as a separate Filestore capacity SKU on the
  public pricing page (included in instance behaviour); no snapshot storage SKU
  is emitted.

## How to run tests

```bash
go test ./connectors/gcp/filestore/ -v
go test ./connectors/gcp/filestore/ -run TestConnectorContract -v
make check
```

Live fetch (optional): set `GCP_API_KEY` and call `New()` without `WithReader`.

## Development notes

Implemented with AI assistance; reviewed against the SKU group page, pricing
page, and existing GCP connectors in this repository. Disclose that assistance
in the pull request.
