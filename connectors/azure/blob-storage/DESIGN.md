# Azure Blob Storage connector

## Sources and researched scope

- [Microsoft Azure Retail Prices API](https://learn.microsoft.com/en-us/rest/api/cost-management/retail-prices/azure-retail-prices): Microsoft's public, unauthenticated structured source. The connector requests USD retail rates from `https://prices.azure.com/api/retail/prices` and follows `NextPageLink` until exhausted.
- [Blob access tiers](https://learn.microsoft.com/en-us/azure/storage/blobs/access-tiers-overview): explains hot, cool, cold and archive behavior, retrieval, and early-deletion policy. Premium block blobs are a distinct product, not simply a standard account's access-tier switch.
- [Blob pricing](https://azure.microsoft.com/en-us/pricing/details/storage/blobs/): product-level context; rates are taken from the API, not scraped from the page.

Supported products are explicitly selected: `Blob Storage`, `General Block Blob`, `General Block Blob v2`, `General Block Blob v2 Hierarchical Namespace`, `Premium Block Blob`, and `Premium Block Blob v2 Hierarchical Namespace`. This covers legacy and general-purpose block blob accounts, hierarchical namespace variants, and premium block blobs. Page blobs, Blob Features and Blob Lifecycle Management are deliberately outside this block-blob scope. New product families require an explicit scope update.

## Mapping

| Source | Canonical representation |
| --- | --- |
| productName / productId | Product / ProviderProductID |
| skuId + meterId | SKU (composite; different billable meters cannot collide) |
| skuId | ProviderSKUID (original unmodified identifier) |
| armRegionName | Region (preserved; never guessed from a display label) |
| Consumption / Reservation / DevTestConsumption | on_demand / committed / dev_test |
| unitOfMeasure | BillingUnit, verbatim, e.g. `1 GB/Month`, `10K`, `1 GB` |
| meterName | PricingDimension, verbatim, preserving read/write/list, priority retrieval, early deletion, etc. |
| retailPrice / currencyCode | Price, exact decimal string / currency |
| tierMinimumUnits | Tier.StartQuantity; next threshold of the same meter becomes exclusive EndQuantity |
| effectiveStartDate | EffectiveFrom, when provided |

Dimensions retain the meter ID/name, SKU label, price type, currency, reservation term, and primary-meter flag. Access tier and redundancy are extracted only from known SKU-label boundaries; the original labels remain even when no derived label is recognized. Currency is part of identity because the generic key does not include `Money.Currency`.

Attributes preserve display location, service ID, ARM SKU, and exact unitPrice where supplied. No floating-point types are used. JSON numeric tokens are decoded as `json.Number` and exponent notation is expanded by decimal-string arithmetic. Tier comparisons use `math/big.Rat`. Equivalent decimal spellings normalize to the same value.

Tier grouping includes region, product/SKU/meter, purchase model, unit, dimensions (including currency and term) and effective date. This prevents joining unrelated meters. The last tier has no inferred finite ceiling. Records are sorted by the canonical identity. Byte-equivalent normalized duplicates are coalesced; conflicting duplicates fail the refresh rather than selecting an arbitrary price.

## Commercial rules and limitations

- The API is a retail-rate catalog, not a billing calculator. It does not apply negotiated contracts, taxes, free allowances, reservation utilization, eligibility, or account-level aggregation rules.
- Billing-unit bundles remain intact: a `10K` operations price is not misrepresented as a single-operation price. Reservation terms remain explicit; no monthly or hourly amortization is invented.
- Retrieval, write, priority-retrieval and early-delete meters are returned independently. They are not folded into storage prices or a synthetic average.
- Microsoft's access-tier documentation specifies 30-day cool and 90-day cold minimums for general-purpose v2 accounts, and 180 days for archive. Legacy Blob Storage accounts do not have the same cool/cold minimums. The connector preserves early-delete meters but does **not** turn these conditional rules into an unconditional charge or infer a flat penalty. The schema cannot express the full account type / object age / rehydration policy calculation; a billing engine needs those inputs.
- The API provides lower thresholds, not explicit upper bounds. Upper bounds are inferred only from observed neighboring thresholds of the same complete identity. This assumes that a successful full API traversal supplies the relevant tiers.
- USD / Azure Commercial Cloud only. Non-USD rates, sovereign clouds, bandwidth product families, page blobs, and separate feature/lifecycle products are not requested. Global network egress is not fabricated as a blob-local charge.
- Effective end dates are not inferred. Future API price types, missing required identities, missing regions, invalid dates or decimals, and conflicting duplicate identities fail explicitly. Product and SKU labels are retained to preserve meaningful distinctions not modeled as first-class schema fields.
- HTTP errors, including throttling, fail the refresh. The caller can schedule a retry; this connector does not add persistence or a provider-specific refresh system.

## Reliability and pipeline boundary

The default client has a 30-second request timeout. Each page is limited to 16 MiB; pagination cycles and excessive pages are rejected. Pagination and redirects cannot leave the configured origin; pagination must remain on the endpoint path. Context cancellation propagates to requests. Response bodies are closed on all status/decode paths. Invalid or failed later pages return no partial records. The connector can be reused for another fetch.

`Fetch` performs provider fetch, normalization and canonical validation only. `internal/pipeline.BuildSnapshot` retains ownership of snapshot metadata, validation, ordering and serialization. No consumer API, schema, scheduling or persistence changes are made.

## Tests and usage

```go
c := blobstorage.New()
records, err := c.Fetch(ctx)
```

Import path: `pricing-catalog/connectors/azure/blob-storage` (package `blobstorage`). Tests can supply `Connector{Client: server.Client(), URL: server.URL}`; zero values use the official endpoint and default client.

```sh
go test ./connectors/azure/blob-storage -count=1 -cover
go test ./...
go vet ./...
go run ./cmd/pricing-catalog validate ./pkg/catalog/data/example.json
AZURE_BLOB_LIVE=1 go test ./connectors/azure/blob-storage -run TestLive -v -timeout 10m
```

`TestLive` is opt-in and requires network access. The normal suite uses `httptest` and deterministic captured fixtures. Contract tests run through the repository testkit and pipeline. Synthetic test mutations exercise reservation terms, DevTest prices, another currency, high-precision amounts and malformed data without presenting them as live captured prices.

## AI assistance

OpenAI Codex provided substantial assistance with source research, implementation, tests and documentation. This disclosure is included to comply with the assignment's AI-assisted development policy. The candidate should review and understand the code before submission and be able to explain the mapping and trade-offs.
