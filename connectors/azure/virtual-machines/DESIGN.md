# Azure Virtual Machines Pricing Connector Design

## Status and scope

**Status:** Normative implementation baseline. The implementation and tests follow these decisions; any justified deviation must be documented here and covered by tests before the behavior changes.

**Target package:** `connectors/azure/virtual-machines`

**Connector name:** `azure-virtual-machines`

This connector converts the public Azure Retail Prices feed for `Virtual Machines` into `catalog.PricingRecord` values. It owns source retrieval, pagination, parsing, scope selection and provider-to-canonical normalization. The repository's existing pipeline remains responsible for canonical validation, deterministic ordering and snapshot creation.

### Supported scope

Include items whose `serviceName` is `Virtual Machines`. The HTTP query restricts the feed server-side and the same check is repeated during normalization so reader-backed fixtures cannot introduce unrelated services.

All published VM purchase variants are supported:

- pay-as-you-go `Consumption` meters;
- `DevTestConsumption` meters;
- interruptible variants identified from the provider's own meter metadata (`Spot` and legacy `Low Priority`);
- `Reservation` meters for every published term;
- nested Savings Plan rates on Consumption meters, one record per plan term.

No instance family, size, operating system or region published by this feed is excluded. The Retail Prices API version used here covers Azure Commercial Cloud only; sovereign cloud prices are outside the source's coverage. An item that cannot satisfy a required canonical field is an error, not a silently skipped record.

Out of scope:

- other Azure services (Managed Disks, networking, bandwidth, etc.);
- private, negotiated or enterprise-agreement prices;
- price changes that are not yet published in the public retail feed.

## Authoritative source and retrieval

- Retail Prices API: <https://prices.azure.com/api/retail/prices>
- Official reference: <https://learn.microsoft.com/en-us/rest/api/cost-management/retail-prices/azure-retail-prices>
- API version used: `2023-01-01-preview`

The preview API version is required because Savings Plan rates are only returned with it. It is backward compatible with the standard feed and returns the primary and non-primary meter sets. Filter values are case-sensitive, so the connector uses exactly `serviceName eq 'Virtual Machines'`.

The endpoint is public and needs no credentials, subscription, SDK or tenant information. The selected API version only returns Commercial Cloud prices, so sovereign cloud coverage is not provided by this connector. The default HTTP client has a bounded timeout, all requests are created from the caller's context, response bodies are closed, non-2xx statuses are errors, and JSON is decoded from the response stream. Fetch, read, decode and normalization failures are returned as `connector.SourceError`. No failure is converted into a successful empty or partial catalog.

### Pagination

The API returns at most 1000 items per page and supplies `NextPageLink` until the final page. The connector:

- follows `NextPageLink` until it is absent, with no fixed page limit or hard-coded `$skip` value;
- checks cancellation before each request;
- rejects a repeated URL as a pagination cycle;
- only follows a link whose scheme is `http`/`https`, which is absolute, has no user information, and matches the configured endpoint's host, effective port and path (the official link uses `https://prices.azure.com:443/api/retail/prices`, which is accepted);
- aborts the entire fetch if any page fails, so no page of prices is silently lost.

## Source data model

Each response page is an envelope; the connector consumes `Items` and `NextPageLink`. The fields used from an item are `currencyCode`, `tierMinimumUnits`, `retailPrice`, `unitPrice`, `reservationTerm`, `armRegionName`, `location`, `effectiveStartDate`, `effectiveEndDate`, `meterId`, `meterName`, `productId`, `skuId`, `availabilityId`, `productName`, `skuName`, `serviceName`, `serviceId`, `serviceFamily`, `unitOfMeasure`, `type`, `isPrimaryMeterRegion`, `armSkuName` and the nested `savingsPlan` array (`term`, `unitPrice`, `retailPrice`). Optional fields may be absent or `null`; they decode to Go zero values and are omitted from the canonical record rather than fabricated.

`type` is the authoritative source field for the commercial category: `Consumption`, `DevTestConsumption` and `Reservation`. Spot is *not* a distinct `type` value; live data reports Spot meters as `type: "Consumption"` with `Spot` in `meterName`/`skuName` while `armSkuName` stays the base VM size. Spot must therefore be classified from meter metadata.

## Canonical mapping decisions

The implementation uses the existing `catalog.PricingRecord` schema without modifying the shared model, pipeline or consumer API.

| Canonical field | Mapping |
|---|---|
| `Provider` | `azure` |
| `Product` | `productName` verbatim (trimmed), e.g. `Virtual Machines Ev4 Series Windows`. This carries series and OS/licensing distinctions. |
| `SKU` | `armSkuName` when present, otherwise `skuName`, otherwise `meterName`. The source field actually used is retained in `Attributes.sku_source_field`. |
| `ProviderProductID` | `productId` |
| `ProviderSKUID` | Deterministic composite of `productId`, `skuId`, `meterId`, purchase model, currency, commitment, primary-meter flag and tier start, with `|` escaped inside components. The raw identifiers remain available in `Attributes`. |
| `Region` | `armRegionName` (e.g. `eastus`), not the human-readable `location`, which is retained in `Dimensions`. |
| `PurchaseModel` | See purchase-model table below. |
| `BillingUnit` | Normalized `unitOfMeasure`: `1 Hour`/`hour` to `hour`, and analogous normalization for minute/day/month; unknown non-empty units are lowercased and preserved, never coerced into hours. |
| `PricingDimension` | `usage` for Consumption, DevTest, Spot, Low Priority and Savings Plan rates; `commitment` for Reservation items. |
| `Dimensions` | `arm_sku_name`, `sku_name`, `meter_name`, `product_name`, `location`, `service_name`, `service_family`, `unit_of_measure`, `source_type`, `tier_minimum_units`, `operating_system`, `meter_variant`, `primary_meter_region`, and `commitment_term` when applicable. |
| `Price.Amount` | Exact decimal string from `retailPrice` (or `savingsPlan[].retailPrice`). Never parsed as `float64`; JSON numbers and strings, including exponent notation, are expanded to plain decimal strings. |
| `Price.Currency` | Uppercased `currencyCode`. A missing or non-3-letter currency is an error. |
| `Tier` | `StartQuantity` from a non-zero `tierMinimumUnits`; `EndQuantity` is empty because the API does not publish an explicit upper bound. A zero/absent minimum yields no tier. |
| `EffectiveFrom` / `EffectiveTo` | RFC3339 `effectiveStartDate` / `effectiveEndDate`, converted to UTC. Invalid dates and inverted windows are errors; absent dates stay unset. No runtime timestamp is written to a record. |
| `Source.Type` | `azure_retail_prices` |
| `Source.URL` | The default first-page request URL, including `api-version=2023-01-01-preview` and the `serviceName eq 'Virtual Machines'` filter. Pagination links are generated by Azure and are not recorded per page. |
| `Attributes` | Provider identifiers (`product_id`, `sku_id`, `meter_id`, `service_id`, `availability_id`), original source labels, `api_version`, `price_semantics`, `price_source_field`, optional `unit_price`, and Savings Plan parent identifiers. |

### Purchase model classification

| Provider signal | `PurchaseModel` |
|---|---|
| `type: Consumption`, no variant in meter labels | `on_demand` |
| `type: Consumption`, `Spot` in `meterName`/`skuName` | `spot` |
| `type: Consumption`, `Low Priority` in `meterName`/`skuName` | `low_priority` |
| `type: DevTestConsumption`, no variant | `dev_test` |
| `type: DevTestConsumption` with a variant | `dev_test_spot` / `dev_test_low_priority` |
| `type: Reservation` | `reserved` |
| nested `savingsPlan[]` on a Consumption meter | `savings_plan` (one record per distinct `term`) |
| any other non-empty `type` | `other`, with the original value retained in `Dimensions.source_type` rather than discarded |

Matching for `Spot` and `Low Priority` is case-insensitive over the combined `meterName` and `skuName`. `Spot` takes precedence if both labels appear. The original provider `type` is always preserved, so a reader can recover the fact that Spot is a Consumption meter.

### Reservation semantics

Live responses show `reservationTerm: "1 Year"`, `retailPrice: 7740.0` and `unitOfMeasure: "1 Hour"` for `Standard_M8ms`, while its on-demand rate is 1.5365 per hour. The reservation amount is therefore the prepaid total for the whole term, not an hourly rate. The connector does **not** divide it into an hourly price and does not invent an effective hourly rate.

Instead:

- `PurchaseModel` is `reserved`;
- the normalized term is part of `commitment` in `ProviderSKUID` and the original term is stored in `Dimensions.commitment_term` and `Attributes.commitment_term`;
- `PricingDimension` is `commitment`;
- `Attributes.price_semantics` is `upfront_total_for_commitment_term`;
- `BillingUnit` still preserves the API's `unitOfMeasure` (`hour`) and the raw value is also stored in `Dimensions.unit_of_measure` / `Attributes.unit_of_measure`.

A `Reservation` item without `reservationTerm` is an error because the term is required to distinguish otherwise identical prices.

### Savings Plans

Savings Plan rates are nested in `savingsPlan[]` on the parent Consumption item; there is no separate `priceType: SavingsPlan` item in the feed. Each entry becomes an additional canonical record that inherits the parent's product, SKU, region, identifiers and validity window, but has:

- `PurchaseModel: savings_plan`;
- `commitment_term` from the nested `term`;
- a distinct `ProviderSKUID` so it cannot collide with the parent hourly price or with another term;
- `price_source_field: savingsPlan.retailPrice`;
- `Attributes.savings_plan_parent_sku_id` and `savings_plan_parent_meter_id` for traceability.

A nested plan with no term or no price is an error, not a dropped rate.

### Operating system and licensing

OS/licensing distinctions come from `productName` (for example `... Series Windows` versus `... Series`). An explicit `windows` or `linux` marker in `productName`, `skuName` or `meterName` is preserved in `Dimensions.operating_system`. Absence of a marker is **not** inferred as Linux: most Azure VM product names omit the guest OS, so guessing would create a false distinction. The full original product name is retained in `Product` and `Dimensions.product_name`, which keeps every published OS/licensing distinction distinguishable even when no explicit OS marker exists.

### Determinism, duplicates and error handling

- Prices remain decimal strings end to end; `float64` is never used for money.
- Records are sorted with `catalog.SortRecords`, which is stable and keyed on `catalog.RecordKey`. Map construction and JSON encoding do not introduce ordering dependence.
- Byte-identical records produced by overlapping pages are deduplicated. Two records sharing a canonical key but differing in content are an error, so a price or metadata change is never silently discarded.
- Context cancellation is checked before each HTTP request and during normalization.
- No record contains a generated-at timestamp; that belongs to `Snapshot.GeneratedAt`.

## Package and implementation structure

All provider-specific code stays inside `connectors/azure/virtual-machines`:

- `connector.go` — `Connector`, options (`WithBaseURL`, `WithSourceURL`, `WithHTTPClient`, `WithReader`), `Name`, `Fetch`, `SourceError` wrapping.
- `source.go` — response structs, decimal-preserving JSON decoding, request execution, status handling, pagination and URL validation.
- `normalize.go` — scope filtering, purchase model classification, canonical mapping, savings-plan expansion, deduplication and stable sorting.
- `testdata/prices.json` — deterministic, representative API page.
- `*_test.go` — unit, HTTP and contract tests.

`WithReader` decodes one self-contained fixture page and never follows its `NextPageLink`, so offline tests cannot make network requests.

## Tests and fixtures

`testdata/prices.json` is a hand-curated capture of realistic public values (Linux/Windows D2s v3, Spot and Low Priority variants, DevTest consumption, E64 v4 Savings Plan terms, E64 v4 and M8ms reservations, a EUR region, an item without `armSkuName`, and an out-of-scope Managed Disks item). Two items are deliberately illustrative rather than a current live quote: a non-zero `tierMinimumUnits` item and a EUR item are included to exercise tier and currency mapping even though the current public VM feed publishes `tierMinimumUnits: 0` and predominantly USD rows. The fixture contains no private or customer-specific data.

Coverage includes:

- `testkit.AssertConnectorContract` with a fresh connector per invocation;
- canonical field, provider identifier, provenance and unit mapping;
- every purchase model, including Spot, Low Priority, DevTest and Savings Plan terms;
- reservation term preservation and non-conversion of the total price;
- multiple regions and currencies, tiers and effective-date windows;
- OS marker handling and deliberate non-inference of Linux;
- SKU fallback and optional/null fields;
- out-of-scope service exclusion and duplicate handling;
- deterministic output, canonical key uniqueness and pipeline round-trip;
- exact decimal decoding, including exponent notation and malformed values;
- HTTP success, non-2xx status, malformed JSON, cancellation, multi-page pagination, invalid pagination URLs, pagination cycles and failure on a later page.

Focused tests run with `go test ./connectors/azure/virtual-machines/...`; repository validation uses `make check`. Tests never contact the live API.

## Assumptions and limitations

- The public retail feed is mutable; a live fetch returns the currently published prices while fixtures keep tests reproducible.
- Retail list prices are not negotiated discounts, final bills or tax-inclusive prices.
- Azure may publish new meter `type` values; these are preserved as `other` with the original value in `Dimensions` rather than silently dropped.
- The canonical schema has no first-class fields for provider IDs, meter labels, commitment terms or price semantics. They are retained in `ProviderSKUID`, `Dimensions` and `Attributes` without changing the shared schema.
- The API publishes tier minimums but not tier maximums, so `EndQuantity` remains empty. Consecutive tier records are distinguishable by `Tier.StartQuantity` and by `tierMinimumUnits` in `Dimensions`.
- An item whose `effectiveEndDate` is present is retained with both bounds; the connector does not filter expired prices by wall-clock time because snapshots may be built for historical analysis.
- `Source.URL` identifies the first-page feed query, including its service filter, but not the `$skip` page sequence used for a refresh.
- The selected public Retail Prices API version covers Commercial Cloud; prices for sovereign clouds are outside this source's scope.
