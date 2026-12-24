# Azure Virtual Machines connector

## Source

[Azure Retail Prices API](https://learn.microsoft.com/en-us/rest/api/cost-management/retail-prices/azure-retail-prices)
(`https://prices.azure.com/api/retail/prices`), filtered to
`serviceName eq 'Virtual Machines'`.

It is Microsoft's own published list of retail prices, it is structured, and it
needs no credentials. The connector uses API version `2023-01-01-preview`,
because savings plan rates are only returned by preview versions.

## Pricing model

| Concept | In the API |
|---|---|
| Size | `armSkuName`, for example `Standard_D2s_v5` |
| Product | `productName` (series; Windows is a separate product) |
| Identifiers | `productId`, `skuId`, `meterId` |
| Region | `armRegionName` |
| Pay-as-you-go | `type: Consumption`, hourly; Spot and Low Priority are marked by a `skuName` suffix |
| Dev/Test | `type: DevTestConsumption` |
| Reservation | `type: Reservation` with `reservationTerm` (1, 3, 5 or 10 years) |
| Savings plan | `savingsPlan[]` nested in a `Consumption` row (1 or 3 years) |
| Tiers | None: `tierMinimumUnits` is always 0 |
| Currency | `currencyCode`, chosen in the request (default USD) |

## Mapping

| Canonical field | Value |
|---|---|
| `Provider` | `azure` |
| `Product` | `productName` |
| `SKU` | `armSkuName`, the name people search for |
| `ProviderProductID` / `ProviderSKUID` | `productId` / `skuId` |
| `Region` | `armRegionName`, lower case |
| `PurchaseModel` | see below |
| `BillingUnit` | `hour`, or `1-year` ... `10-year` for reservations |
| `PricingDimension` | `compute` |
| `Price` | `retailPrice`, the exact published text |
| `EffectiveFrom` / `EffectiveTo` | `effectiveStartDate` / `effectiveEndDate` |
| `Attributes` | meter ID and name, SKU name, price type, raw unit, location, primary meter flag |

| Purchase model | Source |
|---|---|
| `on_demand` | `Consumption` |
| `spot` | `Consumption`, `skuName` ends in ` Spot` |
| `low_priority` | `Consumption`, `skuName` ends in ` Low Priority` |
| `dev_test` | `DevTestConsumption`, including its Spot and Low Priority rows |
| `reserved` | `Reservation` |
| `committed` | each `savingsPlan` entry |

Spot, Low Priority and Dev/Test are purchase models, not only dimensions,
because `catalog.PriceQuery` cannot filter on dimensions. A query for on-demand
prices must not return discounted or restricted offers.

| Dimension | Values |
|---|---|
| `deployment` | `virtual_machine`, `dedicated_host`, `cloud_services` |
| `priority` | `regular`, `spot`, `low_priority` |
| `operating_system` | `windows`, `linux` (see assumptions) |
| `commitment_type` | `reservation`, `savings_plan` |
| `commitment_term` | `1_year`, `3_year`, `5_year`, `10_year` |
| `software_license` | `not_included` on reservations |

## Decisions that affect correctness

**Reservation prices are totals.** The API reports `unitOfMeasure: "1 Hour"`,
but `retailPrice` is the price for the whole term. `Standard_D2s_v5` in West
Europe shows `622.0` for one year, about 0.071 per hour. The amount is kept as
published, the billing unit states the term, and
`Attributes["price_basis"]` is `total_for_term`. No hourly figure is derived,
because that needs rounding and an assumed number of hours.

**Reservations claim no operating system.** They cover compute only; Windows
licences are billed separately
([Microsoft documentation](https://learn.microsoft.com/en-us/azure/cost-management-billing/reservations/reserved-instance-windows-software-costs)).

**Abbreviated Windows names.** `Virtual Machines NCCadsv5 Srs Win` is Windows.

**Rows that are not prices are skipped**, and only these:

- products starting with `Test-` (Azure's internal test meters);
- zero-priced rows with no region, region `Global`, or no VM size.

On 24 December 2026 this was 35 of 754,777 rows. Zero prices for a real size in
a real region are kept.

**Anything else unexpected fails the run**: an unknown price type, unit, term or
a quantity tier, or a missing identifier. A failed refresh keeps the previous
snapshot; a silently wrong one does not.

## Fetching

- Follows `NextPageLink`, only on the same host, and stops on a repeated link.
- Retries network errors, HTTP 429 and 5xx up to 6 attempts. It waits as long
  as Azure's `x-ms-ratelimit-retailprices-retry-after` header asks (or
  `Retry-After`), otherwise backs off exponentially, capped at 2 minutes.
- Returns everything or an error, never a partial list. A requested region with
  no prices is an error, because the API answers an unknown region with an empty
  list.

```go
NewLive(Config{Regions: []string{"westeurope"}, Currency: "EUR"})
```

## Assumptions

- A virtual machine product that does not name Windows is priced as `linux`
  (the base compute rate). Dedicated Host and Cloud Services rows get no
  operating system unless the name says Windows.
- Savings plan rates are hourly, like the row that contains them. The API
  documentation does not state the unit.

## Observed source inconsistency

Microsoft states that savings plans do not cover software
([overview](https://learn.microsoft.com/en-us/azure/cost-management-billing/savings-plan/savings-plan-compute-overview)),
but the API's Windows savings plan rates discount the whole Windows price. For
`Standard_DC4es_v6` in West Europe, Linux is 0.266 and its 1-year rate 0.2261;
Windows is 0.45 and its rate 0.3825. Both are 85% of the pay-as-you-go price. The
connector publishes what the API returns.

## Not represented

- Linux distribution licences (for example Red Hat or SUSE).
- Azure Hybrid Benefit.
- Hardware specifications such as vCPU and memory, which this API does not
  return.
- Eligibility rules for Dev/Test and other offers.

## Known limitations

- An all-region run is large (about 913,000 records on 24 December 2026) and is
  held in memory, because `Connector.Fetch` returns a slice.
- All 83 regions were checked by downloading the data separately and running it
  through this connector's normalization. The connector's own HTTP client has
  been run live for West Europe only.

## Tests

```bash
go test ./connectors/azure/virtual-machines/
```

Tests are offline. `testdata/retail_prices.json` holds rows captured from the
API. To call the real API for West Europe:

```bash
AZURE_LIVE=1 go test -run TestLiveFetch -v ./connectors/azure/virtual-machines/
```
