# OVHcloud Block Storage connector

This connector pulls block storage pricing (volumes, volume snapshots, and volume backups) from OVHcloud's public order catalog API:
`https://eu.api.ovh.com/1.0/order/catalog/public/cloud?ovhSubsidiary=FR`

No authentication is required. The snapshot in `testdata/catalog.json` is a subset captured on 2026-12-30 with the selected add-ons kept intact.

## How it maps the catalog

I scoped the connector to add-ons whose plan code starts with `volume.` or `volume-backup.`. Instance snapshots (`snapshot.*`) and file share snapshots are intentionally ignored.

- **Identifiers:** Both SKU and provider SKU ID map to the plan code, and the provider product ID maps to `product`.
- **Pricing:** Prices come back as tax-excluded integers in `1e-8 EUR`, so I convert them without floating point to avoid precision issues.
- **Billing & units:** `*.consumption*` plans map to `on-demand` / `gib-hour`, and `*.monthly.postpaid` plans map to `monthly-postpaid` / `gib-month`.
- **Attributes:** Volume types (classic, high-speed, gen2, LUKS, multiattach) stay separate by SKU, with performance and capacity limits preserved in the attributes.

## Handling regions

OVHcloud doesn't give clean per-region pricing here. Prices actually vary by deployment class, which is encoded in the plan code suffix (`standard`, `3-az`, `local-zone`, `local-zone-eu`, `local-zone-af`). Also, the catalog attaches the same region list to both 3AZ and Local Zone plans, and leaves it empty on several others.

Because of that, I put the deployment class in `region` instead of expanding records across every listed region. When a standard plan does include a region list, it's preserved under `catalog_regions`.

## Known limitations & assumptions

- LUKS plans and the non-3AZ multiattach plan don't declare a billing unit, so `gib-hour` is inferred and flagged via `billing_unit_source`.
- Real region codes per deployment class aren't available from these catalog entries.
- Only the FR subsidiary (EUR) is queried right now.
- Rather than guessing on commitments or unknown units, the connector returns an error.

## Running tests

```bash
go test ./connectors/ovhcloud/block-storage/