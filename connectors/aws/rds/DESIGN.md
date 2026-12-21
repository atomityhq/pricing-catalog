# Amazon RDS pricing connector

The connector reads AWS's public `AmazonRDS` JSON price lists without AWS credentials. The [AWS download guide](https://docs.aws.amazon.com/awsaccountbilling/latest/aboutv2/using-the-aws-price-list-bulk-api-fetching-price-list-files-manually.html) describes the region index and the [offer format guide](https://docs.aws.amazon.com/awsaccountbilling/latest/aboutv2/reading-service-price-list-file-for-services.html) describes the product and term format. [RDS Reserved Instance documentation](https://aws.amazon.com/rds/reserved-instances/) explains the reservation payment options.

`rds.New().Fetch(ctx)` reads the current AWS region index once. Its entries point to immutable offer versions. The connector checks that every entry points to the same version, then fetches each regional document in region-code order. It decodes one document at a time and retains the normalized records. HTTP requests carry the caller's context and have a per-request timeout. A failed region returns an error for the whole fetch. `rds.New(rds.WithReader(reader))` accepts a downloaded offer or fixture directly and requires a fresh reader for each fetch.

## Scope

The `20261214210433` US East offer contains Database Instance, Database Storage, Provisioned IOPS, Provisioned Throughput, Storage Snapshot, CPU Credits, System Operation, RDSProxy, Aurora Global Database, Serverless, ServerlessV2, and Limitless meters. The connector maps those regional meters, including Amazon Aurora SKUs in the same offer. It also maps regional meters without a product family, such as Extended Support and Data API requests. It uses the source usage type and group to preserve their identity. The same mapping applies across engines, editions, licensing models, deployment options, and AWS regions or Local Zones.

AWS also publishes global Data API allowance entries with no region and an `appliesTo` list that spans regions. The connector excludes those entries because the catalog requires a region and cannot express a shared allowance across eligible SKUs. The regional Data API rates and their tiers are preserved. Coverage is limited to On-Demand and Reserved terms in the public `AmazonRDS` offers. Separate Savings Plans, private agreements, and pricing outside those offers are outside this connector's scope.

## Mapping

| AWS offer data | Catalog representation |
| --- | --- |
| Service code, product SKU, and product region | `ProviderProductID`, `SKU` / `ProviderSKUID`, and `Region` |
| Product family, usage type, engine, edition, license, deployment, instance type, and storage details | `Dimensions`. The source usage type also supplies `PricingDimension` for usage charges. |
| On-Demand and Reserved term groups | `on_demand` and `reserved` purchase models |
| Offer term code, rate code, term attributes, and currency | Identity fields in `Dimensions`. The reservation's lease length, offering class, and purchase option remain available. |
| Rate unit and amount | The source billing unit and decimal string. One record per rate and currency. |
| Reserved `Quantity` rate | A separate `upfront_fee` record. The recurring `Hrs` rate retains its own amount and unit. |
| Quantity boundaries and effective date | `Tier` and `EffectiveFrom`. AWS's `Inf` becomes an open upper bound, and rates with no bounds have no tier. |
| Rate description, applicable SKU references, and offer version | `Attributes` for description and applicable SKUs, and a versioned regional AWS URL in `Source`. |

For example, the US East fixture includes a PostgreSQL Multi-AZ reservation for SKU `D2WAMKE3KNN367FD` under the term `HU7G6KETJZ`. AWS publishes a one-time USD 34,164 charge and a recurring USD 3.9000000000 hourly charge. They produce two records with the same offer term code and distinct rate codes.

## Fixtures and verification

The small fixtures retain selected complete product, term, and rate entries from the versioned [US East offer](https://pricing.us-east-1.amazonaws.com/offers/v1.0/aws/AmazonRDS/20261214210433/us-east-1/index.json) and [Europe offer](https://pricing.us-east-1.amazonaws.com/offers/v1.0/aws/AmazonRDS/20261214210433/eu-west-1/index.json). They cover regional rates, Single-AZ and Multi-AZ deployments, Oracle BYOL, SQL Server license-included pricing, GP3 storage, provisioned IOPS, Aurora Serverless, Extended Support, and bounded and open-ended Data API tiers. A local HTTP server exercises version pinning and failure across regions. The shared connector contract test validates the snapshot and checks repeatability. Tests do not require live AWS access.

```sh
go test ./connectors/aws/rds
make check
make validate-example
```

Codex assisted with source analysis, implementation, fixture selection, tests, and documentation.
