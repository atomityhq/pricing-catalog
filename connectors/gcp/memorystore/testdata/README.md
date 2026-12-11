# Fixture provenance

`source.json` is one page of a Cloud Billing Catalog API v1 `services.skus.list`
response (`{"skus": [...], "nextPageToken": ""}`), holding 17 SKUs from the three
Cloud Billing services that publish Memorystore prices:

- `services/5AF5-2C11-D467` — Cloud Memorystore for Redis
- `services/A2B5-E0F1-B0F3` — Cloud Memorystore (Memorystore for Valkey)
- `services/9C2E-5AAC-D058` — Cloud Memorystore for Memcached

## Prices

Every price is transcribed from Google's public pricing pages, read on
2026-12-11, for the default US region (`us-central1` and the
`Iowa/South Carolina/Oregon` SKU grouping), in USD:

| SKU | Price | Source |
|---|---|---|
| Redis Capacity Basic M1 to M5 | $0.049 / $0.027 / $0.023 / $0.019 / $0.016 per GiB-hour | Memorystore for Redis pricing |
| Redis Capacity Standard M1 | $0.064 per GiB-hour | Memorystore for Redis pricing |
| Redis Capacity Standard M2 | $0.054 per GiB-hour | Memorystore for Redis pricing |
| Redis Capacity Standard M2, 1-year CUD | $0.0432 per GiB-hour | Memorystore for Redis pricing |
| Redis Capacity Standard M2, 3-year CUD | $0.0324 per GiB-hour | Memorystore for Redis pricing |
| Standard M4 node with read replicas | $0.019 per node-hour | Memorystore for Redis pricing, read replica table |
| Valkey highmem-medium node | $0.1923 per node-hour | Memorystore for Valkey pricing |
| Valkey AOF storage | $0.00054795 per GB-hour | Memorystore for Valkey pricing |
| Memcached vCPU | $0.05 per hour | Memorystore for Memcached pricing |
| Memcached memory, node up to 4 GiB | $0.0044 per GiB-hour | Memorystore for Memcached pricing |
| Memcached memory, node over 4 GiB | $0.0089 per GiB-hour | Memorystore for Memcached pricing |
| Redis Cluster network data transfer, within North America | $0.02 per GiB | Memorystore for Valkey pricing, inter-region table |

Prices are written in the API's `units` + `nanos` form (10^-9), for example
`$0.049` as `{"units": "0", "nanos": 49000000}`.

## Identifiers

Twelve SKU identifiers are the real ones published on Google's SKU group pages
(<https://cloud.google.com/skus/sku-groups/cloud-memorystore-for-redis>,
<https://cloud.google.com/skus/sku-groups/cloud-memorystore-for-memcached>,
<https://cloud.google.com/skus/sku-groups/memorystore-cud-eligible-skus>):

`38BC-F861-2EB5`, `BF59-06FF-4968`, `BCFE-C13E-AAB3`, `2F0E-CD28-0C69`,
`3840-99EF-A5FE`, `6CC9-917B-40AB`, `A6C0-6426-E169`, `3270-7096-928F`,
`84C4-64DC-7AE8`, `51C9-83DD-1F83`, `EB18-89D1-036F`, `AF84-AD5F-E9AC`.

Five identifiers are illustrative, shaped like real ones so the payload parses
and reads realistically, but not copied from Google's pages:

| Illustrative SKU | Stands for |
|---|---|
| `7B1D-4C2E-9A10` | Redis Capacity Standard M2, on demand |
| `8C2E-5D3F-0B21` | Redis Capacity Standard M2, 1-year commitment |
| `9D3F-6E40-1C32` | Redis Capacity Standard M2, 3-year commitment |
| `AE50-7F51-2D43` | Standard M4 node billed per node when read replicas are enabled |
| `B1C7-8A62-3E54` | Valkey highmem-medium node |

## Known gaps

- The live API could not be fetched while writing the connector (it requires a
  Google Cloud API key), so `resourceFamily` and `resourceGroup` are assumed to
  be `ApplicationServices` / `Memorystore` for all three services, and the
  `description` wording follows the SKU names published on the SKU group pages
  rather than a live response.
- The Redis Cluster AOF storage SKU (`A6C0-6426-E169`) is real, but its price is
  not published on the pages read for this fixture; the value used here is the
  Valkey AOF rate and is illustrative only.
- `effectiveTime` is set to `2026-11-01T00:00:00Z` for every SKU. Real captures
  carry the date the price took effect.
- No SKU in this fixture carries more than one `tieredRates` bracket, because
  none of the Memorystore capacity prices are tiered within a SKU. Tier
  construction is still covered by unit tests.
