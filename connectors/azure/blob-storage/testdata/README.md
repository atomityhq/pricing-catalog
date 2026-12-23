# Fixture provenance

`prices.json` contains 35 selected, unmodified item objects from the public Microsoft Azure Retail Prices API, captured on 23 December 2026. JSON number tokens were copied directly from the source text, avoiding float round-tripping. Only the enclosing page metadata was reduced to `Items` and an empty `NextPageLink` for offline tests.

Queries used the official `/api/retail/prices` endpoint with `currencyCode=USD` and `$filter=serviceName eq 'Storage' and contains(productName, 'Blob') and armRegionName eq '<region>'`, for `eastus` and `westeurope`.

The subset includes standard and premium block blobs, hierarchical namespace, hot/cool/cold/archive labels, several redundancy options, read/write operations, priority retrieval, early deletion and complete three-step observed capacity tier sequences. It is representative test data, not a complete current price catalog. Production `Fetch` uses an explicit block-blob product filter and traverses all pages and regions.

Reservation, DevTest, EUR, malformed and extremely precise decimal cases in tests are explicitly synthetic mutations of these items, not additional captured rates. No credentials or personal data are included.
