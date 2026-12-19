# Open Telekom Cloud EVS connector design

## Source

Authoritative public source: **OTC Price Calculator API** (no private credentials):

- Endpoint: `https://calculator.otc-service.com/en/open-telekom-price-api/`
- Docs: https://docs.otc.t-systems.com/price-calculator/api-ref/
- Services fetched: `evs` (Elastic Volume Service), `vbs` (legacy Volume Backup Service),
  `cbr` (Cloud Backup and Recovery — volume backup rows only)

`testdata/source.json` is a captured, trimmed response from that API (read
2026-12-19): all 8 EVS disk SKUs across `eu-de` / `eu-nl`, 1 VBS row, and 2 CBR
volume-backup rows.

## Pricing model

EVS is capacity-billed block storage:

| Disk type (canonical) | Example product name | eu-de list price |
|---|---|---|
| `high_io` | EVS High I/O (SAS) | 0.066 EUR / GB-month |
| `gp_ssd` | EVS GP SSD | 0.104 EUR / GB-month |
| `ultra_high_io` | EVS Ultra-High I/O | 0.110 EUR / GB-month |
| `extreme_ssd` | EVS Extreme SSD | 0.308 EUR / GB-month |

Regions currently published: `eu-de`, `eu-nl` (NL is cheaper in the capture).

Backup charges appear as separate calculator services (`vbs`, `cbr` volume
backup). Reserved package fields `R12` / `R24` / `R36` exist on EVS rows; in the
live capture they are zero, but non-zero values are emitted as `purchase_model=
reserved` with `Dimensions.commitment_term`.

Common I/O is not present in the current public catalog capture (likely
retired); the normalizer still recognizes the label if it reappears.

## Mapping

| Canonical field | Mapping |
|---|---|
| `Provider` | `otc` |
| `Product` | `Elastic Volume Service` or `EVS Volume Backup` |
| `SKU` / `ProviderSKUID` | calculator `id` |
| `ProviderProductID` | `productId` (usually `ELASTIC VOLUME SERVICE`) |
| `Region` | calculator `region` |
| `PurchaseModel` | `on_demand`; `reserved` when R12/R24/R36 > 0 |
| `BillingUnit` | `GB` / `GB/month` → `GB-month` |
| `PricingDimension` | `capacity` or `backup_storage` |
| `Dimensions.disk_type` | `high_io`, `gp_ssd`, `ultra_high_io`, `extreme_ssd`, … |
| `Dimensions.backup_service` | `vbs` or `cbr` for backup rows |
| `Source` | type `otc_price_calculator_api`, calculator URL |

`priceAmount` arrives as `"0.066000 EUR"`; amount and currency are split without
`float64` arithmetic.

## Assumptions and limitations

- EVS `unit: GB` is treated as GB-month (standard OTC storage billing).
- Non-volume CBR SKUs (server backup, SFS backup, cross-region traffic) are
  filtered out of this connector's scope.
- Snapshot charges are not a separate EVS calculator service in the public API
  capture; only volume backup services are included.
- Pagination uses `limitFrom` / `limitMax` / `stats.maxPages` as documented.

## How to run tests

```bash
go test ./connectors/otc/evs/ -v
make check
```

## Development notes

Implemented with AI assistance; fixture captured from the public calculator API
and reviewed against the API reference. Disclose AI assistance in the PR.
