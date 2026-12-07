# AWS Fargate Pricing Connector Design

## Scope

Package `connectors/aws/fargate` (connector name `aws-fargate`) normalizes public
AWS Fargate pricing for **Amazon ECS** and **Amazon EKS** into canonical
`catalog.PricingRecord` values without requiring AWS credentials.

Covered pricing dimensions and variants:

- **ECS Fargate On-Demand**
  - Linux `x86_64`: vCPU (`perCPU`), memory (`perGB`)
  - Linux `arm64` (Graviton): vCPU (`perCPU`), memory (`perGB`)
  - Windows `x86_64`: vCPU (`perCPU`), memory (`perGB`), Windows OS license fee (`perCPU OS License Fee`)
  - Ephemeral storage (`default` > 20 GB billable storage)
- **EKS Fargate On-Demand**
  - Linux `x86_64`: vCPU (`perCPU`), memory (`perGB`)
  - Ephemeral storage (`default` > 20 GB billable storage)
- **ECS Fargate Spot**
  - Linux `x86_64`: vCPU, memory
  - Linux `arm64`: vCPU, memory

Explicitly out of scope:

- Non-Fargate ECS/EKS compute products in the same offer files (such as `ECS-Managed-Instances`, `ECS-Anywhere`, `ECS-EC2` metering, EKS Auto Mode, EKS control plane, and EKS Hybrid Nodes).
- **AWS Compute Savings Plans**: Compute Savings Plan rates apply across EC2, Fargate, and Lambda and are published separately across 70+ regional files under `AWSComputeSavingsPlan/current/region_index.json` rather than in the service offer files.
- Free-tier / always-included 20 GB ephemeral storage allowance (the offer files publish the billable rate per GB-hour above the free allowance).

## Authoritative Sources

1. **Amazon ECS Bulk Offer File** (`aws_price_list`):
   - `https://pricing.us-east-1.amazonaws.com/offers/v1.0/aws/AmazonECS/current/index.json`
2. **Amazon EKS Bulk Offer File** (`aws_price_list`):
   - `https://pricing.us-east-1.amazonaws.com/offers/v1.0/aws/AmazonEKS/current/index.json`
3. **AWS Fargate Spot Prices Feed** (`aws_fargate_spot_prices`):
   - `https://dftu77xade0tc.cloudfront.net/fargate-spot-prices.json` (the public JSON endpoint used by `https://aws.amazon.com/fargate/pricing/`).

Both bulk offer files are decoded via a streaming `json.Decoder` that retains only
in-scope Fargate products (`productFamily == "Compute"`, `usagetype` containing
`"Fargate-"`, non-empty `regionCode`) and skips all non-Fargate SKUs and
unmatched terms without loading the full payload into memory.

## Canonical Mapping Decisions

| Canonical Field | On-Demand (ECS & EKS Offers) | Spot (`fargate-spot-prices.json`) |
|---|---|---|
| `Provider` | `"aws"` | `"aws"` |
| `Product` | `"AWS Fargate"` | `"AWS Fargate"` |
| `SKU` | AWS `product.sku` | Spot entry `id` |
| `ProviderProductID` | AWS `product.sku` | Spot entry `id` |
| `ProviderSKUID` | `<offerTermCode>\|<rateCode>\|<currency>` | `<id>\|<currency>` |
| `Region` | `attributes.regionCode` | `attributes["aws:region"]` |
| `PurchaseModel` | `"on_demand"` | `"spot"` |
| `BillingUnit` | `"vcpu-hour"` (vCPU / OS license) or `"GB-hour"` (memory / ephemeral storage) | `"vcpu-hour"` or `"GB-hour"` |
| `PricingDimension` | `"vcpu"`, `"memory"`, `"ephemeral_storage"`, `"os_license"` | `"vcpu"`, `"memory"` |
| `Dimensions` | `orchestrator` (`ecs`/`eks`), `resource_type`, `operating_system`, `cpu_architecture`, `storage_type`, `tenancy`, `usage_type`, `location` | `orchestrator` (`ecs`), `resource_type`, `operating_system` (`Linux`), `cpu_architecture` (`x86_64`/`arm64`), `usage_type` |
| `Price` | Exact decimal string from `pricePerUnit` | Exact decimal string converted from `price` without `float64` (expands scientific notation such as `7.83E-4` to `0.000783`) |
| `Tier` | `nil` for flat `0`-to-`Inf`, populated when a bounded or multi-tier range exists | `nil` |
| `EffectiveFrom` | Parsed `effectiveDate` (UTC) | `nil` |
| `Source` | `type: "aws_price_list"`, offer URL | `type: "aws_fargate_spot_prices"`, Spot feed URL |
| `Attributes` | `service_code`, `service_name`, `product_family`, `term_type`, `term_code`, `rate_code`, `currency`, `description`, `unit`, `cputype`, `memorytype`, `storagetype`, `resource` | `service_code` (`AmazonECS`), `spot_id`, `unit`, `currency`, `label`, `source_version` |

### Key Normalization Rules

- **Billing unit consistency across sources:** In the AWS ECS/EKS Price List offer files, vCPU, Windows OS license, and memory (`Fargate-GB-Hours`) dimensions report raw `unit: "hours"`, whereas ephemeral storage reports `unit: "GB-Hours"`, and the Spot feed reports `vCPU-Hours` / `GB-Hours` / `ARM-vCPU-Hours` / `ARM-GB-Hours`. Normalizing by resource dimension produces consistent canonical units (`vcpu-hour` and `GB-hour`) while preserving the raw `unit` string in `Attributes["unit"]`.
- **Exact decimal preservation:** The Fargate Spot feed emits scientific notation for some low rates (for example `7.83E-4` and `8.0398E-4`). `normalizeDecimal` expands scientific notation via string and integer digit shifting so canonical records never pass through `float64` and always satisfy `catalog.ValidateRecord`.
- **Ephemeral storage OS/architecture:** AWS publishes a single ephemeral storage SKU per region and orchestrator without OS or CPU architecture attributes, so `operating_system` and `cpu_architecture` are omitted on `ephemeral_storage` records rather than guessed.

## Assumptions and Limitations

- **Spot availability:** AWS Fargate Spot is offered for Amazon ECS Linux tasks (`x86_64` and `arm64`), not Windows tasks or Amazon EKS Fargate pods.
- **Included ephemeral storage:** AWS includes 20 GB of ephemeral storage per task/pod at no additional charge; catalog records reflect the published billable rate above that allowance.
- **Currency:** Published public feeds currently price Fargate in `USD`; if additional currencies appear in `pricePerUnit` or `price`, one canonical record per currency is emitted.
- **Public list prices only:** Negotiated discounts, Enterprise Discount Program (EDP) rates, and Compute Savings Plans are not included.

## Running Tests

```bash
go test -v ./connectors/aws/fargate/...
make check
```
