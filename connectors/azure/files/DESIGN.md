# Azure Files Pricing Connector

## Overview

This connector reads public Azure Files pricing data and converts it into
Atomity's standard pricing format.

It helps the pricing catalog understand how much Azure charges for
file storage and related operations.

## Pricing Terms

### Storage Types

- **HDD (Hard Disk Drive)** — Standard storage for everyday files.
- **SSD (Solid State Drive)** — Faster storage for demanding workloads.

### Billing Models

- **Pay-as-you-go** — Pay for the storage and operations you use.
- **Provisioned v1** — Pay for the storage capacity you reserve.
- **Provisioned v2** — Pay for provisioned storage, IOPS and throughput.

### Access Tiers

These apply to standard pay-as-you-go file shares.

- **Transaction Optimized** — Suitable for frequent file operations.
- **Hot** — Suitable for regularly accessed files.
- **Cool** — Suitable for infrequently accessed files.

### Redundancy

Redundancy means keeping copies of data for protection.

- **LRS** — Copies data within one data center.
- **ZRS** — Copies data across availability zones in one region.
- **GRS** — Copies data to another Azure region.
- **GZRS** — Copies data across zones and to another region.

### Pricing Components

- **Storage** — The amount of data stored.
- **Read operations** — Reading files.
- **Write operations** — Creating or changing files.
- **List operations** — Listing files and folders.
- **Other operations** — Other billable interactions.
- **Protocol operations** — Operations performed through file protocols.
- **Delete operations** — Removing files.
- **Metadata** — File information such as permissions.
- **Data retrieval** — Reading data from the Cool tier.
- **Snapshots** — Saved versions of a file share.
- **IOPS** — Input/output operations per second.
- **Throughput** — The amount of data transferred per second.
- **Burst transactions** — Extra operations during periods of high usage.
- **Burst bandwidth** — Extra data transfer during bursts.
- **Soft-deleted usage** — Storage used by deleted shares kept for recovery.
- **Overflow snapshots** — Snapshot storage beyond available provisioned capacity.

### Billing Units

- **GB** — Gigabyte.
- **GiB** — Gibibyte, a unit slightly larger than a GB.
- **MiB** — Mebibyte.
- **10K** — 10,000 operations.
- **1M** — 1 million operations.
- **GB/Month** — One GB stored for a month.
- **GiB/Hour** — One GiB provisioned or used for an hour.
- **MiB/s** — Data transfer speed in mebibytes per second.

### Pricing API Terms

- **Product** — The Azure product being priced.
- **SKU** — A specific product configuration.
- **Meter** — A specific billable item.
- **Meter ID** — Azure's identifier for the billable item.
- **Region** — The Azure location, such as `eastus`.
- **Currency** — The currency used for the price, such as USD.
- **Retail price** — The public price published by Azure.
- **Pricing tier** — A usage range with its own price.
- **Reservation** — A commitment for a specific period.
- **Effective date** — The date when a price becomes valid.

## Data Sources

The connector uses public Microsoft sources.

- [Azure Retail Prices API](https://prices.azure.com/api/retail/prices)
- [Azure Files Pricing](https://azure.microsoft.com/en-us/pricing/details/storage/files/)
- [Azure Files Billing Guide](https://learn.microsoft.com/en-us/azure/storage/files/understanding-billing)
- [Retail Prices API Documentation](https://learn.microsoft.com/en-us/rest/api/cost-management/retail-prices/azure-retail-prices)

## How It Works

1. Request Azure Files prices from the public API.
2. Read the JSON response.
3. Follow the next page link when available.
4. Identify the product, SKU, region and charge type.
5. Convert each price into an Atomity pricing record.
6. Preserve quantity tiers and relevant Azure identifiers.
7. Return records to the catalog pipeline.

## Field Mapping

| Azure field | Atomity field | Meaning |
|---|---|---|
| productName | Product | Product name |
| productId | ProviderProductID | Azure product ID |
| skuName | SKU | Storage configuration |
| skuId | ProviderSKUID | Azure SKU ID |
| armRegionName | Region | Azure location |
| retailPrice | Price.Amount | Price amount |
| currencyCode | Price.Currency | Currency |
| unitOfMeasure | BillingUnit | Billing unit |
| meterName | PricingDimension | Charge type derived from meter |
| meterId | Attributes | Azure meter identifier |
| type | PurchaseModel | Purchase type |
| tierMinimumUnits | Tier | Starting quantity |
| effectiveStartDate | EffectiveFrom | Price start date |

## Important Decisions

- Prices use decimal strings to preserve precision.
- Azure SKU names and meter IDs are retained.
- Storage type and redundancy are stored in dimensions.
- Different pricing components have separate records.
- The connector handles API pagination.
- Tests use saved JSON fixtures for repeatable results.

## Limitations

- Customer-specific discounts are outside the scope.
- Azure prices can change over time.
- Pricing availability depends on the region.
- Some pricing distinctions depend on Azure's naming conventions.
- Reservation units and unfamiliar meters require further verification.

## Testing

Run connector tests

```bash
go test ./connectors/azure/files/ -v
```

Run all repository checks

```bash
make check
```

Run the optional live Azure test

```bash
AZURE_FILES_LIVE=1 go test ./connectors/azure/files/ \
  -run '^TestLiveAzureFiles$' -timeout 21m -v
```

The live test requires an internet connection.

## Test Coverage

Tests cover

- Price normalization
- Storage tiers
- Redundancy
- Pricing components
- Quantity tiers
- Reservations
- API pagination
- HTTP errors
- Invalid JSON
- Connector contract