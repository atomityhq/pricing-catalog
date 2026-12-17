# OVHcloud Block Storage connector design

## Source

**OVHcloud public order catalog**, the structured data OVHcloud's own ordering
system serves for Public Cloud:

    GET https://api.ovh.com/v1/order/catalog/public/cloud?ovhSubsidiary=<XX>

It is public and needs no credentials. It was chosen over scraping the website
because it is OVHcloud's own structured source, has stable plan codes, and
carries the performance specs next to the prices. The subsidiary selects the
catalog currency (the connector defaults to `GB`).

The public price page
(https://www.ovhcloud.com/en-gb/public-cloud/prices/, copy retrieved
2026-12-14) was used only to cross-check values: Classic 0.000042, High Speed
0.000084, High Speed Gen2 0.000084, snapshot 0.000042 and backup 0.000011 GBP
per GB-hour, ex-VAT, all match the catalog.

### Fixture

`testdata/source.json` is the GB catalog filtered with `jq` to the block
storage add-ons (34), plus three unrelated add-ons kept on purpose to prove
they are excluded (`snapshot.consumption`, `share-snapshot.standard.hour.consumption`,
one `databases.*` backup). It is a real capture, not synthetic, but the filter
dropped everything outside `addons`, including any `locale` block.

## Pricing model

Each add-on is one SKU with exactly one price entry (phase 0, no commitment,
mode `default`). In scope are add-ons whose `product` starts with
`publiccloud-volume-`:

| Product | Meaning |
|---|---|
| `...-classic`, `-high-speed`, `-high-speed-gen2` | Volume types. Specs in `blobs.technical` (IOPS, bandwidth, max capacity) |
| `...-classic-luks`, `-high-speed-luks`, `-high-speed-gen2-luks` | Encrypted volumes |
| `...-classic-multiattach` | Multi-attach volumes |
| `...-snapshot` | Volume snapshot storage |
| `...-backup-storage` | Volume backup storage |

The plan code carries two more distinctions:

- **Billing model.** `<name>.consumption[...]` plans are hourly (per GiB-hour).
  `<name>.monthly.postpaid` plans are legacy monthly prices (per GiB-month).
- **Deployment.** The suffix after `consumption`: none = standard, `3AZ` =
  three availability zones, `LZ` = local zone, `LZ.EU` / `LZ.AF` = local zone
  priced for Europe / Africa. Prices differ (Classic per GiB-hour: 0.000042
  standard/3AZ/LZ, 0.000058 LZ.EU, 0.0000996 LZ.AF). The suffix meanings are my
  reading of the plan codes; OVHcloud does not document them in the catalog.

Prices are integers in units of 10^-8 of the currency. Hourly add-ons price per
GiB-hour (`blobs.commercial.price.unit` is `GiB*h`); legacy monthly add-ons per
GiB-month (`M/GiB`). `tax` is a separate field, so all prices are ex-VAT.

## Mapping

| Canonical field | Value |
|---|---|
| `Provider` | `ovhcloud` |
| `Product` | `Block Storage Volume`, `Block Storage Snapshot`, `Block Storage Backup` |
| `SKU`, `ProviderSKUID` | catalog `planCode` |
| `ProviderProductID` | catalog `product` |
| `Region` | `global` (see limitations) |
| `PurchaseModel` | `on_demand` |
| `BillingUnit` | `GiB-hour` or `GiB-month` |
| `PricingDimension` | `storage`, `snapshot_storage`, `backup_storage` |
| `Dimensions` | `deployment` always; for volumes also `volume_type`, `encryption` (`none`/`luks`), `multi_attach` |
| `Price` | exact decimal string via string arithmetic (no floats); currency from `locale.currencyCode` or `WithCurrency` |
| `Tier` | only for a real quantity range; none today |
| `Source` | `ovhcloud_order_catalog` + the catalog URL including the subsidiary |
| `Attributes` | `invoice_name`, `billing_strategy`, `prorata_unit`, `tax_amount`, `listed_regions`, `capacity_max`, `iops_*`, `bandwidth_*` |

Each SKU is its own record, so volume type, deployment, encryption,
multi-attach and billing model all stay distinguishable even when two SKUs
happen to share a price (Classic standard, 3AZ and LZ all cost 0.000042).

## Decisions

- **Fail loudly inside the scope.** An in-scope add-on with an unknown product,
  an unknown plan-code suffix, a commitment, a non-default mode, a later phase,
  more than one price entry, an interval that disagrees with the plan code, or a
  non-integer price makes the fetch fail. The alternative, skipping, would
  silently drop prices when OVHcloud changes the catalog. Add-ons outside the
  `publiccloud-volume-` prefix are skipped deliberately.
- **Instance snapshots are out of scope.** `snapshot.*` add-ons (product
  `publiccloud-snapshot`, priced differently, 0.000011 per GiB-hour) are
  instance/image snapshots, not volume snapshots. `blobs` labels the legacy
  monthly one as brick `volume`, so this is a judgement call; it is easy to
  include later.
- **Tiers.** Every price is a single open-ended entry starting at 1, which is
  not tiering, so records carry no `Tier`. A bounded or later-starting range
  would be preserved as a `Tier` (tested).
- **Units are GiB, not GB.** The catalog says GiB; the website says GB. The
  connector follows the catalog.

## Assumptions

- **Price scale 10^-8.** The catalog does not state it. It was derived by
  matching catalog integers to the published hourly rates (4200 <-> 0.000042,
  8400 <-> 0.000084, 1100 <-> 0.000011), and the legacy monthly integers fit
  the same scale (3000000 <-> 0.03). It is one constant (`priceScale`) with
  tests.
- **Currency.** The connector reads `locale.currencyCode` if the response has it
  and otherwise requires `WithCurrency`. The `locale` field is based on my
  understanding of the full catalog response; the fixture capture does not
  contain it, so tests pass the currency explicitly and the `locale` path is
  covered only by unit tests on constructed data.
- Fixture values are as of the capture date; the connector reads whatever the
  live catalog returns.

## Information not represented

- **Region.** Prices are not tied to a region in the catalog. 18 of the 34
  add-ons list the same 14 legacy region codes (BHS1 ... WAW1) in a `region`
  configuration, 16 list none, and nothing says which deployment variant is
  sold where. Guessing a mapping would produce wrong data, so `Region` is
  `global`, the deployment is a dimension, and the raw list is kept in the
  `listed_regions` attribute. Consequence: a consumer querying by region gets
  `global` records only.
- **Billing granularity.** Hourly plans declare `prorataUnit: second` and
  legacy monthly plans `hour` with a `ping` strategy. Kept as attributes; the
  canonical model has no field for it.
- **VAT.** Prices are ex-VAT; the per-unit tax amount is in `tax_amount`.
- **Capacity limit unit.** `capacity_max` (12000) has no unit in the catalog.
- **Website monthly estimates.** The price page shows an estimated monthly
  figure (hourly x 730, for example 0.03066 for Classic) that differs from the
  legacy monthly plan price (0.03). The connector reports the catalog's own
  figures and does not derive monthly prices.

## Proposed model changes (not made)

- A first-class `Zone`/`Deployment` concept, since region does not capture the
  3AZ / local zone distinction here.
- Billing granularity (hour vs second proration) as a structured field.

## Known limitations

- Live fetching is exercised only against a local test server. A first live
  run (`ovhSubsidiary=GB`) should confirm the `locale` block and the response
  size; the connector reads the whole response into memory.
- Only one subsidiary is fetched per connector instance.
- New OVHcloud volume products or deployment suffixes need a code change; the
  connector errors until then, by design.

## Running the tests

```bash
go test ./connectors/ovhcloud/block-storage/...
make check
```

The contract test, exact-price table, dimension/attribute checks and the
exclusion check use `testdata/source.json`; the remaining tests use constructed
data or `httptest` servers. No test touches the network.
