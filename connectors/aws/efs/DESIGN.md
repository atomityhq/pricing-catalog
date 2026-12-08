# Amazon EFS pricing connector

## Source and scope

`efs.New(nil).Fetch(ctx)` retrieves the current AWS Price List Bulk API offer for `AmazonEFS` in one anonymous HTTPS GET. The global file includes the regions AWS publishes for this offer. The hostname identifies the download endpoint. Each product supplies its own billing region. Every record links to the versioned global file so its price can be traced after AWS updates the current offer. [Current offer](https://pricing.us-east-1.amazonaws.com/offers/v1.0/aws/AmazonEFS/current/index.json) · [AWS Bulk API documentation](https://docs.aws.amazon.com/awsaccountbilling/latest/aboutv2/using-ppslong.html)

Offer version `20261125150151` contained 590 USD on-demand rates across 36 regions. It includes Standard, Infrequent Access, Archive and One Zone storage, small-file overhead, early deletion, data access, elastic throughput reads and writes, and included and provisioned throughput. For example, included throughput in Ireland costs `0.0000000000` USD per `MiBps-Mo`, and provisioned throughput costs `6.6000000000` in the same unit. [Verified offer](https://pricing.us-east-1.amazonaws.com/offers/v1.0/aws/AmazonEFS/20261125150151/index.json) · [EFS pricing](https://aws.amazon.com/efs/pricing/)

## From a SKU to a record

Join each product SKU to its entries in `terms.OnDemand`. Emit a record for each AWS price dimension. Traversal by sorted SKU, term ID and rate code keeps the output repeatable. Equal prices for IA reads and writes retain their individual SKUs and operations.

| AWS offer field | Canonical field |
|---|---|
| Product `sku`, `servicename`, `servicecode` | `SKU` and `ProviderSKUID`, `Product`, `ProviderProductID` respectively. `Provider` is `aws`. |
| `regionCode`, term family `OnDemand` | `Region`, `PurchaseModel = on_demand` |
| `usagetype`, `rateCode` | `PricingDimension`, `Dimensions["rateCode"]` |
| `storageClass`, `throughputClass`, `operation`, `accessType` | Nonempty values in `Dimensions`, using the AWS names |
| `unit`, `pricePerUnit.USD` | `BillingUnit` in AWS units and `Price` as an exact decimal string in USD, including zero and trailing zeros |
| `beginRange`, `endRange` | `Tier` bounds in the billing unit. AWS `Inf` becomes an open upper bound. All ranges in the verified offer start at zero and are open-ended. |
| `effectiveDate`, offer `version` | `EffectiveFrom`, versioned `Source.URL` |
| `productFamily`, `offerTermCode`, rate `description` | `Attributes` under the original names |

## Limits and failure handling

The offer supplies public list prices. Account-specific discounts, tax and charges published in other offers are outside its scope. The verified offer contains no separate line item for backup, replication transfer or bursting. The connector emits only published rates. Rules such as minimum storage durations remain in the AWS pricing documentation and rate descriptions. A `PricingRecord` represents a unit price and cannot calculate those billing rules. [EFS pricing](https://aws.amazon.com/efs/pricing/)

The parser accepts AWS offer format v1.0, USD and unconditional on-demand terms. It returns an error for other currencies or term families, restricted rates, unlinked SKUs, empty rates and invalid prices. A failed request, partial HTTP response, read failure or invalid offer fails the entire fetch. The default HTTP timeout is 30 seconds and the body limit is 32 MiB.

## Verification

Run `go test -count=1 ./connectors/aws/efs` from the repository root. Tests use excerpts of the verified offer and an in-memory HTTP transport. The regional fixture checks storage and separate read/write prices. The global fixture checks regional prices, storage classes, paid and included throughput through `AssertConnectorContract`. Run `make check` for repository-wide checks.

Codex assisted with source research, implementation, fixtures, tests and documentation.
