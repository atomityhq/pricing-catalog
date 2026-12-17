# AWS CloudFront pricing connector

Connector name: `aws-cloudfront`. Scope: CDN data transfer and request charges.

## Source

- **AWS Price List bulk file for `AmazonCloudFront`**:
  `https://pricing.us-east-1.amazonaws.com/offers/v1.0/aws/AmazonCloudFront/current/index.json`
- This is AWS's own public, machine-readable pricing catalog. It needs no
  credentials and is a structured source, so no web-page scraping is involved.
- CloudFront is a global service, so there is one file for all locations (unlike
  DynamoDB, which has one file per region).
- Developed against file version `20261019150500` (published 2026-10-19).

## Pricing model in the source

- `products` maps a SKU to a `productFamily` and attributes. `terms.OnDemand`
  maps the same SKU to one or more price dimensions (rate codes).
- Only `OnDemand` terms exist in this file.
- **Product families seen:** `Data Transfer`, `Request`, `Fee`, `Serverless`
  (Lambda@Edge), `RealTime`, and one product with no family (Anycast static IP).
- **Locations come in two kinds.** Some prices belong to an AWS region
  (Origin Shield: `regionCode` such as `eu-central-1`). Most belong to an
  edge-location group with no region code ("United States", "Europe",
  "Asia Pacific", "Japan", ...). Some are not location-specific ("Any").
- **Data Transfer products have a from/to pair** instead of one location:
  `CloudFront Outbound`, `CloudFront to Origin`, `Origin Shield to origin`,
  `Origin to Origin Shield`.
- **Tiers:** data transfer out has seven volume tiers per location (first 10 TB,
  next 40 TB, ..., over 5 PB), expressed as `beginRange`/`endRange` in GB.
  Invalidations (first 1,000 URLs free) and CloudFront Functions (first
  2,000,000 executions free) also have tiers.
- **Request prices are per single request.** AWS describes them per 10,000, but
  `pricePerUnit` is per request (e.g. `0.0000009000`).
- **"Tier1"/"Tier2" in request types are not volume tiers**; they mean HTTP and
  HTTPS GET/HEAD requests. HTTP/HTTPS "Proxy" requests are DELETE, OPTIONS,
  PATCH, POST and PUT.
- **Free allowances** are separate SKUs priced at 0 with a tier (for example
  first 1 TB of transfer, first 10 million requests per month). Their term has
  `Restriction: Limited SKU Usage` and an `appliesTo` list of the SKUs they cover.
  The paid SKUs' own tiers do not include the allowance.

## Mapping to the canonical model

| Canonical field | Source |
|---|---|
| `Provider` / `Product` | `aws` / `CloudFront` |
| `SKU`, `ProviderSKUID` | AWS SKU |
| `ProviderProductID` | `servicecode` attribute (`AmazonCloudFront`) |
| `Region` | AWS region code if present; otherwise a slug of the edge-location group (`united-states`, `asia-pacific`); `Any` becomes `global` |
| `PurchaseModel` | `OnDemand` -> `on_demand` (other term types are rejected) |
| `BillingUnit` | `unit`, exactly as AWS writes it (`GB`, `Requests`, `URL`, `FunctionExecutions`, `EdgeReads`, `API Requests`) |
| `PricingDimension` | label derived from `transferType`, `requestType` or `group` (see below) |
| `Dimensions` | `rate_code`, `currency`, `usage_type`, `location_type`, `transfer_type`, `request_type`, `group` (when present) |
| `Price` | `pricePerUnit` string kept exactly as given, never converted to a float |
| `Tier` | `beginRange`/`endRange`; `Inf` becomes an empty end; no tier when a SKU has one 0-to-Inf price |
| `EffectiveFrom` | term `effectiveDate` |
| `Source` | `aws_price_list` + the URL above |
| `Attributes` | `product_family`, `offer_term_code`, `location_name`, `description`, `request_description`, `group_description`, `restriction`, `applies_to_skus` (sorted, comma-separated) |

`PricingDimension` labels: `data_transfer_out`, `data_transfer_to_origin`,
`origin_shield_to_origin_transfer`, `origin_to_origin_shield_transfer`,
`http_get_head_requests`, `https_get_head_requests`, `http_proxy_requests`,
`https_proxy_requests`, `https_proxy_requests_field_level_encryption`,
`origin_shield_requests`, `invalidations`, `function_executions`,
`key_value_store_reads`, `key_value_store_api_operations`.
(The DynamoDB connector uses the raw `usagetype` here. CloudFront's usage types
start with a location prefix such as `US-` or `EUC1-`, which would mix region into
the dimension, so the raw value is kept in `Dimensions["usage_type"]` instead.)

## Scope decisions

- Scope follows AWS's own `productFamily`: **Data Transfer** and **Request**,
  plus **invalidations** (a `Fee` product identified by its group). This includes
  CloudFront Functions and KeyValueStore requests, which AWS files under Request.
- **Out of scope:** Lambda@Edge (`Serverless`), real-time logs, static IPs,
  custom SSL certificates, and the Anycast static IP product (no family).

## Behaviour and assumptions

- Output is deterministic: maps are walked in sorted order and the result goes
  through `catalog.SortRecords`.
- The connector fails loudly rather than guessing: unknown transfer or request
  types, unknown term types, missing locations, missing or non-decimal prices,
  invalid quantity ranges, and in-scope products with no price all return an error.
- Prices are validated as plain decimals (no exponents). Descriptions are never
  parsed for numbers (some contain forms like `6.0E-7`).
- Each currency in `pricePerUnit` becomes its own record, as in the DynamoDB
  connector. The file currently contains only USD.

## Information that could not be represented

- **Price classes** (which edge locations a distribution uses) are not in the
  Price List file; only per-location prices are. They are not modelled.
- **Flat-rate plans and commitment-style discounts** do not appear in the file
  (only `OnDemand` terms exist), so they are not modelled.
- **Tier period.** Tiers are monthly volumes, but "per month" appears only in the
  description text, not in a structured field. The description is kept in
  `Attributes["description"]`.
- **Free-allowance semantics.** An allowance applies across a list of SKUs. The
  list is preserved in `applies_to_skus`, but the canonical model cannot express
  "shared monthly pool", so a consumer must interpret it.
- **Edge-location membership.** Which countries belong to a group such as
  "Europe" is not in the file.

## Known limitations

- `Region` mixes AWS region codes (Origin Shield) and edge-location slugs. The
  two are told apart by `Dimensions["location_type"]`.
- Billing units are kept verbatim and are not normalised across families.
- A new AWS SKU type in scope will make the connector return an error until the
  label maps are updated.

## Running the tests

```bash
go test ./connectors/aws/cloudfront/...
make check
```

Fixture: `testdata/source.json` is the complete AWS Price List file for
`AmazonCloudFront` (version `20261019150500`), as downloaded. The connector
produces 178 records from it. The unit tests pick out individual SKUs from it
(tiered transfer, free allowances, requests, Origin Shield, invalidations,
Functions) and the out-of-scope products.