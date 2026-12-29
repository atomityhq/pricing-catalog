# Google Cloud Run Pricing Connector

## Data sources

The connector uses the [Google Cloud Billing Catalog API](https://docs.cloud.google.com/billing/docs/reference/rest/v1/services.skus/list)
to retrieve public Cloud Run SKUs, regional availability and pricing data in USD.

Endpoint: `GET https://cloudbilling.googleapis.com/v1/services/152E-C115-5142/skus`

Live requests use `GCP_API_KEY` or `WithAPIKey`. For offline use,
`WithReader` accepts a captured API response without requiring credentials.

The [Cloud Run pricing documentation](https://cloud.google.com/run/pricing)
was used to interpret billing models, regional pricing and free tier policies.

## Pricing model

Cloud Run supports two main billing models for services:

- **Request-based billing** charges for CPU and memory during
  active processing time, with separate idle rates for minimum
  instances and additional charges per request.
- **Instance-based billing** charges for CPU and memory throughout
  the lifetime of an instance, including idle time.

The captured catalog contains 738 SKUs across seven resource categories.

| Resource | Billing unit | SKUs |
|---|---|---:|
| CPU | vCPU-second | 233 |
| Memory | GiB-second | 233 |
| Requests | Request | 1 |
| GPU | GPU-second | 20 |
| Ephemeral storage | GiB-hour | 43 |
| Network | GiB | 26 |
| Commitments | Hour | 182 |

Compute pricing also depends on the workload type, including
services, jobs, delayed jobs, instances and worker pools.
GPU pricing depends on the GPU model and zonal redundancy.
Network pricing varies by transfer type, route and usage volume.

Prices vary by region and usage tier. For example, in the captured
catalog, active request-based CPU costs $0.000024 per vCPU-second
in Tier 1 regions and $0.0000336 in Tier 2 regions.

Some SKUs use volume-based pricing. The Requests SKU includes
2 million free requests per billing account per month, followed
by a rate of $0.40 per million requests.

The CPU and memory free allowances are applied as monthly
spending-based discounts at the billing account level using
Tier 1 pricing. They are not represented as individual zero-price
tiers for each regional SKU.

The catalog also contains separate commitment SKUs with one-year
and three-year terms. These represent commitment charges and are
kept distinct from on-demand resource prices.

## Normalization and mapping

Each combination of SKU, region and pricing tier produces one
`catalog.PricingRecord`. For example, SKU `0C22-3157-F0C9` covers
13 regions and 3 pricing tiers, producing 39 records.

The 738 SKUs in the fixture produce 1,147 normalized records.

| Google Cloud data | Canonical field |
|---|---|
| `gcp` | `Provider` |
| `Cloud Run` | `Product` |
| `skuId` | `SKU`, `ProviderSKUID` |
| Cloud Run service ID | `ProviderProductID` |
| `serviceRegions[]` | `Region` |
| Usage type and commitment classification | `PurchaseModel` |
| `usageUnit` | `BillingUnit` |
| Classified resource type | `PricingDimension` |
| Additional classification details | `Dimensions` |
| `unitPrice.units` and `unitPrice.nanos` | `Price.Amount` |
| `unitPrice.currencyCode` | `Price.Currency` |
| `tieredRates[].startUsageAmount` | `Tier` |
| `effectiveTime` | `EffectiveFrom` |
| API source type and endpoint | `Source` |
| Original SKU metadata | `Attributes` |

`Dimensions` preserves pricing distinctions such as workload,
billing model, instance state and GPU configuration.
`Attributes` retains original provider metadata and aggregation details.

Each tier ends at the start of the next tier.
The final tier has no upper bound.

## Design decisions

- **SKU classification.** All captured SKUs report `OnDemand`,
  including 182 commitment SKUs. The classifier combines category
  metadata and descriptions to distinguish pricing models without
  hardcoding SKU identifiers.

- **Region handling.** The connector uses `serviceRegions` because
  `geoTaxonomy` can be misleading. For example, SKU `4856-B847-F1EB`
  is classified as `GLOBAL` but lists 24 service regions.

- **Decimal precision.** Prices are constructed from integer units
  and nanos. Tier boundaries are compared using `math/big.Rat`
  to avoid floating-point rounding errors.

- **Error handling.** Unknown SKUs, invalid pricing tiers and failed
  API requests cause the fetch to fail without returning partial results.
  Pagination detects repeated tokens and enforces a 100-page limit.

## Assumptions and limitations

- Classification depends on Google's English SKU descriptions
  and may require updates if naming conventions change.
- Request-based CPU and memory SKUs without an explicit regional
  tier are treated as Tier 1.
- Exactly one `pricingInfo` entry per SKU is supported.
  Historical pricing is outside the current scope.
- Offline data reflects the captured response and is not
  automatically refreshed.
- Account-level CPU and memory free allowances are not represented
  as regional pricing tiers.
- Commitment charges are preserved, but effective discounted
  resource prices under flexible CUDs are not calculated.

## Testing

Run from the repository root:

```bash
go test -count=1 -cover ./connectors/gcp/cloud-run
go test -count=1 -race ./connectors/gcp/cloud-run
```

Tests cover SKU classification, normalization, decimal precision,
tier validation, HTTP pagination and error handling. They use
captured data and local HTTP servers without external API calls.

`testkit.AssertConnectorContract` verifies deterministic output
through the shared validation and snapshot-building pipeline.