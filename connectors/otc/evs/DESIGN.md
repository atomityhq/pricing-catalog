# OTC EVS connector

## Source

The fixture is based on the official T Cloud Public service description and
price list (the platform formerly called Open Telekom Cloud):

- [Service description and price list](https://www.t-cloud-public.com/_Resources/Persistent/5/b/4/9/5b49ccec9ceef6d52f461deff50098200b81665f/t-cloud-public-servicedescription.pdf)
- [Storage pricing model](https://www.t-cloud-public.com/en/prices/pricing-models/storage)
- [Elastic Volume Service](https://www.t-cloud-public.com/en/products-services/core-services/elastic-volume-service)

The price table is section 6.4.3, page 93 of the PDF, revised 9 October 2026.
The source URL and revision are kept with every normalized record.

## Pricing included

The fixture contains the eight EVS price rows published for EU-DE and EU-NL.
It has 15 records because Common I/O is not available in EU-NL.

| EVS price row | EU-DE (EUR) | EU-NL (EUR) | Billing |
|---|---:|---:|---|
| Common I/O | 0.050600 | n.a. | GiB/month |
| High I/O | 0.066000 | 0.059400 | GiB/month |
| GP SSD | 0.104000 | 0.093600 | GiB/month |
| GP SSD v2 space | 0.082000 | 0.073800 | GiB/month |
| GP SSD v2 IOPS | 0.005000 | 0.004500 | per provisioned IOPS/month above 3,000 |
| GP SSD v2 MBPS | 0.040000 | 0.036000 | per provisioned MiB/s/month above 125 |
| Ultra-High I/O | 0.110000 | 0.099000 | GiB/month |
| Extreme SSD | 0.308000 | 0.277200 | GiB/month |

The GP SSD v2 space minimum is 10 GiB. The first 3,000 IOPS and
125 MiB/s are included; the fixture stores those allowances in dimensions
and starts the chargeable tiers at 3,001 IOPS and 126 MiB/s. The source
table labels the IOPS and MBPS units as "Piece"; its accompanying notes
define the rates per provisioned IOPS or MiB/s per month.

EVS capacity billing uses the average allocated storage for the month.
The storage pricing page explains that charges are prorated by the number
of hours the volume is allocated, even if the attached VM is stopped.

Common I/O is at end of life. The source says support has ended and the
storage pool will be decommissioned no later than 31 December 2026. It is
kept because it still has a published EU-DE price in this source revision.
The source also says GP SSD v2 is expected in EU-NL from 1 December 2026;
that date has passed for this 9 October 2026 price-list snapshot.

## Purchase models and backup scope

The EVS price table publishes one per-unit monthly rate for each disk
type and region. It does not publish reserved-package rates for EVS, so
the fixture does not invent any. The records use `on_demand` for these
usage-based prices.

Backup is priced separately from the EVS disk types. Section 6.4.6 lists
CBR Volume Backup at EUR 0.049500/GiB-month in EU-DE and EUR
0.044550/GiB-month in EU-NL. That is a Cloud Backup and Recovery product,
not an EVS disk SKU, so it is intentionally outside this EVS connector.
The older Volume Backup Service and Cloud Server Backup Service are
marked end-of-life in the same document.

## Implementation notes

The fixture is a checked-in transcription of the published price rows,
not a live PDF downloader. This keeps tests repeatable. When the provider
publishes a new price list, the fixture should be checked against it and
the source revision updated.

The connector maps the fixture to canonical pricing records, preserves
provider identifiers and source metadata, sorts records by their canonical
key, and validates them before returning.

## Tests

Run:

```bash
go test ./connectors/otc/evs/...
```
