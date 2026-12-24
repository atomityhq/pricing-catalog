# Amazon ElastiCache

## Source and scope

`New(nil).Fetch(ctx)` downloads the [global ElastiCache offer](https://pricing.us-east-1.amazonaws.com/offers/v1.0/aws/AmazonElastiCache/current/index.json).
AWS publishes this machine-readable [Price List Bulk API format](https://docs.aws.amazon.com/awsaccountbilling/latest/aboutv2/reading-service-price-list-file-for-services.html)
without credentials. It supplies exact unit prices, SKU joins and term identifiers.
The [service pricing page](https://aws.amazon.com/elasticache/pricing/) explains the meters,
reservation options and SSD data tiering.

`New(reader)` consumes one saved offer. The fixture selects 11 products with their
on-demand rates and all six reservations for one Valkey SKU from
[version 20261210175511](https://pricing.us-east-1.amazonaws.com/offers/v1.0/aws/AmazonElastiCache/20261210175511/index.json).
The full offer contained 13,703 products across 38 region codes. It yielded
13,703 on-demand and 55,398 reserved rate components. These counts describe
that version only.

## Mapping

Join products to terms by SKU. Emit one record per price dimension and
currency, traversing sorted keys for reproducible output. The pipeline owns
catalog-wide validation, ordering and snapshot construction.

- Provider is `aws`, product is `Amazon ElastiCache`, and provider product ID is
  the service code `AmazonElastiCache`. Both SKU fields hold the AWS SKU.
  Region comes from `regionCode`, including for Outposts.
- The term sets `on_demand` or `reserved` and the effective start.
  AWS supplies no end date here. Keep lease length, purchase option and
  offering class as published. A partial upfront reservation has two charges.
  All upfront can include a zero hourly price. Keep both components.
- Keep the AWS billing unit and decimal string verbatim. For example,
  the fixture's Valkey ECPU rate is USD 0.0000000031 per ECPU even though
  the description quotes USD 0.0031 per million.
- Dimensions include the engine (AWS calls Redis OSS `Redis`), usage type,
  operation, applicable node details, term attributes, term code, rate code
  and currency. Currency belongs here too because `RecordKey` excludes money.
  Attributes retain all product metadata, family, offer version, rate
  description and any nonempty `appliesTo` list as JSON.
- Preserve quantity bounds, mapping `Inf` to an open end. Upfront fees
  without ranges have no tier. R6gd data tiering is a node capability
  captured by instance type and SSD capacity. It has no separate SSD
  price in this offer.

| AWS family | Unit | Pricing dimension |
| --- | --- | --- |
| Cache Instance | Hrs | `node_hours`, `extended_support` or `sync_durability` by usage type |
| Cache Instance | Quantity | `upfront_fee` |
| ElastiCache Serverless | ElastiCacheProcessingUnit | `serverless_ecpu` |
| ElastiCache Serverless | GB-Hours | `serverless_storage` |
| ElastiCache Serverless | GB-months | `serverless_backup` |
| Storage Snapshot | GB-Mo | `backup_storage` |
| Amazon ElastiCache Global Datastore | GigaBytes | `global_datastore_transfer` |

## Limits and checks

Only public rates in this offer are covered. Minimum usage, free allowances,
private discounts, transfer charges listed by other services and reservation
amortization require billing context. The connector holds the offer in memory.
Unknown term types, unsupported family/unit pairs and broken product joins
fail the fetch so a partial refresh cannot replace the catalog.

Run `go test ./connectors/aws/elasticache` from the repository root.
The tests exercise the snapshot contract, exact prices, reservations, error
handling and mocked HTTP. Additional currency and finite-range cases are
synthetic variations because the captured rates use USD and open usage ranges.
