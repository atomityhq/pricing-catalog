# Azure Managed Redis

## Source and scope

[Microsoft's Retail Prices API](https://learn.microsoft.com/en-us/rest/api/cost-management/retail-prices/azure-retail-prices)
publishes regional retail prices without credentials. The connector uses
[the filtered feed](https://prices.azure.com/api/retail/prices?$filter=contains%28productName%2C%20%27Managed%20Redis%27%29)
for amounts and identifiers. The [Azure Managed Redis pricing tables](https://azure.microsoft.com/en-us/pricing/details/managed-redis/)
provide an independent check on billing semantics.

The supported products have the prefix `Azure Managed Redis - ` and one of
these suffixes. IDs below are observations, not filters.

| Product suffix | Observed productId | performance_tier |
| --- | --- | --- |
| Balanced | DZH318Z08MJT | balanced |
| Compute Optimized | DZH318Z0LKL8 | compute_optimized |
| Memory Optimized | DZH318Z0CSLD | memory_optimized |
| Flash Optimized | DZH318Z0LKKN | flash_optimized |

Every published size and ARM region is eligible. A row must describe a
`<skuName> Cache Instance` meter with source unit `1 Hour`. Clearly unrelated
products from other services are skipped. Unknown Redis products, meters,
purchase categories, terms and nonzero quantity thresholds fail the fetch.
No prices are synthesized for missing combinations. Publication does not
guarantee orderability or reservation eligibility for a given subscription.

## Billing evidence

The Azure tables show one-node non-HA and two-node HA consumption prices,
plus HA reservation equivalents. The feed has a single regional instance
meter per size with separate purchase offers. For example, East US X3
published USD 0.219 per hour, USD 1247.0 for one year and USD 2590.0 for
three years. The reservation amounts imply about 35% and 55% savings over
continuous consumption at 8,760 hours per year.

For East US, Korea Central, West Europe and West US 2, the archived Microsoft
table's underlying regional rates matched the API amount for one node and
twice that amount for two nodes. For each comparable reservation,
`2 × retailPrice / (8760 × years)` matched the table's HA hourly equivalent
within USD 0.00001001. Each region had 44 comparable consumption sizes and
38 comparable sizes per reservation term. X1 appeared in the API only.
This comparison supports interpreting the reservation amount as a full
per-node commitment despite the raw hourly unit. It is an empirical check,
not a guarantee about future API versions.

The connector never performs this conversion. It emits one price per node
and source offer. Deployment cost depends on billable node count. HA is
not an independent source SKU. No memory capacity is inferred from size
labels, and no payment schedule is inferred from a term total.

## Canonical mapping

| Canonical field | Source or rule |
| --- | --- |
| Provider, Product | `azure`, exact productName |
| SKU, ProviderSKUID | skuId, following Azure Managed Disks |
| ProviderProductID, Region | productId, armRegionName |
| PurchaseModel, BillingUnit | Consumption without term → on_demand, hour. Reservation with 1 Year or 3 Years → reserved, 1-year or 3-year |
| PricingDimension | cache_instance |
| Dimensions.performance_tier, instance_size | product table above, skuName |
| Dimensions.meter_id, currency, pricing_scope | meterId, currencyCode, per_node |
| Dimensions.commitment_term | 1_year or 3_year for reservations only |
| Price.Amount, Price.Currency | exact retailPrice text, currencyCode |
| Tier | nil. Only zero tierMinimumUnits is supported |
| EffectiveFrom, EffectiveTo | required effectiveStartDate and optional later effectiveEndDate, RFC3339 converted to UTC |
| Source.Type, Source.URL | azure_retail_prices_api, filtered initial URL including any currency selection |
| Attributes.meter_name, sku_name, price_type | meterName, skuName, type |
| Attributes.unit_of_measure, unit_price, tier_minimum_units | unitOfMeasure, unitPrice, tierMinimumUnits |
| Attributes.arm_sku_name, location | armSkuName, location when present |
| Attributes.service_name, service_id, service_family | serviceName, serviceId, serviceFamily when present |
| Attributes.is_primary_meter_region | isPrimaryMeterRegion as true or false when supplied |
| Attributes.reservation_term, price_basis | original reservationTerm and total_for_term for reservations |

Decoding assumes Azure supplies unambiguous JSON objects. Go's standard
JSON decoder may overwrite earlier values when property names repeat.
Effective dates use Go's standard RFC3339 parser, which accepts some
out-of-range timezone offsets such as `+24:00`. The captured dates use UTC.

The decoder uses `json.Number` for both prices and the threshold. Valid quoted
JSON number strings are accepted. Normalization requires plain nonnegative
decimals, rejects exponents and missing or null required numbers, and retains
trailing zeros. Zero is a valid price. retailPrice is authoritative even if
unitPrice differs. Envelope customer metadata is decoded but has no per-offer
mapping. Count is optional and must be nonnegative. Observed counts matched
page lengths, but the connector does not assume a contractual equality.

One fetch supports one currency. The optional currencyCode query parameter,
each populated BillingCurrency and all included offers must agree. The
connector checks the envelope before filtering items, including on empty
pages and pages containing only unrelated products. Without a requested
currency, the first populated envelope currency or included offer sets
the currency for the fetch. USD is the API default.
No conversion is performed. Currency and meter ID are in
Dimensions because generic identity excludes Price and Attributes. The
generic key also covers provider IDs, region, model, billing unit, dimensions
including term, and effective dates. Duplicate keys fail
`catalog.ValidateRecords`. Output sorts by skuId then canonical key, independent
of page order. Snapshot construction remains in the generic pipeline.

## Acquisition and failures

`NewLive()` uses HTTPS. `New(client, endpoint)` accepts a trusted base URL
and optional client. Use public, credential-free endpoints because the URL
appears in records. Each request defaults to a 30-second timeout unless the
client sets a positive timeout. The connector replaces the initial filter
with `contains(productName, 'Managed Redis')` and follows absolute
NextPageLink URLs sequentially until absent, null or empty. Scheme and host
including effective port must match. Explicit default ports are normalized.
Repeated URLs, userinfo, fragments and all redirects are rejected.
A fetch accepts at most 1,000 pages. This operational limit bounds growth
when a faulty service keeps returning unique continuation URLs. A link
requiring page 1,001 fails the fetch and discards all accumulated offers.

HTTP 429, 500, 502, 503 and 504 allow up to three attempts per page. Delays
default to one then two seconds. Retry-After accepts seconds or HTTP dates.
A wait over 30 seconds, including numeric overflow, fails immediately to
avoid retrying too early. Malformed headers use the default backoff and
expired HTTP dates permit an immediate retry.
Transport failures and other statuses fail directly. Bodies close before
retry or return. Requests and waits honor cancellation. Callers should set
an overall context deadline because the service controls the number of pages.
Pagination has no snapshot token, so concurrent provider updates may affect
completeness. Invalid JSON, trailing values, absent or null Items, null rows,
commercial validation errors and empty catalogs fail with connector.SourceError
and no partial results.

## Fixtures and verification

The USD and EUR API responses and Microsoft pricing table used for this
research were captured on 2026-12-15. The fixtures contain selected rows
from those API captures. Page envelopes were shortened and counts adjusted.
The test replaces NEXT with a loopback URL.

- first.json contains Korea Central X1 consumption and both reservations from
  the first USD page, plus the first row of the repository's Managed Disks
  retail_prices.json as an unrelated control.
- last.json contains East US B0, M10 and A250 consumption rows. East US M10
  had no reservation on its meter in the audited feed.
- eur.json contains the corresponding Korea Central X1 consumption row from
  the EUR capture. In-memory decoder cases also exercise decimal precision,
  malformed inputs and optional fields. A synthetic normalization test
  deliberately changes unitPrice to check that retailPrice remains authoritative.

Run from the repository root.

```sh
go test ./connectors/azure/managed-redis
go test -race ./connectors/azure/managed-redis
go test -cover ./connectors/azure/managed-redis
make check
```

Tests use local HTTP servers and the generic connector contract testkit.
For a separate live audit, capture successful response bodies through a
client transport during Fetch, follow the returned chain through the final
page, and compare raw offers by provider IDs, meter, region and term against
validated output. Check exact amounts, currencies and coverage independently
of historical counts. Keep full captures outside the repository.
